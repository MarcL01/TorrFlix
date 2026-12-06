// Package web embeds the built single-page app (web/dist).
package web

import (
	"embed"
	"io/fs"
)

// dist is wiped by `vite build`; dist/.gitkeep is restored by the release tool so this
// directive always compiles. The server serves a fallback page when index.html is missing.
//
//go:embed all:dist
var distFS embed.FS

// Dist returns the built UI rooted at index.html.
func Dist() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return distFS
	}
	return sub
}
