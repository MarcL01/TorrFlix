// Package dto holds the JSON wire types shared by the API, search and meta packages.
package dto

import (
	"net/url"
	"time"
)

// ---- system -------------------------------------------------------------

type Health struct {
	OK      bool   `json:"ok"`
	Version string `json:"version"`
	BootID  string `json:"bootId" doc:"Changes every time the server (re)starts."`
}

type InterfaceInfo struct {
	Name      string   `json:"name"`
	Up        bool     `json:"up"`
	Addresses []string `json:"addresses"`
}

type FFmpegInfo struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	// Encoder for video converted to H.264: "h264_nvenc" (NVIDIA GPU) or "libx264" (CPU).
	Encoder string `json:"encoder,omitempty"`
	GPU     string `json:"gpu,omitempty"`   // the GPU's name, when it is used and known
	NoGPU   string `json:"noGpu,omitempty"` // why the GPU isn't used (empty when hwaccel = "none")
	// MaxResolution caps converted video: "720p", "1080p", "1440p" or "2160p".
	MaxResolution string `json:"maxResolution,omitempty"`
}

type SystemInfo struct {
	Version          string         `json:"version"`
	PublicAddress    string         `json:"publicAddress"`
	TorrentInterface *InterfaceInfo `json:"torrentInterface"`
	DownloadsDir     string         `json:"downloadsDir"`
	CacheDir         string         `json:"cacheDir"`
	PlaysCacheMax    int64          `json:"playsCacheMax"`
	PlaysCacheUsed   int64          `json:"playsCacheUsed"`
	FFmpeg           FFmpegInfo     `json:"ffmpeg"`
	AuthDisabled     bool           `json:"authDisabled"`
}

// ---- setup / auth -------------------------------------------------------

type SetupStatus struct {
	NeedsSetup   bool `json:"needsSetup"`
	AuthDisabled bool `json:"authDisabled"`
	// NeedsAccount: no admin account exists yet (and sign-in is enabled).
	NeedsAccount bool `json:"needsAccount"`
	// Config is set on first run, when no config file exists: setup also chooses these and writes it.
	Config *SetupConfig `json:"config,omitempty"`
}

// SetupConfig holds the current (default) values first-run setup offers.
type SetupConfig struct {
	Path         string `json:"path" doc:"Where the config file will be written."`
	AuthDisabled bool   `json:"authDisabled"`
	Interface    string `json:"interface"`
	DownloadsDir string `json:"downloadsDir"`
	CacheDir     string `json:"cacheDir"`
	CacheMax     string `json:"cacheMax" doc:"Streaming cache size, e.g. \"20GiB\"."`
	// Locked lists the fields set by environment variables (they win over the file): authDisabled,
	// interface, downloadsDir, cacheDir, cacheMax.
	Locked []string `json:"locked"`
}

// SetupConfigInput is what first-run setup writes to the config file. Fields locked by
// environment variables may be omitted.
type SetupConfigInput struct {
	AuthDisabled bool   `json:"authDisabled,omitempty" doc:"No sign-in at all: only behind an authenticating reverse proxy."`
	Interface    string `json:"interface,omitempty" maxLength:"64" doc:"Bind torrent traffic to this interface (VPN kill switch). Empty: default routing."`
	DownloadsDir string `json:"downloadsDir,omitempty" maxLength:"1024"`
	CacheDir     string `json:"cacheDir,omitempty" maxLength:"1024"`
	CacheMax     string `json:"cacheMax,omitempty" maxLength:"16"`
}

// NetInterface is a network interface torrent traffic can be bound to.
type NetInterface struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Up        bool     `json:"up" doc:"Up with a usable address."`
	VPN       bool     `json:"vpn" doc:"The name looks like a VPN tunnel."`
}

type NetInterfaces struct {
	Interfaces []NetInterface `json:"interfaces"`
}

type DirCheckInput struct {
	Path string `json:"path" maxLength:"1024"`
}

