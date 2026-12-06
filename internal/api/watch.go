package api

import "entgo.io/ent/dialect/sql"

// sqlConflictColumns are the unique (user, torrent, file_index) columns of watch_progresses.
func sqlConflictColumns() []sql.ConflictOption {
	return []sql.ConflictOption{sql.ConflictColumns("file_index", "user_progress", "torrent_progress")}
}
