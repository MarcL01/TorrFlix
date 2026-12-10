package api

import "github.com/torrflix/torrflix/internal/dto"

// Wire types live in internal/dto; aliases keep handler code short.
type (
	Health                = dto.Health
	InterfaceInfo         = dto.InterfaceInfo
	FFmpegInfo            = dto.FFmpegInfo
	SystemInfo            = dto.SystemInfo
	SetupStatus           = dto.SetupStatus
	Credentials           = dto.Credentials
	User                  = dto.User
	SetupInput            = dto.SetupInput
	SetupResult           = dto.SetupResult
	SetupConfig           = dto.SetupConfig
	SetupConfigInput      = dto.SetupConfigInput
	NetInterface          = dto.NetInterface
	NetInterfaces         = dto.NetInterfaces
	DirCheckInput         = dto.DirCheckInput
	DirCheck              = dto.DirCheck
	Profile               = dto.Profile
	ProfileCreate         = dto.ProfileCreate
	ProfileUpdate         = dto.ProfileUpdate
	ProfileSelect         = dto.ProfileSelect
	ProwlarrSettings      = dto.ProwlarrSettings
	ProwlarrSettingsSaved = dto.ProwlarrSettingsSaved
	ProwlarrInput         = dto.ProwlarrInput
	ProwlarrTestResult    = dto.ProwlarrTestResult
	MetadataSettings      = dto.MetadataSettings
	MetadataSettingsInput = dto.MetadataSettingsInput
	Indexer               = dto.Indexer
	IndexerSelection      = dto.IndexerSelection
	Quality               = dto.Quality
	Release               = dto.Release
	TitleGroup            = dto.TitleGroup
	IndexerError          = dto.IndexerError
	SearchResult          = dto.SearchResult
	MetaItem              = dto.MetaItem
	CatalogRow            = dto.CatalogRow
	HomeCatalog           = dto.HomeCatalog
	Suggestions           = dto.Suggestions
	Trailer               = dto.Trailer
	Episode               = dto.Episode
	Season                = dto.Season
	MetaDetail            = dto.MetaDetail
	TitleLibrary          = dto.TitleLibrary
	TorrentFile           = dto.TorrentFile
	Torrent               = dto.Torrent
	AddTorrentInput       = dto.AddTorrentInput
	StartJob              = dto.StartJob
	StartError            = dto.StartError
	FileSelection         = dto.FileSelection
	Subtitle              = dto.Subtitle
	Playback              = dto.Playback
	FileStatus            = dto.FileStatus
	ProgressInput         = dto.ProgressInput
	TorrentProgressEvent  = dto.TorrentProgressEvent
	TorrentAdded          = dto.TorrentAdded
	TorrentUpdated        = dto.TorrentUpdated
	TorrentRemovedEvent   = dto.TorrentRemovedEvent
	KeptDownload          = dto.KeptDownload
	DownloadLink          = dto.DownloadLink
	InterfaceStatusEvent  = dto.InterfaceStatusEvent
	IndexersSyncedEvent   = dto.IndexersSyncedEvent
)
