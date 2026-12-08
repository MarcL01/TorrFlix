package store

import "time"

// User is an account. A single admin exists for now.
type User struct {
	ID           int        `json:"id"`
	Username     string     `json:"username"`
	PasswordHash string     `json:"passwordHash"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastLoginAt  *time.Time `json:"lastLoginAt,omitempty"`
}

// Session is a login session; only the sha256 of the token is stored.
type Session struct {
	ID        int       `json:"id"`
	UserID    int       `json:"userId"`
	TokenHash string    `json:"tokenHash"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
	UserAgent string    `json:"userAgent"`
	IP        string    `json:"ip"`
}

// Profile is a Netflix-style viewer profile; only watch history is per profile.
type Profile struct {
	ID        int       `json:"id"`
	Name      string    `json:"name"`
	Avatar    string    `json:"avatar"`
	PinHash   *string   `json:"pinHash,omitempty"`
	IsOwner   bool      `json:"isOwner"`
	CreatedAt time.Time `json:"createdAt"`
}

// Indexer mirrors a Prowlarr indexer plus the user's exclusion flag.
type Indexer struct {
	ID                int       `json:"id"`
	ProwlarrID        int       `json:"prowlarrId"`
	Name              string    `json:"name"`
	Protocol          string    `json:"protocol"`
	Privacy           string    `json:"privacy"`
	EnabledInProwlarr bool      `json:"enabledInProwlarr"`
	SupportsSearch    bool      `json:"supportsSearch"`
	Categories        []int     `json:"categories,omitempty"`
	IsExcluded        bool      `json:"isExcluded"`
	LastSyncedAt      time.Time `json:"lastSyncedAt"`
}

// Torrent modes.
const (
	ModePlay     = "play"
	ModeDownload = "download"
)

// Torrent statuses.
const (
	StatusResolving        = "resolving"
	StatusFetchingMetadata = "fetching_metadata"
	StatusQueued           = "queued"
	StatusDownloading      = "downloading"
	StatusPaused           = "paused"
	StatusWaitingInterface = "waiting_interface"
	StatusCompleted        = "completed"
	StatusError            = "error"
	StatusRemoved          = "removed"
)

// Torrent is a play or download tracked by the engine, with its files.
type Torrent struct {
	ID             int           `json:"id"`
	InfoHash       string        `json:"infoHash"`
	Name           string        `json:"name"`
	Magnet         string        `json:"magnet"`
	Mode           string        `json:"mode"`
	Status         string        `json:"status"`
	Size           int64         `json:"size"`
	BytesCompleted int64         `json:"bytesCompleted"`
	SaveDir        string        `json:"saveDir"`
	SourceIndexer  string        `json:"sourceIndexer"`
	SourceGUID     string        `json:"sourceGuid"`
	SourceTitle    string        `json:"sourceTitle"`
	ImdbID         *string       `json:"imdbId,omitempty"`
	MetaType       *string       `json:"metaType,omitempty"`
	Season         *int          `json:"season,omitempty"`
	Episode        *int          `json:"episode,omitempty"`
	Poster         *string       `json:"poster,omitempty"`
	Background     *string       `json:"background,omitempty"`
	Error          string        `json:"error"`
	AddedAt        time.Time     `json:"addedAt"`
	CompletedAt    *time.Time    `json:"completedAt,omitempty"`
	LastAccessedAt time.Time     `json:"lastAccessedAt"`
	Files          []TorrentFile `json:"files,omitempty"`
}

// File returns the torrent's file with this index.
func (t *Torrent) File(index int) (*TorrentFile, bool) {
	for i := range t.Files {
		if t.Files[i].Index == index {
			return &t.Files[i], true
		}
	}
	return nil, false
}

// TorrentFile is one file inside a torrent.
type TorrentFile struct {
	Index          int    `json:"index"`
	Path           string `json:"path"`
	Size           int64  `json:"size"`
	BytesCompleted int64  `json:"bytesCompleted"`
	Priority       int    `json:"priority"`
	IsVideo        bool   `json:"isVideo"`
	Mime           string `json:"mime"`
}

// WatchProgress powers "Continue Watching": one per profile, torrent and file.
type WatchProgress struct {
	ID          int       `json:"id"`
	ProfileID   int       `json:"profileId"`
	TorrentID   int       `json:"torrentId"`
	FileIndex   int       `json:"fileIndex"`
	ImdbID      *string   `json:"imdbId,omitempty"`
	PositionSec float64   `json:"positionSec"`
	DurationSec float64   `json:"durationSec"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Finished reports whether the file was watched to the end, Netflix style: the
// last 5% (at least the last minute) counts, so stopping in the credits does.
// An unknown duration (0) never finishes.
func (w *WatchProgress) Finished() bool {
	if w.DurationSec <= 0 {
		return false
	}
	return w.DurationSec-w.PositionSec <= max(60, w.DurationSec*0.05)
}

// ResumeAt is where playback picks up again: the saved position, unless the
// file was barely started (0) or finished (0: start over).
func (w *WatchProgress) ResumeAt() float64 {
	if w.PositionSec <= 5 || w.Finished() {
		return 0
	}
	return w.PositionSec
}

// MetaEntry is a cached provider response.
type MetaEntry struct {
	Payload   []byte    `json:"payload"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// KeptFiles is a download removed from TorrFlix whose files were kept on
// disk: exactly which files, so they can still be found and deleted later
// (and nothing else in the downloads folder ever is).
type KeptFiles struct {
	ID       int       `json:"id"`
	InfoHash string    `json:"infoHash"`
	Name     string    `json:"name"`
	SaveDir  string    `json:"saveDir"`
	Files    []string  `json:"files"` // paths relative to SaveDir, slash-separated
	ImdbID   *string   `json:"imdbId,omitempty"`
	Poster   *string   `json:"poster,omitempty"`
	KeptAt   time.Time `json:"keptAt"`
}
