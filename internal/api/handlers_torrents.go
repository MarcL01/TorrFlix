package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2/sse"

	"github.com/torrflix/torrflix/ent"
	entprofile "github.com/torrflix/torrflix/ent/profile"
	enttorrent "github.com/torrflix/torrflix/ent/torrent"
	entwatch "github.com/torrflix/torrflix/ent/watchprogress"
	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/engine"
)

func (s *Server) addTorrent(ctx context.Context, in *bodyIn[AddTorrentInput]) (*out[Torrent], error) {
	b := in.Body
	magnet, title, indexer := strings.TrimSpace(b.Magnet), b.Title, ""
	if magnet == "" {
		if b.GUID == "" || b.IndexerID == nil {
			return nil, badRequest("provide a magnet link, or guid and indexerId of a release from a recent search")
		}
		res, name, err := s.Search.Resolve(ctx, *b.IndexerID, b.GUID)
		if err != nil {
			return nil, mapErr(err)
		}
		magnet, indexer = res.Magnet, name
		if title == "" {
			if r, ok := s.Search.Recent(*b.IndexerID, b.GUID); ok {
				title = r.Title
			}
		}
	}
	req := engine.AddRequest{Magnet: magnet, Mode: b.Mode, IMDbID: b.IMDbID, MetaType: b.Type, Season: b.Season,
		Episode: b.Episode, Title: title, SourceIndexer: indexer, SourceGUID: b.GUID}
	if b.IMDbID != "" && (b.Type == "movie" || b.Type == "series") {
		if d, err := s.Meta.Detail(ctx, b.Type, b.IMDbID); err == nil {
			req.Poster, req.Background = d.Poster, d.Background
			if req.Title == "" {
				req.Title = d.Name
			}
		}
	}
	row, err := s.Eng.Add(ctx, req)
	if err != nil {
		if strings.Contains(err.Error(), "invalid magnet") || strings.Contains(err.Error(), "mode must") {
			return nil, badRequest(err.Error())
		}
		return nil, mapErr(err)
	}
	v, err := s.Eng.View(ctx, row.ID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[Torrent]{v}, nil
}

func (s *Server) listTorrents(ctx context.Context, in *listTorrentsIn) (*out[[]Torrent], error) {
	l, err := s.Eng.List(ctx, in.Mode)
	if err != nil {
		return nil, err
	}
	return &out[[]Torrent]{nonNil(l)}, nil
}

func (s *Server) getTorrent(ctx context.Context, in *IDPath) (*out[Torrent], error) {
	v, err := s.Eng.View(ctx, in.ID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[Torrent]{v}, nil
}

func (s *Server) pauseTorrent(ctx context.Context, in *IDPath) (*Empty, error) {
	return &Empty{}, mapErr(s.Eng.Pause(ctx, in.ID))
}

func (s *Server) resumeTorrent(ctx context.Context, in *IDPath) (*Empty, error) {
	return &Empty{}, mapErr(s.Eng.Resume(ctx, in.ID))
}

func (s *Server) promoteTorrent(ctx context.Context, in *IDPath) (*out[Torrent], error) {
	if err := s.Eng.Promote(ctx, in.ID); err != nil {
		return nil, mapErr(err)
	}
	v, err := s.Eng.View(ctx, in.ID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[Torrent]{v}, nil
}

type setFilesIn struct {
	IDPath
	Body FileSelection
}

func (s *Server) setFiles(ctx context.Context, in *setFilesIn) (*out[Torrent], error) {
	if err := s.Eng.SetFiles(ctx, in.ID, nonNil(in.Body.Selected)); err != nil {
		if strings.Contains(err.Error(), "metadata") {
			return nil, problem(http.StatusConflict, "metadata-pending", err.Error())
		}
		return nil, mapErr(err)
	}
	v, err := s.Eng.View(ctx, in.ID)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[Torrent]{v}, nil
}

type deleteIn struct {
	ID          int  `path:"id" minimum:"1"`
	DeleteFiles bool `query:"deleteFiles" default:"true"`
}

func (s *Server) deleteTorrent(ctx context.Context, in *deleteIn) (*Empty, error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	return &Empty{}, mapErr(s.Eng.Delete(ctx, in.ID, in.DeleteFiles))
}

func (s *Server) playFile(ctx context.Context, in *FilePath) (*out[Playback], error) {
	user := auth.UserFrom(ctx)
	if user == nil {
		return nil, problem(http.StatusUnauthorized, "unauthorized", "Authentication required")
	}
	if _, err := s.Eng.View(ctx, in.ID); err != nil {
		return nil, mapErr(err)
	}
	wctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := s.Eng.WaitMetadata(wctx, in.ID, 90*time.Second); err != nil {
		return nil, mapErr(err)
	}
	if err := s.Eng.Play(ctx, in.ID, in.Index); err != nil {
		return nil, mapErr(err)
	}
	profileID := 0
	if p := auth.ProfileFrom(ctx); p != nil {
		profileID = p.ID
	}
	pb, err := s.Stream.Playback(ctx, user.ID, profileID, in.ID, in.Index, info(ctx).Origin)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[Playback]{pb}, nil
}

func (s *Server) fileStatus(ctx context.Context, in *FilePath) (*out[FileStatus], error) {
	st, err := s.Eng.Status(ctx, in.ID, in.Index)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[FileStatus]{FileStatus{Ready: st.Ready, BufferedBytes: st.BufferedBytes, DownRate: st.DownRate, Peers: st.Peers}}, nil
}

func profileRequired() error {
	return problem(http.StatusConflict, "profile-required", "Select a profile first")
}

func (s *Server) putProgress(ctx context.Context, in *bodyIn[ProgressInput]) (*Empty, error) {
	prof := auth.ProfileFrom(ctx)
	if prof == nil {
		return nil, profileRequired()
	}
	b := in.Body
	if _, err := s.DB.Torrent.Get(ctx, b.TorrentID); err != nil {
		return nil, mapErr(engine.ErrNotFound)
	}
	c := s.DB.WatchProgress.Create().SetProfileID(prof.ID).SetTorrentID(b.TorrentID).SetFileIndex(b.FileIndex).
		SetPositionSec(b.PositionSec).SetDurationSec(b.DurationSec).SetUpdatedAt(time.Now())
	if b.IMDbID != "" {
		c.SetImdbID(b.IMDbID)
	}
	err := c.OnConflict(sqlConflictColumns()...).UpdateNewValues().Exec(ctx)
	if err != nil {
		return nil, err
	}
	return &Empty{}, nil
}

func (s *Server) deleteProgress(ctx context.Context, in *progressDeletePath) (*Empty, error) {
	prof := auth.ProfileFrom(ctx)
	if prof == nil {
		return nil, profileRequired()
	}
	_, err := s.DB.WatchProgress.Delete().Where(entwatch.HasProfileWith(entprofile.ID(prof.ID)),
		entwatch.HasTorrentWith(enttorrent.ID(in.TorrentID)), entwatch.FileIndex(in.FileIndex)).Exec(ctx)
	return &Empty{}, err
}

// events streams the broker to one SSE client with a 15 s heartbeat.
func (s *Server) events(ctx context.Context, in *Empty, send sse.Sender) {
	ch, cancel := s.Bus.Subscribe()
	defer cancel()
	hb := time.NewTicker(15 * time.Second)
	defer hb.Stop()
	_ = send(sse.Message{Comment: "connected", Retry: 3000})
	for {
		select {
		case <-ctx.Done():
			return
		case <-hb.C:
			if send(sse.Message{Comment: "ping"}) != nil {
				return
			}
		case ev, ok := <-ch:
			if !ok {
				return
			}
			var data any = ev.Data
			if t, isT := ev.Data.(dto.Torrent); isT {
				switch ev.Name {
				case "torrent.added":
					data = dto.TorrentAdded{Torrent: t}
				case "torrent.updated":
					data = dto.TorrentUpdated{Torrent: t}
				}
			}
			if send(sse.Message{Data: data}) != nil {
				return
			}
		}
	}
}

var _ = ent.IsNotFound
