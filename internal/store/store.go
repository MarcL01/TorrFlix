// Package store is TorrFlix's database: one bbolt file with a bucket per kind
// of record. Records are JSON under big-endian sequence keys, so a bucket
// iterates in insertion (ID) order. Data is small (a library, its profiles and
// their progress), so lookups other than by ID scan the bucket.
package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"

	bolt "go.etcd.io/bbolt"
)

// ErrNotFound means no record matched.
var ErrNotFound = errors.New("not found")

// ErrConflict means a write would break a uniqueness rule.
var ErrConflict = errors.New("already exists")

// IsNotFound reports whether err is (or wraps) ErrNotFound.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }

// IsConflict reports whether err is (or wraps) ErrConflict.
func IsConflict(err error) bool { return errors.Is(err, ErrConflict) }

// Unique is a uniqueness rule: two records may not share a non-empty key.
type Unique[T any] struct {
	Name string
	Key  func(*T) string
}

// Store is a typed repository over one bucket.
type Store[T any] struct {
	db     *bolt.DB
	bucket []byte
	id     func(*T) *int
	unique []Unique[T]
}

func newStore[T any](db *bolt.DB, bucket string, id func(*T) *int, unique ...Unique[T]) *Store[T] {
	return &Store[T]{db: db, bucket: []byte(bucket), id: id, unique: unique}
}

// Bucket is a Store seen inside one transaction, so several stores can change
// together (cascading deletes, read-modify-write).
type Bucket[T any] struct {
	s  *Store[T]
	tx *bolt.Tx
}

// In returns the store's view inside tx.
func (s *Store[T]) In(tx *bolt.Tx) Bucket[T] { return Bucket[T]{s, tx} }

func (b Bucket[T]) bkt() (*bolt.Bucket, error) {
	bk := b.tx.Bucket(b.s.bucket)
	if bk == nil {
		return nil, fmt.Errorf("store: missing bucket %q", b.s.bucket)
	}
	return bk, nil
}

func key(id int) []byte {
	k := make([]byte, 8)
	binary.BigEndian.PutUint64(k, uint64(id))
	return k
}

// Get returns the record with this ID.
func (b Bucket[T]) Get(id int) (*T, error) {
	bk, err := b.bkt()
	if err != nil {
		return nil, err
	}
	v := bk.Get(key(id))
	if v == nil {
		return nil, fmt.Errorf("%s %d: %w", b.s.bucket, id, ErrNotFound)
	}
	out := new(T)
	if err := json.Unmarshal(v, out); err != nil {
		return nil, fmt.Errorf("%s %d: %w", b.s.bucket, id, err)
	}
	return out, nil
}

// each calls fn for every record in ID order; returning false stops.
func (b Bucket[T]) each(fn func(*T) bool) error {
	bk, err := b.bkt()
	if err != nil {
		return err
	}
	c := bk.Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		rec := new(T)
		if err := json.Unmarshal(v, rec); err != nil {
			return fmt.Errorf("%s %x: %w", b.s.bucket, k, err)
		}
		if !fn(rec) {
			return nil
		}
	}
	return nil
}

// Filter returns the records matching pred (all of them when pred is nil), in ID order.
func (b Bucket[T]) Filter(pred func(*T) bool) ([]*T, error) {
	var out []*T
	err := b.each(func(r *T) bool {
		if pred == nil || pred(r) {
			out = append(out, r)
		}
		return true
	})
	return out, err
}

// First returns the first record (in ID order) matching pred.
func (b Bucket[T]) First(pred func(*T) bool) (*T, error) {
	var hit *T
	err := b.each(func(r *T) bool {
		if pred(r) {
			hit = r
			return false
		}
		return true
	})
	if err == nil && hit == nil {
		err = fmt.Errorf("%s: %w", b.s.bucket, ErrNotFound)
	}
	return hit, err
}

// Count counts the records matching pred (all when nil).
func (b Bucket[T]) Count(pred func(*T) bool) (int, error) {
	n := 0
	err := b.each(func(r *T) bool {
		if pred == nil || pred(r) {
			n++
		}
		return true
	})
	return n, err
}