// DirCheck describes a folder setup would use (it is created if missing).
type DirCheck struct {
	Path      string `json:"path" doc:"Absolute, cleaned path."`
	Exists    bool   `json:"exists"`
	Writable  bool   `json:"writable"`
	FreeBytes int64  `json:"freeBytes" doc:"Free space on its volume, -1 if unknown."`
	Problem   string `json:"problem,omitempty"`
}

// SetupResult is returned by complete-setup.
type SetupResult struct {
	// User is the signed-in admin (absent when sign-in was turned off).
	User *User `json:"user,omitempty"`
	// Restarting: the server restarts to apply the new config; wait until /api/health reports a new bootId.
	Restarting bool `json:"restarting"`
}

type Credentials struct {
	Username string `json:"username" minLength:"1" maxLength:"64"`
	Password string `json:"password" minLength:"1" maxLength:"256"`
}

// SetupInput is the body of complete-setup.
type SetupInput struct {
	Username    string  `json:"username,omitempty" maxLength:"64" doc:"Required unless sign-in is disabled."`
	Password    string  `json:"password,omitempty" maxLength:"256"`
	ProfileName *string `json:"profileName,omitempty" maxLength:"24" doc:"Name of the owner profile (defaults to the username)."`
	// Config is required on first run (see SetupStatus.config) and ignored otherwise.
	Config *SetupConfigInput `json:"config,omitempty"`
}

