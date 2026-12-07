package api

import (
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/meta"
	"github.com/torrflix/torrflix/internal/search"
	"github.com/torrflix/torrflix/internal/store"
)

// problem builds an RFC 9457 problem with a machine-readable type.
func problem(status int, typ, detail string) huma.StatusError {
	return &huma.ErrorModel{Status: status, Type: typ, Title: http.StatusText(status), Detail: detail}
}

// mapErr converts domain errors into problems.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, search.ErrNotConfigured):
		return problem(http.StatusPreconditionFailed, "prowlarr-not-configured", "Prowlarr is not configured yet. Add your Prowlarr URL and API key in Settings.")
	case errors.Is(err, search.ErrReleaseExpired):
		return problem(http.StatusNotFound, "release-expired", err.Error())
	case errors.Is(err, engine.ErrNotFound):
		return problem(http.StatusNotFound, "not-found", "Torrent not found.")
	case errors.Is(err, engine.ErrBadFile):
		return problem(http.StatusNotFound, "file-not-found", "File not found in this torrent.")
	case errors.Is(err, engine.ErrSuspended):
		return problem(http.StatusServiceUnavailable, "interface-down", "The configured torrent network interface is down; torrents are waiting for it.")
	case store.IsNotFound(err):
		return problem(http.StatusNotFound, "not-found", "Not found.")
	case meta.IsNotFound(err):
		return problem(http.StatusNotFound, "title-not-found", "Title not found.")
	}
	var se huma.StatusError
	if errors.As(err, &se) {
		return err
	}
	return problem(http.StatusBadGateway, "upstream-error", err.Error())
}

func badRequest(detail string) error { return problem(http.StatusBadRequest, "bad-request", detail) }
