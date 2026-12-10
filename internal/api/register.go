package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"
)

// Tag names used in the OpenAPI document (Orval splits generated files by tag).
const (
	tagSystem   = "system"
	tagSetup    = "setup"
	tagAuth     = "auth"
	tagSettings = "settings"
	tagIndexers = "indexers"
	tagSearch   = "search"
	tagCatalog  = "catalog"
	tagMeta     = "meta"
	tagTorrents = "torrents"
	tagPlayback = "playback"
	tagProgress = "progress"
	tagEvents   = "events"
	tagProfiles = "profiles"
)

// ---- input / output envelopes ------------------------------------------

type Empty struct{}

type out[T any] struct{ Body T }

type bodyIn[T any] struct{ Body T }

type IDPath struct {
	ID int `path:"id" minimum:"1"`
}

type FilePath struct {
	ID    int `path:"id" minimum:"1"`
	Index int `path:"index" minimum:"0"`
}

type searchIn struct {
	Q          string `query:"q" minLength:"1" doc:"Search text."`
	Type       string `query:"type" enum:"all,movie,series" default:"all"`
	IndexerIDs []int  `query:"indexerIds" explode:"true" doc:"Explicit Prowlarr indexer ids (subset)."`
	Source     string `query:"source" enum:"auto,cache,refresh" default:"auto" doc:"auto: the saved results of this search if there are any, else ask Prowlarr. cache: saved results only. refresh: ask Prowlarr again."`
}

type suggestIn struct {
	Q    string `query:"q" minLength:"1" maxLength:"100" doc:"What has been typed so far."`
	Type string `query:"type" enum:"all,movie,series" default:"all"`
}

type MetaPath struct {
	Type   string `path:"type" enum:"movie,series"`
	IMDbID string `path:"imdbId" pattern:"^tt[0-9]+$"`
}

type releasesIn struct {
	MetaPath
	Season  int    `query:"season" minimum:"0" doc:"0 or omitted = unset."`
	Episode int    `query:"episode" minimum:"0" doc:"0 or omitted = unset."`
	Source  string `query:"source" enum:"auto,cache,refresh" default:"auto" doc:"auto: the saved results of this search if there are any, else ask Prowlarr. cache: saved results only. refresh: ask Prowlarr again."`
}

type listTorrentsIn struct {
	Mode string `query:"mode" enum:"play,download" doc:"Filter by mode."`
}

type loginOut struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      User
}

type logoutOut struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

type selectOut struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      Profile
}

type profileIDPath struct {
	ID int `path:"id" minimum:"1"`
}

type profileUpdateIn struct {
	ID   int `path:"id" minimum:"1"`
	Body ProfileUpdate
}

type profileSelectIn struct {
	ID   int `path:"id" minimum:"1"`
	Body ProfileSelect
}

type progressDeletePath struct {
	TorrentID int `path:"torrentId"`
	FileIndex int `path:"fileIndex"`
}

func op(method, path, id, tag, summary string) huma.Operation {
	return huma.Operation{OperationID: id, Method: method, Path: path, Tags: []string{tag}, Summary: summary}
}