type User struct {
	ID          int        `json:"id"`
	Username    string     `json:"username"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt *time.Time `json:"lastLoginAt,omitempty"`
	// Profile is the active profile (omitted when none is selected).
	Profile *Profile `json:"profile,omitempty"`
}

// Profile is a viewer profile; only watch history is per profile.
type Profile struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Avatar  string `json:"avatar" enum:"crimson,amber,emerald,sky,violet,rose,teal,slate,fox,cat,panda,owl,frog,penguin,bunny,bear,koala,raccoon,lion,axolotl,octopus,dino,unicorn,robot,alien,ghost,astronaut,monster,popcorn,cactus,mushroom,ninja"`
	HasPin  bool   `json:"hasPin"`
	IsOwner bool   `json:"isOwner"`
}

// ProfileCreate is the body of create-profile.
type ProfileCreate struct {
	Name   string  `json:"name" minLength:"1" maxLength:"24" doc:"Display name (trimmed, unique case-insensitively)."`
	Avatar string  `json:"avatar" enum:"crimson,amber,emerald,sky,violet,rose,teal,slate,fox,cat,panda,owl,frog,penguin,bunny,bear,koala,raccoon,lion,axolotl,octopus,dino,unicorn,robot,alien,ghost,astronaut,monster,popcorn,cactus,mushroom,ninja"`
	PIN    *string `json:"pin,omitempty" pattern:"^[0-9]{4}$" doc:"Optional 4-digit PIN."`
}

// ProfileUpdate is the body of update-profile.
type ProfileUpdate struct {
	Name   *string `json:"name,omitempty" minLength:"1" maxLength:"24"`
	Avatar *string `json:"avatar,omitempty" enum:"crimson,amber,emerald,sky,violet,rose,teal,slate,fox,cat,panda,owl,frog,penguin,bunny,bear,koala,raccoon,lion,axolotl,octopus,dino,unicorn,robot,alien,ghost,astronaut,monster,popcorn,cactus,mushroom,ninja"`
	PIN    *string `json:"pin,omitempty" pattern:"^([0-9]{4})?$" doc:"4 digits sets the PIN; an empty string removes it."`
}

// ProfileSelect is the body of select-profile.
type ProfileSelect struct {
	PIN string `json:"pin,omitempty" doc:"Required when the profile has a PIN."`
}

// ---- settings -----------------------------------------------------------

type ProwlarrSettings struct {
	URL       string `json:"url"`
	APIKeySet bool   `json:"apiKeySet"`
	// The saved key itself is never returned; its length lets the UI draw a mask.
	APIKeyLength int    `json:"apiKeyLength"`
	Connected    bool   `json:"connected"`
	Version      string `json:"version,omitempty"`
	LastError    string `json:"lastError,omitempty"`
}

type ProwlarrSettingsSaved struct {
	ProwlarrSettings
	Indexers []Indexer `json:"indexers"`
}

type ProwlarrInput struct {
	URL    string `json:"url"`
	APIKey string `json:"apiKey,omitempty" doc:"Omit to keep the stored key."`
}

type ProwlarrTestResult struct {
	OK           bool   `json:"ok"`
	Version      string `json:"version,omitempty"`
	AppName      string `json:"appName,omitempty"`
	Error        string `json:"error,omitempty"`
	IndexerCount *int   `json:"indexerCount,omitempty"`
}

// Keys are write-only: responses carry whether each is set and how long it is.
type MetadataSettings struct {
	TMDBKeySet          bool `json:"tmdbKeySet"`
	TMDBKeyLength       int  `json:"tmdbKeyLength"`
	TraktClientIDSet    bool `json:"traktClientIdSet"`
	TraktClientIDLength int  `json:"traktClientIdLength"`
}

type MetadataSettingsInput struct {
	TMDBKey       *string `json:"tmdbKey,omitempty" doc:"Empty string clears; omit to keep."`
	TraktClientID *string `json:"traktClientId,omitempty" doc:"Empty string clears; omit to keep."`
}

// ---- indexers -----------------------------------------------------------

type Indexer struct {
	ID                int    `json:"id"`
	ProwlarrID        int    `json:"prowlarrId"`
	Name              string `json:"name"`
	Protocol          string `json:"protocol"`
	Privacy           string `json:"privacy"`
	EnabledInProwlarr bool   `json:"enabledInProwlarr"`
	SupportsSearch    bool   `json:"supportsSearch"`
	Searchable        bool   `json:"searchable"`
	Excluded          bool   `json:"excluded"`
}

type IndexerSelection struct {
	ExcludedIDs []int `json:"excludedIds"`
}

// ---- search -------------------------------------------------------------

type Quality struct {
	Resolution string `json:"resolution,omitempty"`
	Source     string `json:"source,omitempty"`
	Codec      string `json:"codec,omitempty"`
	HDR        string `json:"hdr,omitempty"`
	Audio      string `json:"audio,omitempty"`
	LowQuality bool   `json:"lowQuality"`
}

type Release struct {
	GUID        string     `json:"guid"`
	IndexerID   int        `json:"indexerId"`
	Indexer     string     `json:"indexer"`
	Title       string     `json:"title"`
	Size        int64      `json:"size"`
	Seeders     int        `json:"seeders"`
	Leechers    int        `json:"leechers"`
	PublishDate *time.Time `json:"publishDate,omitempty"`
	InfoHash    string     `json:"infoHash,omitempty"`
	HasMagnet   bool       `json:"hasMagnet"`
	Quality     Quality    `json:"quality"`
	Season      *int       `json:"season,omitempty"`
	Episode     *int       `json:"episode,omitempty"`
	IsPack      bool       `json:"isPack"`
	State       string     `json:"state" enum:"none,queued,downloading,paused,completed,playing,waiting_interface,error"`
	TorrentID   *int       `json:"torrentId,omitempty"`
	Progress    *float64   `json:"progress,omitempty"`
}

type TitleGroup struct {
	Key         string    `json:"key"`
	IMDbID      string    `json:"imdbId,omitempty"`
	Type        string    `json:"type" enum:"movie,series"`
	Name        string    `json:"name"`
	Year        *int      `json:"year,omitempty"`
	Poster      string    `json:"poster,omitempty"`
	Background  string    `json:"background,omitempty"`
	Logo        string    `json:"logo,omitempty"`
	Rating      *float64  `json:"rating,omitempty"`
	Genres      []string  `json:"genres"`
	Description string    `json:"description,omitempty"`
	Releases    []Release `json:"releases"`
}

type IndexerError struct {
	Indexer string `json:"indexer"`
	Error   string `json:"error"`
}

type SearchResult struct {
	Query         string         `json:"query"`
	TookMs        int64          `json:"tookMs"`
	Titles        []TitleGroup   `json:"titles"`
	Unmatched     []Release      `json:"unmatched"`
	IndexerErrors []IndexerError `json:"indexerErrors"`
	SearchedAt    *time.Time     `json:"searchedAt,omitempty" doc:"When Prowlarr gave these results. Absent when source=cache had none saved (nothing was searched)."`
	Cached        bool           `json:"cached" doc:"Answered from a saved search instead of asking Prowlarr now."`
}

// ---- catalog / meta -----------------------------------------------------

type MetaItem struct {
	IMDbID      string   `json:"imdbId"`
	Type        string   `json:"type" enum:"movie,series"`
	Name        string   `json:"name"`
	Year        *int     `json:"year,omitempty"`
	Poster      string   `json:"poster,omitempty"`
	Background  string   `json:"background,omitempty"`
	Logo        string   `json:"logo,omitempty"`
	Rating      *float64 `json:"rating,omitempty"`
	Genres      []string `json:"genres"`
	Description string   `json:"description,omitempty"`
	Trailer     string   `json:"trailer,omitempty" doc:"YouTube id of the title's main trailer"`
	Progress    *float64 `json:"progress,omitempty"`
	TorrentID   *int     `json:"torrentId,omitempty"`
	FileIndex   *int     `json:"fileIndex,omitempty"`
	Season      *int     `json:"season,omitempty" doc:"Continue Watching: the episode being watched"`
	Episode     *int     `json:"episode,omitempty"`
}

// LibraryEntry is one video of a title that is already in the library, with
// the active profile's progress in it.
type LibraryEntry struct {
	TorrentID   int        `json:"torrentId"`
	FileIndex   int        `json:"fileIndex"`
	Season      int        `json:"season,omitempty"`
	Episode     int        `json:"episode,omitempty"`
	PositionSec float64    `json:"positionSec" doc:"0 when not started"`
	DurationSec float64    `json:"durationSec"`
	Finished    bool       `json:"finished" doc:"watched to (nearly) the end"`
	WatchedAt   *time.Time `json:"watchedAt,omitempty"`
	Downloaded  bool       `json:"downloaded" doc:"the whole file is on disk"`
}

// TitleLibrary is what the library holds of a title: for a series one entry
// per episode, for a film the best copy.
type TitleLibrary struct {
	Resume  *LibraryEntry  `json:"resume,omitempty" doc:"the most recently watched entry (it may be finished: then the next episode is up)"`
	Entries []LibraryEntry `json:"entries"`
}

type CatalogRow struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	Kind  string     `json:"kind" enum:"continue,downloads,catalog"`
	Items []MetaItem `json:"items"`
}

// Suggestions are titles matching what is being typed in the search box.
type Suggestions struct {
	Items []MetaItem `json:"items"`
}

type HomeCatalog struct {
	Hero *MetaItem    `json:"hero"`
	Rows []CatalogRow `json:"rows"`
}

type Trailer struct {
	YoutubeID string `json:"youtubeId"`
}

type Episode struct {
	Episode   int    `json:"episode"`
	Name      string `json:"name"`
	Overview  string `json:"overview,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Released  string `json:"released,omitempty"`
}