// Put inserts rec (assigning its ID when zero) or replaces the record with its ID.
func (b Bucket[T]) Put(rec *T) error {
	bk, err := b.bkt()
	if err != nil {
		return err
	}
	id := b.s.id(rec)
	var old *T // the stored version, when rec replaces one
	if *id == 0 {
		seq, err := bk.NextSequence()
		if err != nil {
			return err
		}
		*id = int(seq)
	} else if raw := bk.Get(key(*id)); raw != nil {
		old = new(T)
		if json.Unmarshal(raw, old) != nil {
			old = nil
		}
	}
	for _, u := range b.s.unique {
		k := u.Key(rec)
		if k == "" || (old != nil && u.Key(old) == k) {
			continue // unchanged keys can't clash (saving progress needn't scan the bucket)
		}
		clash, err := b.First(func(o *T) bool { return *b.s.id(o) != *id && u.Key(o) == k })
		if err == nil && clash != nil {
			return fmt.Errorf("%s: %s %q: %w", b.s.bucket, u.Name, k, ErrConflict)
		}
		if err != nil && !IsNotFound(err) {
			return err
		}
	}
	v, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return bk.Put(key(*id), v)
}

// Update loads the record, applies fn and saves it.
func (b Bucket[T]) Update(id int, fn func(*T) error) (*T, error) {
	rec, err := b.Get(id)
	if err != nil {
		return nil, err
	}
	if err := fn(rec); err != nil {
		return nil, err
	}
	*b.s.id(rec) = id
	return rec, b.Put(rec)
}

// Delete removes the record with this ID (no error when absent).
func (b Bucket[T]) Delete(id int) error {
	bk, err := b.bkt()
	if err != nil {
		return err
	}
	return bk.Delete(key(id))
}

// DeleteWhere removes every record matching pred and returns how many.
func (b Bucket[T]) DeleteWhere(pred func(*T) bool) (int, error) {
	hits, err := b.Filter(pred)
	if err != nil {
		return 0, err
	}
	for _, r := range hits {
		if err := b.Delete(*b.s.id(r)); err != nil {
			return 0, err
		}
	}
	return len(hits), nil
}

// The Store methods run the Bucket method in a transaction of their own.

func (s *Store[T]) view(fn func(Bucket[T]) error) error {
	return s.db.View(func(tx *bolt.Tx) error { return fn(s.In(tx)) })
}

func (s *Store[T]) update(fn func(Bucket[T]) error) error {
	return s.db.Update(func(tx *bolt.Tx) error { return fn(s.In(tx)) })
}

// Get returns the record with this ID.
func (s *Store[T]) Get(id int) (out *T, err error) {
	err = s.view(func(b Bucket[T]) error { out, err = b.Get(id); return err })
	return out, err
}

// All returns every record in ID order.
func (s *Store[T]) All() ([]*T, error) { return s.Filter(nil) }

// Filter returns the records matching pred, in ID order.
func (s *Store[T]) Filter(pred func(*T) bool) (out []*T, err error) {
	err = s.view(func(b Bucket[T]) error { out, err = b.Filter(pred); return err })
	return out, err
}

// First returns the first record matching pred.
func (s *Store[T]) First(pred func(*T) bool) (out *T, err error) {
	err = s.view(func(b Bucket[T]) error { out, err = b.First(pred); return err })
	return out, err
}

// Count counts the records matching pred (all when nil).
func (s *Store[T]) Count(pred func(*T) bool) (n int, err error) {
	err = s.view(func(b Bucket[T]) error { n, err = b.Count(pred); return err })
	return n, err
}

// Put inserts or replaces rec.
func (s *Store[T]) Put(rec *T) error {
	return s.update(func(b Bucket[T]) error { return b.Put(rec) })
}

// Update loads the record, applies fn and saves it, atomically.
func (s *Store[T]) Update(id int, fn func(*T) error) (out *T, err error) {
	err = s.update(func(b Bucket[T]) error { out, err = b.Update(id, fn); return err })
	return out, err
}

// Delete removes the record with this ID.
func (s *Store[T]) Delete(id int) error {
	return s.update(func(b Bucket[T]) error { return b.Delete(id) })
}

// DeleteWhere removes the records matching pred.
func (s *Store[T]) DeleteWhere(pred func(*T) bool) (n int, err error) {
	err = s.update(func(b Bucket[T]) error { n, err = b.DeleteWhere(pred); return err })
	return n, err
}
