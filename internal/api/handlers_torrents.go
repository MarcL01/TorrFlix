package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2/sse"
	bolt "go.etcd.io/bbolt"

	"github.com/torrflix/torrflix/internal/auth"
	"github.com/torrflix/torrflix/internal/dto"
	"github.com/torrflix/torrflix/internal/engine"
	"github.com/torrflix/torrflix/internal/store"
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

type downloadLinkIn struct {
	ID   int `path:"id" minimum:"1"`
	File int `query:"file" default:"-1" minimum:"-1" doc:"File index; -1 for every finished file as a zip"`
}

func (s *Server) downloadLink(ctx context.Context, in *downloadLinkIn) (*out[DownloadLink], error) {
	user := auth.UserFrom(ctx)
	if user == nil {
		return nil, problem(http.StatusUnauthorized, "unauthorized", "Authentication required")
	}
	u, err := s.Stream.DownloadLink(ctx, user.ID, in.ID, in.File, info(ctx).Origin)
	if err != nil {
		return nil, mapErr(err)
	}
	return &out[DownloadLink]{DownloadLink{URL: u}}, nil
}

func (s *Server) listKept(ctx context.Context, _ *struct{}) (*out[[]KeptDownload], error) {
	l, err := s.Eng.Kept()
	if err != nil {
		return nil, err
	}
	return &out[[]KeptDownload]{l}, nil
}

type deleteKeptIn struct {
	ID          int  `path:"id" minimum:"1"`
	DeleteFiles bool `query:"deleteFiles" default:"true" doc:"false: only stop listing them, the files stay"`
}

func (s *Server) deleteKept(ctx context.Context, in *deleteKeptIn) (*Empty, error) {
	if err := requireOwner(ctx); err != nil {
		return nil, err
	}
	return &Empty{}, mapErr(s.Eng.DeleteKept(in.ID, in.DeleteFiles))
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
	if _, err := s.DB.Torrents.Get(b.TorrentID); err != nil {
		return nil, mapErr(engine.ErrNotFound)
	}
	err := s.DB.Update(func(tx *bolt.Tx) error {
		progress := s.DB.Progress.In(tx)
		wp, err := progress.First(func(w *store.WatchProgress) bool {
			return w.ProfileID == prof.ID && w.TorrentID == b.TorrentID && w.FileIndex == b.FileIndex
		})
		if store.IsNotFound(err) {
			wp, err = &store.WatchProgress{ProfileID: prof.ID, TorrentID: b.TorrentID, FileIndex: b.FileIndex}, nil
		}
		if err != nil {
			return err
		}
		wp.PositionSec, wp.DurationSec, wp.UpdatedAt = b.PositionSec, b.DurationSec, time.Now()
		if b.IMDbID != "" {
			id := b.IMDbID
			wp.ImdbID = &id
		}
		return progress.Put(wp)
	})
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
	_, err := s.DB.Progress.DeleteWhere(func(w *store.WatchProgress) bool {
		return w.ProfileID == prof.ID && w.TorrentID == in.TorrentID && w.FileIndex == in.FileIndex
	})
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