type Season struct {
	Number   int       `json:"number"`
	Episodes []Episode `json:"episodes"`
}

type MetaDetail struct {
	MetaItem
	Runtime  string    `json:"runtime,omitempty"`
	Cast     []string  `json:"cast"`
	Director []string  `json:"director"`
	Trailers []Trailer `json:"trailers"`
	Seasons  []Season  `json:"seasons"`
}

// ---- torrents -----------------------------------------------------------

type TorrentFile struct {
	Index          int    `json:"index"`
	Path           string `json:"path"`
	Name           string `json:"name"`
	Size           int64  `json:"size"`
	BytesCompleted int64  `json:"bytesCompleted"`
	Selected       bool   `json:"selected"`
	IsVideo        bool   `json:"isVideo"`
	IsSubtitle     bool   `json:"isSubtitle"`
}

type Torrent struct {
	ID             int           `json:"id"`
	InfoHash       string        `json:"infoHash"`
	Name           string        `json:"name"`
	Mode           string        `json:"mode" enum:"play,download"`
	Status         string        `json:"status" enum:"resolving,fetching_metadata,queued,downloading,paused,waiting_interface,completed,error,removed"`
	Size           int64         `json:"size"`
	BytesCompleted int64         `json:"bytesCompleted"`
	Progress       float64       `json:"progress"`
	DownRate       int64         `json:"downRate"`
	Peers          int           `json:"peers"`
	ETA            *int64        `json:"eta,omitempty" doc:"Seconds remaining."`
	Error          string        `json:"error,omitempty"`
	IMDbID         string        `json:"imdbId,omitempty"`
	MetaType       string        `json:"metaType,omitempty" enum:"movie,series"`
	Poster         string        `json:"poster,omitempty"`
	Background     string        `json:"background,omitempty"`
	AddedAt        time.Time     `json:"addedAt"`
	CompletedAt    *time.Time    `json:"completedAt,omitempty"`
	Uploaded       int64         `json:"uploaded" doc:"Bytes uploaded to peers; always 0 (TorrFlix never seeds)."`
	Files          []TorrentFile `json:"files"`
}

