-- Create "indexers" table
CREATE TABLE `indexers` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `prowlarr_id` integer NOT NULL, `name` text NOT NULL, `protocol` text NOT NULL DEFAULT (''), `privacy` text NOT NULL DEFAULT (''), `enabled_in_prowlarr` bool NOT NULL DEFAULT (true), `supports_search` bool NOT NULL DEFAULT (true), `categories` json NULL, `is_excluded` bool NOT NULL DEFAULT (false), `last_synced_at` datetime NOT NULL);
-- Create index "indexers_prowlarr_id_key" to table: "indexers"
CREATE UNIQUE INDEX `indexers_prowlarr_id_key` ON `indexers` (`prowlarr_id`);
-- Create "meta_caches" table
CREATE TABLE `meta_caches` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `payload` blob NOT NULL, `expires_at` datetime NOT NULL);
-- Create index "meta_caches_key_key" to table: "meta_caches"
CREATE UNIQUE INDEX `meta_caches_key_key` ON `meta_caches` (`key`);
-- Create "sessions" table
CREATE TABLE `sessions` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `token_hash` text NOT NULL, `expires_at` datetime NOT NULL, `created_at` datetime NOT NULL, `user_agent` text NOT NULL DEFAULT (''), `ip` text NOT NULL DEFAULT (''), `user_sessions` integer NOT NULL, CONSTRAINT `sessions_users_sessions` FOREIGN KEY (`user_sessions`) REFERENCES `users` (`id`) ON DELETE NO ACTION);
-- Create index "sessions_token_hash_key" to table: "sessions"
CREATE UNIQUE INDEX `sessions_token_hash_key` ON `sessions` (`token_hash`);
-- Create "settings" table
CREATE TABLE `settings` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `value` json NULL, `raw` blob NULL);
-- Create index "settings_key_key" to table: "settings"
CREATE UNIQUE INDEX `settings_key_key` ON `settings` (`key`);
-- Create "torrents" table
CREATE TABLE `torrents` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `info_hash` text NOT NULL, `name` text NOT NULL DEFAULT (''), `magnet` text NOT NULL DEFAULT (''), `mode` text NOT NULL, `status` text NOT NULL DEFAULT ('resolving'), `size` integer NOT NULL DEFAULT (0), `bytes_completed` integer NOT NULL DEFAULT (0), `save_dir` text NOT NULL DEFAULT (''), `source_indexer` text NOT NULL DEFAULT (''), `source_guid` text NOT NULL DEFAULT (''), `source_title` text NOT NULL DEFAULT (''), `imdb_id` text NULL, `meta_type` text NULL, `season` integer NULL, `episode` integer NULL, `poster` text NULL, `background` text NULL, `error` text NOT NULL DEFAULT (''), `added_at` datetime NOT NULL, `completed_at` datetime NULL, `last_accessed_at` datetime NOT NULL);
-- Create index "torrents_info_hash_key" to table: "torrents"
CREATE UNIQUE INDEX `torrents_info_hash_key` ON `torrents` (`info_hash`);
-- Create index "torrent_status" to table: "torrents"
CREATE INDEX `torrent_status` ON `torrents` (`status`);
-- Create index "torrent_mode" to table: "torrents"
CREATE INDEX `torrent_mode` ON `torrents` (`mode`);
-- Create "torrent_files" table
CREATE TABLE `torrent_files` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `index` integer NOT NULL, `path` text NOT NULL, `size` integer NOT NULL DEFAULT (0), `bytes_completed` integer NOT NULL DEFAULT (0), `priority` integer NOT NULL DEFAULT (1), `is_video` bool NOT NULL DEFAULT (false), `mime` text NOT NULL DEFAULT (''), `torrent_files` integer NOT NULL, CONSTRAINT `torrent_files_torrents_files` FOREIGN KEY (`torrent_files`) REFERENCES `torrents` (`id`) ON DELETE NO ACTION);
-- Create index "torrentfile_index_torrent_files" to table: "torrent_files"
CREATE UNIQUE INDEX `torrentfile_index_torrent_files` ON `torrent_files` (`index`, `torrent_files`);
-- Create "users" table
CREATE TABLE `users` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `username` text NOT NULL, `password_hash` text NOT NULL, `created_at` datetime NOT NULL, `last_login_at` datetime NULL);
-- Create index "users_username_key" to table: "users"
CREATE UNIQUE INDEX `users_username_key` ON `users` (`username`);
-- Create "watch_progresses" table
CREATE TABLE `watch_progresses` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `file_index` integer NOT NULL, `imdb_id` text NULL, `position_sec` real NOT NULL DEFAULT (0), `duration_sec` real NOT NULL DEFAULT (0), `updated_at` datetime NOT NULL, `torrent_progress` integer NOT NULL, `user_progress` integer NOT NULL, CONSTRAINT `watch_progresses_torrents_progress` FOREIGN KEY (`torrent_progress`) REFERENCES `torrents` (`id`) ON DELETE NO ACTION, CONSTRAINT `watch_progresses_users_progress` FOREIGN KEY (`user_progress`) REFERENCES `users` (`id`) ON DELETE NO ACTION);
-- Create index "watchprogress_file_index_user_progress_torrent_progress" to table: "watch_progresses"
CREATE UNIQUE INDEX `watchprogress_file_index_user_progress_torrent_progress` ON `watch_progresses` (`file_index`, `user_progress`, `torrent_progress`);
-- Create index "watchprogress_updated_at" to table: "watch_progresses"
CREATE INDEX `watchprogress_updated_at` ON `watch_progresses` (`updated_at`);
