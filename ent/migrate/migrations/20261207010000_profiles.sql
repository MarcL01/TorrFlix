-- Create "profiles" table
CREATE TABLE `profiles` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `name` text NOT NULL, `avatar` text NOT NULL DEFAULT ('crimson'), `pin_hash` text NULL, `is_owner` bool NOT NULL DEFAULT (false), `created_at` datetime NOT NULL);
-- Create index "profiles_name_key" to table: "profiles"
CREATE UNIQUE INDEX `profiles_name_key` ON `profiles` (`name`);
-- Seed the owner profile from the first existing user (upgrade of a pre-profiles database)
INSERT INTO `profiles` (`name`, `avatar`, `is_owner`, `created_at`) SELECT substr(`username`, 1, 24), 'crimson', 1, CURRENT_TIMESTAMP FROM `users` ORDER BY `id` LIMIT 1;
-- Rebuild "watch_progresses" so progress belongs to a profile instead of a user
CREATE TABLE `new_watch_progresses` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `file_index` integer NOT NULL, `imdb_id` text NULL, `position_sec` real NOT NULL DEFAULT (0), `duration_sec` real NOT NULL DEFAULT (0), `updated_at` datetime NOT NULL, `profile_progress` integer NOT NULL, `torrent_progress` integer NOT NULL, CONSTRAINT `watch_progresses_profiles_progress` FOREIGN KEY (`profile_progress`) REFERENCES `profiles` (`id`) ON DELETE CASCADE, CONSTRAINT `watch_progresses_torrents_progress` FOREIGN KEY (`torrent_progress`) REFERENCES `torrents` (`id`) ON DELETE NO ACTION);
INSERT INTO `new_watch_progresses` (`id`, `file_index`, `imdb_id`, `position_sec`, `duration_sec`, `updated_at`, `profile_progress`, `torrent_progress`) SELECT `id`, `file_index`, `imdb_id`, `position_sec`, `duration_sec`, `updated_at`, (SELECT `id` FROM `profiles` ORDER BY `id` LIMIT 1), `torrent_progress` FROM `watch_progresses` WHERE EXISTS (SELECT 1 FROM `profiles`);
DROP TABLE `watch_progresses`;
ALTER TABLE `new_watch_progresses` RENAME TO `watch_progresses`;
-- Create index "watchprogress_file_index_profile_progress_torrent_progress" to table: "watch_progresses"
CREATE UNIQUE INDEX `watchprogress_file_index_profile_progress_torrent_progress` ON `watch_progresses` (`file_index`, `profile_progress`, `torrent_progress`);
-- Create index "watchprogress_updated_at" to table: "watch_progresses"
CREATE INDEX `watchprogress_updated_at` ON `watch_progresses` (`updated_at`);
