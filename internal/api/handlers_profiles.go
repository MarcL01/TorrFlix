package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/store"
)

func toProfile(p *store.Profile) Profile {
	return Profile{ID: p.ID, Name: p.Name, Avatar: p.Avatar, HasPin: p.PinHash != nil && *p.PinHash != "", IsOwner: p.IsOwner}
}

func toProfilePtr(p *store.Profile) *Profile {
	if p == nil {
		return nil
	}
	v := toProfile(p)
	return &v
}

// requireOwner returns a 403 owner-only problem unless the active profile is the owner.
func requireOwner(ctx context.Context) error {
	if p := auth.ProfileFrom(ctx); p == nil || !p.IsOwner {
		return problem(http.StatusForbidden, "owner-only", "Only the owner profile can do this")
	}
	return nil
}

// profileErr maps auth/ent profile errors to problems.
func profileErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, auth.ErrNameTaken):
		return problem(http.StatusConflict, "profile-name-taken", err.Error())
	case errors.Is(err, auth.ErrProfileLimit):
		return problem(http.StatusConflict, "profile-limit", err.Error())
	case errors.Is(err, auth.ErrOwnerProfile):
		return problem(http.StatusConflict, "owner-profile", err.Error())
	case errors.Is(err, auth.ErrPinRequired):
		return problem(http.StatusForbidden, "pin-required", err.Error())
	case errors.Is(err, auth.ErrInvalidPIN):
		return problem(http.StatusForbidden, "invalid-pin", err.Error())
	case errors.Is(err, auth.ErrPinLocked):
		return problem(http.StatusTooManyRequests, "pin-locked", err.Error())
	case errors.Is(err, auth.ErrRateLimited):
		return problem(http.StatusTooManyRequests, "rate-limited", "Too many PIN attempts, try again in a minute")
	case errors.Is(err, auth.ErrInvalidName), errors.Is(err, auth.ErrInvalidField):
		return problem(http.StatusUnprocessableEntity, "invalid-profile", err.Error())
	case store.IsNotFound(err):
		return problem(http.StatusNotFound, "not-found", "Profile not found.")
	}
	return err
}

func (s *Server) listProfiles(ctx context.Context, in *Empty) (*out[[]Profile], error) {
	ps, err := s.Auth.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	res := make([]Profile, 0, len(ps))
	for _, p := range ps {
		res = append(res, toProfile(p))
	}
	return &out[[]Profile]{res}, nil
}

func (s *Server) createProfile(ctx context.Context, in *bodyIn[ProfileCreate]) (*out[Profile], error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	p, err := s.Auth.CreateProfile(ctx, in.Body.Name, in.Body.Avatar, in.Body.PIN)
	if err != nil {
		return nil, profileErr(err)
	}
	return &out[Profile]{toProfile(p)}, nil
}

func (s *Server) updateProfile(ctx context.Context, in *profileUpdateIn) (*out[Profile], error) {
	cur := auth.ProfileFrom(ctx)
	if cur == nil || (!cur.IsOwner && cur.ID != in.ID) {
		return nil, problem(http.StatusForbidden, "owner-only", "Only the owner profile can do this")
	}
	b := in.Body
	p, err := s.Auth.UpdateProfile(ctx, in.ID, b.Name, b.Avatar, b.PIN)
	if err != nil {
		return nil, profileErr(err)
	}
	return &out[Profile]{toProfile(p)}, nil
}

func (s *Server) deleteProfile(ctx context.Context, in *profileIDPath) (*Empty, error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	if err := s.Auth.DeleteProfile(ctx, in.ID); err != nil {
		return nil, profileErr(err)
	}
	return &Empty{}, nil
}

func (s *Server) selectProfile(ctx context.Context, in *profileSelectIn) (*selectOut, error) {
	ri := info(ctx)
	p, err := s.Auth.VerifySelect(ctx, in.ID, in.Body.PIN, ri.IP)
	if err != nil {
		return nil, profileErr(err)
	}
	return &selectOut{SetCookie: s.Auth.ProfileCookie(p.ID, auth.BindingFrom(ctx), ri.Secure), Body: toProfile(p)}, nil
}
