// Package schema holds the ent models (source of truth for the database).
package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// User is an account. A single admin exists for now.
type User struct{ ent.Schema }

func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("username").Unique().NotEmpty(),
		field.String("password_hash").Sensitive(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("last_login_at").Optional().Nillable(),
	}
}

func (User) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("sessions", Session.Type),
	}
}

// Profile is a Netflix-style viewer profile; only watch history is per profile.
type Profile struct{ ent.Schema }

func (Profile) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").NotEmpty().MaxLen(24).Unique(),
		field.String("avatar").Default("crimson"),
		field.String("pin_hash").Optional().Nillable().Sensitive(),
		field.Bool("is_owner").Default(false),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (Profile) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("progress", WatchProgress.Type).Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

// Session is a login session; only the sha256 of the token is stored.
type Session struct{ ent.Schema }

func (Session) Fields() []ent.Field {
	return []ent.Field{
		field.String("token_hash").Unique().NotEmpty(),
		field.Time("expires_at"),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.String("user_agent").Default(""),
		field.String("ip").Default(""),
	}
}

func (Session) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("user", User.Type).Ref("sessions").Unique().Required(),
	}
}

// Setting is a key/value runtime setting with a JSON value.
type Setting struct{ ent.Schema }

func (Setting) Fields() []ent.Field {
	return []ent.Field{
		field.String("key").Unique().NotEmpty(),
		field.JSON("value", map[string]any{}).Optional(),
		field.Bytes("raw").Optional(),
	}
}

// Indexer mirrors a Prowlarr indexer plus the user's exclusion flag.
type Indexer struct{ ent.Schema }

func (Indexer) Fields() []ent.Field {
	return []ent.Field{
		field.Int("prowlarr_id").Unique(),
		field.String("name"),
		field.String("protocol").Default(""),
		field.String("privacy").Default(""),
		field.Bool("enabled_in_prowlarr").Default(true),
		field.Bool("supports_search").Default(true),
		field.JSON("categories", []int{}).Optional(),
		field.Bool("is_excluded").Default(false),
		field.Time("last_synced_at").Default(time.Now),
	}
}

// Torrent is a play or download tracked by the engine.
type Torrent struct{ ent.Schema }

func (Torrent) Fields() []ent.Field {
	return []ent.Field{
		field.String("info_hash").Unique().NotEmpty(),
		field.String("name").Default(""),
		field.Text("magnet").Default(""),
		field.Enum("mode").Values("play", "download"),
		field.Enum("status").Values("resolving", "fetching_metadata", "queued", "downloading", "paused", "waiting_interface", "completed", "error", "removed").Default("resolving"),
		field.Int64("size").Default(0),
		field.Int64("bytes_completed").Default(0),
		field.String("save_dir").Default(""),
		field.String("source_indexer").Default(""),
		field.String("source_guid").Default(""),
		field.String("source_title").Default(""),
		field.String("imdb_id").Optional().Nillable(),
		field.Enum("meta_type").Values("movie", "series").Optional().Nillable(),
		field.Int("season").Optional().Nillable(),
		field.Int("episode").Optional().Nillable(),
		field.String("poster").Optional().Nillable(),
		field.String("background").Optional().Nillable(),
		field.Text("error").Default(""),
		field.Time("added_at").Default(time.Now).Immutable(),
		field.Time("completed_at").Optional().Nillable(),
		field.Time("last_accessed_at").Default(time.Now),
	}
}

func (Torrent) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("files", TorrentFile.Type),
		edge.To("progress", WatchProgress.Type),
	}
}

func (Torrent) Indexes() []ent.Index {
	return []ent.Index{index.Fields("status"), index.Fields("mode")}
}

// TorrentFile is one file inside a torrent.
type TorrentFile struct{ ent.Schema }

func (TorrentFile) Fields() []ent.Field {
	return []ent.Field{
		field.Int("index"),
		field.String("path"),
		field.Int64("size").Default(0),
		field.Int64("bytes_completed").Default(0),
		field.Int("priority").Default(1),
		field.Bool("is_video").Default(false),
		field.String("mime").Default(""),
	}
}

func (TorrentFile) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("torrent", Torrent.Type).Ref("files").Unique().Required(),
	}
}

func (TorrentFile) Indexes() []ent.Index {
	return []ent.Index{index.Fields("index").Edges("torrent").Unique()}
}

// WatchProgress powers "Continue Watching".
type WatchProgress struct{ ent.Schema }

func (WatchProgress) Fields() []ent.Field {
	return []ent.Field{
		field.Int("file_index"),
		field.String("imdb_id").Optional().Nillable(),
		field.Float("position_sec").Default(0),
		field.Float("duration_sec").Default(0),
		field.Time("updated_at").Default(time.Now),
	}
}

func (WatchProgress) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("profile", Profile.Type).Ref("progress").Unique().Required(),
		edge.From("torrent", Torrent.Type).Ref("progress").Unique().Required(),
	}
}

func (WatchProgress) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("file_index").Edges("profile", "torrent").Unique(),
		index.Fields("updated_at"),
	}
}

// MetaCache stores cached provider responses.
type MetaCache struct{ ent.Schema }

func (MetaCache) Fields() []ent.Field {
	return []ent.Field{
		field.String("key").Unique().NotEmpty(),
		field.Bytes("payload"),
		field.Time("expires_at"),
	}
}
