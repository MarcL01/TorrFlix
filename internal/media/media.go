// Package media classifies files by extension.
package media

import (
	"mime"
	"path"
	"strings"
)

var videoExt = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mkv": "video/x-matroska", ".webm": "video/webm",
	".mov": "video/quicktime", ".avi": "video/x-msvideo", ".wmv": "video/x-ms-wmv", ".flv": "video/x-flv",
	".ts": "video/mp2t", ".m2ts": "video/mp2t", ".mpg": "video/mpeg", ".mpeg": "video/mpeg", ".ogv": "video/ogg",
}

var subExt = map[string]bool{".srt": true, ".vtt": true, ".ass": true, ".ssa": true}

// Ext returns the lower-case extension including the dot.
func Ext(name string) string { return strings.ToLower(path.Ext(strings.ReplaceAll(name, "\\", "/"))) }

func IsVideo(name string) bool { _, ok := videoExt[Ext(name)]; return ok }

func IsSubtitle(name string) bool { return subExt[Ext(name)] }

// MIME returns the content type for a file name.
func MIME(name string) string {
	e := Ext(name)
	if m, ok := videoExt[e]; ok {
		return m
	}
	switch e {
	case ".srt":
		return "application/x-subrip"
	case ".vtt":
		return "text/vtt"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	}
	if m := mime.TypeByExtension(e); m != "" {
		return m
	}
	return "application/octet-stream"
}

// BrowserPlayableContainer reports whether browsers natively play the container (codecs permitting).
func BrowserPlayableContainer(name string) bool {
	switch Ext(name) {
	case ".mp4", ".m4v", ".webm", ".mov":
		return true
	}
	return false
}