// Register wires every operation onto the Huma API.
func (s *Server) Register(api huma.API) {
	// system
	huma.Register(api, op("GET", "/api/health", "get-health", tagSystem, "Liveness probe"), s.getHealth)
	huma.Register(api, op("GET", "/api/system", "get-system", tagSystem, "Server information"), s.getSystem)

	// setup / auth
	huma.Register(api, op("GET", "/api/setup", "get-setup", tagSetup, "First-run setup state"), s.getSetup)
	huma.Register(api, op("POST", "/api/setup", "complete-setup", tagSetup, "Finish first-run setup: write the config file (first run only), create the admin account and owner profile"), s.postSetup)
	huma.Register(api, op("GET", "/api/setup/interfaces", "list-setup-interfaces", tagSetup, "Network interfaces torrent traffic can be bound to (first run only)"), s.getSetupInterfaces)
	huma.Register(api, op("POST", "/api/setup/check-dir", "check-setup-dir", tagSetup, "Check a folder setup would use: writable, free space (first run only)"), s.checkSetupDir)
	huma.Register(api, op("POST", "/api/auth/login", "login", tagAuth, "Log in"), s.login)
	huma.Register(api, op("POST", "/api/auth/logout", "logout", tagAuth, "Log out"), s.logout)
	huma.Register(api, op("GET", "/api/auth/me", "get-me", tagAuth, "Current user"), s.me)

	// profiles
	huma.Register(api, op("GET", "/api/profiles", "list-profiles", tagProfiles, "List profiles (owner first)"), s.listProfiles)
	huma.Register(api, op("POST", "/api/profiles", "create-profile", tagProfiles, "Create a profile (owner only)"), s.createProfile)
	huma.Register(api, op("PUT", "/api/profiles/{id}", "update-profile", tagProfiles, "Update a profile (owner, or the profile itself)"), s.updateProfile)
	huma.Register(api, op("DELETE", "/api/profiles/{id}", "delete-profile", tagProfiles, "Delete a profile and its watch history (owner only)"), s.deleteProfile)
	huma.Register(api, op("POST", "/api/profiles/{id}/select", "select-profile", tagProfiles, "Select the active profile (PIN if set)"), s.selectProfile)

	// settings
	huma.Register(api, op("GET", "/api/settings/prowlarr", "get-prowlarr-settings", tagSettings, "Prowlarr connection"), s.getProwlarr)
	huma.Register(api, op("PUT", "/api/settings/prowlarr", "save-prowlarr-settings", tagSettings, "Validate, save and sync Prowlarr"), s.putProwlarr)
	huma.Register(api, op("POST", "/api/settings/prowlarr/test", "test-prowlarr", tagSettings, "Test a Prowlarr connection"), s.testProwlarr)
	huma.Register(api, op("GET", "/api/settings/metadata", "get-metadata-settings", tagSettings, "Metadata provider keys (set flags only)"), s.getMetadata)
	huma.Register(api, op("PUT", "/api/settings/metadata", "save-metadata-settings", tagSettings, "Save metadata provider keys"), s.putMetadata)

	// indexers
	huma.Register(api, op("GET", "/api/indexers", "list-indexers", tagIndexers, "List synced indexers"), s.listIndexers)
	huma.Register(api, op("POST", "/api/indexers/sync", "sync-indexers", tagIndexers, "Sync indexers from Prowlarr"), s.syncIndexers)
	huma.Register(api, op("PUT", "/api/indexers/selection", "save-indexer-selection", tagIndexers, "Set excluded indexers"), s.putSelection)

	// search
	huma.Register(api, op("GET", "/api/search", "search", tagSearch, "Search releases grouped by title"), s.search)

	// catalog / meta
	huma.Register(api, op("GET", "/api/catalog/home", "get-home-catalog", tagCatalog, "Home page rows"), s.homeCatalog)
	huma.Register(api, op("GET", "/api/catalog/watch-now", "get-watch-now", tagCatalog, "Downloads that can be streamed now, one per title"), s.watchNow)
	huma.Register(api, op("GET", "/api/meta/suggest", "suggest-titles", tagMeta, "Titles matching what is being typed (Cinemeta; no Prowlarr search)"), s.suggest)
	huma.Register(api, op("GET", "/api/meta/{type}/{imdbId}", "get-meta", tagMeta, "Title details"), s.getMeta)
	huma.Register(api, op("GET", "/api/meta/{type}/{imdbId}/releases", "get-meta-releases", tagMeta, "Releases scoped to a title"), s.metaReleases)
	huma.Register(api, op("GET", "/api/meta/{type}/{imdbId}/library", "get-meta-library", tagMeta, "What the library holds of a title, with the profile's progress"), s.metaLibrary)

	// torrents
	huma.Register(api, op("POST", "/api/torrents", "add-torrent", tagTorrents, "Add a torrent (idempotent by info hash)"), s.addTorrent)
	huma.Register(api, op("POST", "/api/torrent-starts", "start-torrent", tagTorrents,
		"Add a torrent in the background (answers within 2 s; poll the job when not done)"), s.startTorrent)
	huma.Register(api, op("GET", "/api/torrent-starts/{id}", "get-torrent-start", tagTorrents,
		"Wait up to 20 s for a background start"), s.torrentStart)
	huma.Register(api, op("GET", "/api/torrents", "list-torrents", tagTorrents, "List torrents"), s.listTorrents)
	huma.Register(api, op("GET", "/api/torrents/{id}", "get-torrent", tagTorrents, "Torrent with files"), s.getTorrent)
	huma.Register(api, op("POST", "/api/torrents/{id}/pause", "pause-torrent", tagTorrents, "Pause"), s.pauseTorrent)
	huma.Register(api, op("POST", "/api/torrents/{id}/resume", "resume-torrent", tagTorrents, "Resume"), s.resumeTorrent)
	huma.Register(api, op("POST", "/api/torrents/{id}/promote", "promote-torrent", tagTorrents, "Promote a play to a download"), s.promoteTorrent)
	huma.Register(api, op("PUT", "/api/torrents/{id}/files", "set-torrent-files", tagTorrents, "Select files to download"), s.setFiles)
	del := op("DELETE", "/api/torrents/{id}", "delete-torrent", tagTorrents, "Remove a torrent")
	huma.Register(api, del, s.deleteTorrent)
	huma.Register(api, op("POST", "/api/torrents/{id}/download-link", "download-link", tagTorrents, "Signed link that saves a file (or all as a zip) without a session cookie"), s.downloadLink)
	huma.Register(api, op("GET", "/api/kept", "list-kept", tagTorrents, "Removed downloads whose files were kept on disk"), s.listKept)
	huma.Register(api, op("DELETE", "/api/kept/{id}", "delete-kept", tagTorrents, "Delete kept files from disk, or stop listing them"), s.deleteKept)

	// playback
	huma.Register(api, op("POST", "/api/torrents/{id}/files/{index}/play", "play-file", tagPlayback, "Start playback of a file"), s.playFile)
	huma.Register(api, op("GET", "/api/torrents/{id}/files/{index}/status", "get-file-status", tagPlayback, "Buffering status"), s.fileStatus)

	// progress
	huma.Register(api, op("PUT", "/api/progress", "save-progress", tagProgress, "Save watch progress"), s.putProgress)
	huma.Register(api, op("DELETE", "/api/progress/{torrentId}/{fileIndex}", "delete-progress", tagProgress, "Clear watch progress"), s.deleteProgress)

	// events (SSE)
	defer nullableRefs(api)
	events := op("GET", "/api/events", "stream-events", tagEvents, "Server-sent events")
	// Keep caches and reverse proxies (nginx buffers by default) from holding back live updates.
	events.Middlewares = huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
		ctx.SetHeader("Cache-Control", "no-cache, no-transform")
		ctx.SetHeader("X-Accel-Buffering", "no")
		next(ctx)
	}}
	sse.Register(api, events, map[string]any{
		"torrent.added":    TorrentAdded{},
		"torrent.updated":  TorrentUpdated{},
		"torrent.progress": TorrentProgressEvent{},
		"torrent.removed":  TorrentRemovedEvent{},
		"interface.status": InterfaceStatusEvent{},
		"indexers.synced":  IndexersSyncedEvent{},
	}, s.events)
}

var _ = context.Background

// nullableRefs marks `$ref` properties as `oneOf [$ref, null]` (Huma cannot express
// nullable object references through struct tags).
func nullableRefs(api huma.API) {
	schemas := api.OpenAPI().Components.Schemas
	for _, p := range [][2]string{{"SystemInfo", "torrentInterface"}, {"HomeCatalog", "hero"}, {"User", "profile"}} {
		sc := schemas.Map()[p[0]]
		if sc == nil || sc.Properties[p[1]] == nil {
			continue
		}
		inner := sc.Properties[p[1]]
		sc.Properties[p[1]] = &huma.Schema{OneOf: []*huma.Schema{inner, {Type: "null"}}}
	}
}