type AddTorrentInput struct {
	GUID      string `json:"guid,omitempty"`
	IndexerID *int   `json:"indexerId,omitempty"`
	Magnet    string `json:"magnet,omitempty"`
	Mode      string `json:"mode" enum:"play,download"`
	IMDbID    string `json:"imdbId,omitempty"`
	Type      string `json:"type,omitempty" enum:"movie,series"`
	Season    *int   `json:"season,omitempty"`
	Episode   *int   `json:"episode,omitempty"`
	Title     string `json:"title,omitempty"`
}

// StartJob is a torrent being started from a release in the background. Getting
// a release from Prowlarr can take a minute (it may fetch it from the indexer's
// site), longer than a proxy such as Cloudflare keeps one request open.
type StartJob struct {
	ID      string      `json:"id"`
	Done    bool        `json:"done"`
	Torrent *Torrent    `json:"torrent,omitempty"`
	Error   *StartError `json:"error,omitempty"`
}

// StartError is why a start failed, as the problem the API would have answered.
type StartError struct {
	Status int    `json:"status"`
	Type   string `json:"type,omitempty"`
	Detail string `json:"detail"`
}

type FileSelection struct {
	Selected []int `json:"selected"`
}

// ---- playback / progress ------------------------------------------------

type Subtitle struct {
	Label string `json:"label"`
	Lang  string `json:"lang,omitempty"`
	URL   string `json:"url"`
}

