package store

import (
	"encoding/json"
	"fmt"

	bolt "go.etcd.io/bbolt"
)

// KV is a typed key/value bucket with string keys (settings, caches).
type KV[V any] struct {
	db     *bolt.DB
	bucket []byte
}

func newKV[V any](db *bolt.DB, bucket string) *KV[V] { return &KV[V]{db, []byte(bucket)} }

func (k *KV[V]) bkt(tx *bolt.Tx) (*bolt.Bucket, error) {
	b := tx.Bucket(k.bucket)
	if b == nil {
		return nil, fmt.Errorf("store: missing bucket %q", k.bucket)
	}
	return b, nil
}

// Get returns the value under key; ok is false when there is none.
func (k *KV[V]) Get(key string) (v V, ok bool, err error) {
	err = k.db.View(func(tx *bolt.Tx) error {
		b, err := k.bkt(tx)
		if err != nil {
			return err
		}
		raw := b.Get([]byte(key))
		if raw == nil {
			return nil
		}
		ok = true
		return json.Unmarshal(raw, &v)
	})
	return v, ok, err
}

// Put stores v under key.
func (k *KV[V]) Put(key string, v V) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return k.db.Update(func(tx *bolt.Tx) error {
		b, err := k.bkt(tx)
		if err != nil {
			return err
		}
		return b.Put([]byte(key), raw)
	})
}

// Delete removes key.
func (k *KV[V]) Delete(key string) error {
	return k.db.Update(func(tx *bolt.Tx) error {
		b, err := k.bkt(tx)
		if err != nil {
			return err
		}
		return b.Delete([]byte(key))
	})
}

// DeleteWhere removes the entries matching pred and returns how many.
func (k *KV[V]) DeleteWhere(pred func(key string, v V) bool) (n int, err error) {
	err = k.db.Update(func(tx *bolt.Tx) error {
		b, err := k.bkt(tx)
		if err != nil {
			return err
		}
		var drop [][]byte
		if err := b.ForEach(func(kb, raw []byte) error {
			var v V
			if json.Unmarshal(raw, &v) == nil && pred(string(kb), v) {
				drop = append(drop, append([]byte(nil), kb...))
			}
			return nil
		}); err != nil {
			return err
		}
		for _, kb := range drop {
			if err := b.Delete(kb); err != nil {
				return err
			}
		}
		n = len(drop)
		return nil
	})
	return n, err
}
