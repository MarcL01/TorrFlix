package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/torrflix/torrflix/ent"
	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/dto"
)

func (s *Server) getHealth(ctx context.Context, in *Empty) (*out[Health], error) {
	return &out[Health]{Health{OK: true, Version: s.Version}}, nil
}

func (s *Server) getSystem(ctx context.Context, in *Empty) (*out[SystemInfo], error) {
	si := SystemInfo{
		Version: s.Version, PublicAddress: s.Cfg.PublicAddress, DownloadsDir: s.Cfg.Torrent.DownloadsDir,
		PlaysCacheMax: s.Cfg.PlaysCacheMax(), PlaysCacheUsed: s.Eng.PlaysCacheUsed(ctx),
		AuthDisabled: s.Cfg.Auth.Disabled,
	}
	if si.PublicAddress == "" {
		si.PublicAddress = info(ctx).Origin
	}
	if st := s.Eng.Interface(); st != nil {
		si.TorrentInterface = &InterfaceInfo{Name: st.Name, Up: st.Up, Addresses: append([]string{}, st.Addresses...)}
	}
	if s.FFmpeg != nil {
		si.FFmpeg = FFmpegInfo{Available: s.FFmpeg.Available, Version: s.FFmpeg.Version}
	}
	return &out[SystemInfo]{si}, nil
}

func (s *Server) getSetup(ctx context.Context, in *Empty) (*out[SetupStatus], error) {
	needs, err := s.Auth.NeedsSetup(ctx)
	if err != nil {
		return nil, err
	}
	return &out[SetupStatus]{SetupStatus{NeedsSetup: needs, AuthDisabled: s.Auth.Disabled()}}, nil
}

func toUser(u *ent.User) User {
	return User{ID: u.ID, Username: u.Username, CreatedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt}
}

func (s *Server) postSetup(ctx context.Context, in *bodyIn[Credentials]) (*loginOut, error) {
	if len(in.Body.Password) < 8 {
		return nil, problem(http.StatusUnprocessableEntity, "weak-password", "Password must be at least 8 characters.")
	}
	if _, err := s.Auth.Setup(ctx, in.Body.Username, in.Body.Password); err != nil {
		if errors.Is(err, auth.ErrNeedsNoSetup) {
			return nil, problem(http.StatusConflict, "setup-complete", "Setup has already been completed.")
		}
		return nil, err
	}
	// Log the new admin in right away.
	ri := info(ctx)
	u, tok, err := s.Auth.Login(ctx, in.Body.Username, in.Body.Password, ri.IP, ri.UA)
	if err != nil {
		return nil, err
	}
	return &loginOut{SetCookie: s.Auth.NewCookie(tok, ri.Secure), Body: toUser(u)}, nil
}

func (s *Server) login(ctx context.Context, in *bodyIn[Credentials]) (*loginOut, error) {
	ri := info(ctx)
	u, tok, err := s.Auth.Login(ctx, in.Body.Username, in.Body.Password, ri.IP, ri.UA)
	switch {
	case errors.Is(err, auth.ErrRateLimited):
		return nil, problem(http.StatusTooManyRequests, "rate-limited", err.Error())
	case errors.Is(err, auth.ErrBadCredentials):
		return nil, problem(http.StatusUnauthorized, "invalid-credentials", err.Error())
	case err != nil:
		return nil, err
	}
	return &loginOut{SetCookie: s.Auth.NewCookie(tok, ri.Secure), Body: toUser(u)}, nil
}

type logoutIn struct {
	Session string `cookie:"torrflix_session"`
}

func (s *Server) logout(ctx context.Context, in *logoutIn) (*logoutOut, error) {
	_ = s.Auth.Logout(ctx, in.Session)
	return &logoutOut{SetCookie: s.Auth.NewCookie("", info(ctx).Secure)}, nil
}

func (s *Server) me(ctx context.Context, in *Empty) (*out[User], error) {
	u := auth.UserFrom(ctx)
	if u == nil {
		return nil, huma.Error401Unauthorized("not logged in")
	}
	return &out[User]{toUser(u)}, nil
}

var _ = time.Now
var _ dto.User