type Playback struct {
	StreamURL       string     `json:"streamUrl"`
	CastURL         string     `json:"castUrl"`
	M3UURL          string     `json:"m3uUrl"`
	Mime            string     `json:"mime"`
	BrowserPlayable bool       `json:"browserPlayable"`
	RemuxURL        string     `json:"remuxUrl,omitempty" doc:"ffmpeg remux; add v=copy|hvc1|h264 and t=<seconds> to start elsewhere"`
	VideoCodec      string     `json:"videoCodec,omitempty" doc:"ffprobe codec name, e.g. h264, hevc, av1"`
	VideoBitDepth   int        `json:"videoBitDepth,omitempty"`
	DurationSec     float64    `json:"durationSec,omitempty" doc:"from the file header or ffprobe; the remux stream itself carries no duration"`
	HLSURL          string     `json:"hlsUrl,omitempty" doc:"HLS base: append <copy|hvc1|h264>/index.m3u8 (signed, works without cookies, e.g. AirPlay)"`
	HLSCopy         bool       `json:"hlsCopy,omitempty" doc:"keyframes are known, so HLS can pass the video through (copy/hvc1)"`
	PackageURL      string     `json:"packageUrl,omitempty" doc:"HLS master playlist packaged without ffmpeg (original video and audio, signed); only usable if the device decodes packageCodecs"`
	PackageCodecs   []string   `json:"packageCodecs,omitempty" doc:"RFC 6381 codecs of packageUrl: the video first, then each audio rendition (the default first)"`
	Subtitles       []Subtitle `json:"subtitles"`
	ResumeAt        *float64   `json:"resumeAt,omitempty"`
	Title           string     `json:"title"`
	Poster          string     `json:"poster,omitempty"`
	Background      string     `json:"background,omitempty"`
}

type FileStatus struct {
	Ready         bool  `json:"ready"`
	BufferedBytes int64 `json:"bufferedBytes"`
	DownRate      int64 `json:"downRate"`
	Peers         int   `json:"peers"`
}

type ProgressInput struct {
	TorrentID   int     `json:"torrentId"`
	FileIndex   int     `json:"fileIndex"`
	PositionSec float64 `json:"positionSec"`
	DurationSec float64 `json:"durationSec"`
	IMDbID      string  `json:"imdbId,omitempty"`
}

// ---- events -------------------------------------------------------------

type TorrentProgressEvent struct {
	ID             int     `json:"id"`
	Size           int64   `json:"size" doc:"Total bytes of the selected files; can change when the selection does."`
	BytesCompleted int64   `json:"bytesCompleted"`
	Progress       float64 `json:"progress"`
	DownRate       int64   `json:"downRate"`
	Peers          int     `json:"peers"`
	ETA            *int64  `json:"eta,omitempty"`
	Status         string  `json:"status"`
}

// DownloadLink is a signed URL that saves a file without a session cookie.
type DownloadLink struct {
	URL string `json:"url"`
}

// KeptDownload is a download removed from TorrFlix whose files were kept on disk.
type KeptDownload struct {
	ID       int       `json:"id"`
	Name     string    `json:"name"`
	InfoHash string    `json:"infoHash"`
	Folder   string    `json:"folder" doc:"Folder the files are in"`
	Files    int       `json:"files" doc:"How many of its files are still there"`
	Size     int64     `json:"size" doc:"Bytes they take now"`
	ImdbID   *string   `json:"imdbId,omitempty"`
	Poster   *string   `json:"poster,omitempty"`
	KeptAt   time.Time `json:"keptAt"`
}

type TorrentRemovedEvent struct {
	ID int `json:"id"`
}

type InterfaceStatusEvent struct {
	Name string `json:"name"`
	Up   bool   `json:"up"`
}

type IndexersSyncedEvent struct {
	Count int `json:"count"`
}

// ProxyImg rewrites a third-party image URL to the local image proxy.
func ProxyImg(u string) string {
	if u == "" || len(u) < 4 || u[:4] != "http" {
		return u
	}
	return "/api/img?u=" + url.QueryEscape(u)
}

// ReleaseState maps a torrent's status/mode onto Release.state.
func ReleaseState(status, mode string) string {
	switch status {
	case "completed":
		return "completed"
	case "error":
		return "error"
	case "paused":
		return "paused"
	case "waiting_interface":
		return "waiting_interface"
	case "downloading":
		if mode == "play" {
			return "playing"
		}
		return "downloading"
	case "resolving", "fetching_metadata", "queued":
		return "queued"
	}
	return "none"
}

// TorrentAdded and TorrentUpdated give the two SSE events distinct Go types (Huma maps
// event names by type); they serialize exactly like Torrent.
type TorrentAdded struct{ Torrent }
type TorrentUpdated struct{ Torrent }
