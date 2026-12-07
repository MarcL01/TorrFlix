package api

import "entgo.io/ent/dialect/sql"

// sqlConflictColumns are the unique (profile, torrent, file_index) columns of watch_progresses.
func sqlConflictColumns() []sql.ConflictOption {
	return []sql.ConflictOption{sql.ConflictColumns("file_index", "profile_progress", "torrent_progress")}
}
