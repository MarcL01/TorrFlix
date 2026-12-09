package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/meta"
	"github.com/torrflix/torrflix/internal/prowlarr"
	"github.com/torrflix/torrflix/internal/search"
	"github.com/torrflix/torrflix/internal/store"
)

// problem builds an RFC 9457 problem with a machine-readable type.
func problem(status int, typ, detail string) huma.StatusError {
	return &huma.ErrorModel{Status: status, Type: typ, Title: http.StatusText(status), Detail: detail}
}

// mapErr converts domain errors into problems. Errors it doesn't know are not shown to
// the client (they can carry paths and internals): they are logged with the request id,
// which the response names instead.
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
	case errors.Is(err, search.ErrNoIndexerAnswered):
		return problem(http.StatusGatewayTimeout, "indexers-timeout", capitalize(err.Error())+". Try again, or check your indexers in Prowlarr.")
	case errors.Is(err, prowlarr.ErrUnreachable):
		return problem(http.StatusBadGateway, "prowlarr-unreachable", capitalize(err.Error())+".")
	case errors.Is(err, prowlarr.ErrNotProwlarr):
		return problem(http.StatusBadGateway, "not-prowlarr", capitalize(err.Error())+".")
	case errors.Is(err, prowlarr.ErrBadDownload):
		return problem(http.StatusBadGateway, "bad-download", capitalize(err.Error())+".")
	case errors.Is(err, engine.ErrBadMagnet):
		return problem(http.StatusBadRequest, "bad-magnet", capitalize(err.Error())+".")
	case errors.Is(err, engine.ErrNoMetadata):
		return problem(http.StatusConflict, "no-metadata", "The torrent's file list isn't known yet. Try again once it has found peers.")
	case errors.Is(err, engine.ErrMoving):
		return problem(http.StatusConflict, "torrent-moving", "This torrent's files are being moved to the downloads folder. Try again in a moment.")
	case errors.Is(err, engine.ErrPartialDelete):
		// The engine lists only file names (no folders), so the text is safe to show.
		return problem(http.StatusConflict, "partial-delete", "Some files could not be deleted (in use, or no permission). They are still listed so you can try again: "+
			strings.TrimPrefix(strings.TrimPrefix(err.Error(), engine.ErrPartialDelete.Error()), ": "))
	case errors.Is(err, engine.ErrKeepMove):
		return &opaqueError{status: http.StatusInternalServerError, typ: "keep-move-failed", err: err,
			detail: "Couldn't move the files out of the streaming cache to keep them, so nothing was removed."}
	case store.IsNotFound(err):
		return problem(http.StatusNotFound, "not-found", "Not found.")
	case meta.IsNotFound(err):
		return problem(http.StatusNotFound, "title-not-found", "Title not found.")
	case errors.Is(err, context.DeadlineExceeded):
		return problem(http.StatusGatewayTimeout, "upstream-timeout", "This took too long (waiting on the torrent swarm or an upstream service). Try again.")
	}
	var se huma.StatusError
	if errors.As(err, &se) {
		return err
	}
	var pe *prowlarr.HTTPError
	if errors.As(err, &pe) {
		return problem(http.StatusBadGateway, "prowlarr-error", pe.Error()) // written for people, body capped
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		where := "an upstream service"
		if u, perr := url.Parse(ue.URL); perr == nil && u.Host != "" {
			where = u.Scheme + "://" + u.Host // no path or query: those may carry keys
		}
		return &opaqueError{status: http.StatusBadGateway, typ: "upstream-unreachable", detail: "Couldn't reach " + where + ".", err: err}
	}
	return &opaqueError{status: http.StatusBadGateway, typ: "upstream-error", err: err}
}

func badRequest(detail string) error { return problem(http.StatusBadRequest, "bad-request", detail) }

// capitalize upper-cases the first letter of a Go-style (lower-case) error message.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// opaqueError is an error whose text stays in the server log. Huma hands it (like
// any non-problem error a handler returns) to NewErrorWithContext, see errorHook.
type opaqueError struct {
	status int
	typ    string
	detail string // shown, followed by the request id; "" for a generic message
	err    error
}

func (e *opaqueError) Error() string { return e.err.Error() }
func (e *opaqueError) Unwrap() error { return e.err }

// ---- request ids ----------------------------------------------------------

type requestIDKey struct{}

func newRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// requestID returns the id the middleware gave the request (a new one outside it).
func requestID(ctx context.Context) string {
	if ctx != nil {
		if id, ok := ctx.Value(requestIDKey{}).(string); ok && id != "" {
			return id
		}
	}
	return newRequestID()
}

// ---- internal errors --------------------------------------------------------

var hookOnce sync.Once

// installErrorHook makes Huma's error responses keep internal error text out of
// responses: 5xx answers and opaqueErrors get a generic detail naming the request id,
// and the error goes to the log. Validation and other client errors are unchanged.
func installErrorHook() {
	hookOnce.Do(func() {
		prev := huma.NewErrorWithContext
		huma.NewErrorWithContext = func(hctx huma.Context, status int, msg string, errs ...error) huma.StatusError {
			return internalError(hctx, status, msg, prev, errs...)
		}
	})
}

func internalError(hctx huma.Context, status int, msg string,
	prev func(huma.Context, int, string, ...error) huma.StatusError, errs ...error) huma.StatusError {
	var op *opaqueError
	for _, e := range errs {
		if e != nil && errors.As(e, &op) {
			break
		}
	}
	if op == nil && status < 500 {
		return prev(hctx, status, msg, errs...)
	}
	typ := "internal-error"
	if op != nil {
		status, typ = op.status, op.typ
	}
	var ctx context.Context
	method, path := "", ""
	if hctx != nil {
		ctx, method, path = hctx.Context(), hctx.Method(), hctx.URL().Path
	}
	id := requestID(ctx)
	var cause error
	if real := errors.Join(errs...); real != nil {
		cause = real
	} else {
		cause = errors.New(msg)
	}
	slog.Default().Error("request failed", "request_id", id, "method", method, "path", path, "status", status, "err", cause)
	detail := "Something went wrong on the server."
	if op != nil && op.detail != "" {
		detail = op.detail
	} else if status == http.StatusBadGateway {
		detail = "An upstream service failed."
	}
	return &huma.ErrorModel{Status: status, Type: typ, Title: http.StatusText(status),
		Detail: fmt.Sprintf("%s The server log has the details (request %s).", detail, id)}
}
