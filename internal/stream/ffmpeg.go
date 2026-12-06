package stream

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// FFmpeg describes the optional ffmpeg/ffprobe installation (exec only, never linked).
type FFmpeg struct {
	Path      string
	ProbePath string
	Version   string
	Available bool
}

// DetectFFmpeg finds ffmpeg (configured path or PATH). Absence disables remuxing.
func DetectFFmpeg(configured string) *FFmpeg {
	f := &FFmpeg{}
	p := configured
	if p == "" {
		p, _ = exec.LookPath("ffmpeg")
	}
	if p == "" {
		return f
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, p, "-version").Output()
	if err != nil {
		return f
	}
	f.Path, f.Available = p, true
	if line, _, _ := strings.Cut(string(out), "\n"); strings.HasPrefix(line, "ffmpeg version ") {
		f.Version, _, _ = strings.Cut(strings.TrimPrefix(line, "ffmpeg version "), " ")
	}
	name := "ffprobe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if cand := filepath.Join(filepath.Dir(p), name); fileExists(cand) {
		f.ProbePath = cand
	} else if lp, err := exec.LookPath("ffprobe"); err == nil {
		f.ProbePath = lp
	}
	return f
}

// Probe reports the first video and audio codec of a URL via ffprobe ("" when unknown).
func (f *FFmpeg) Probe(ctx context.Context, url string) (video, audio string, err error) {
	if f == nil || f.ProbePath == "" {
		return "", "", exec.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, f.ProbePath, "-v", "error", "-show_entries", "stream=codec_type,codec_name",
		"-of", "json", url).Output()
	if err != nil {
		return "", "", err
	}
	var r struct {
		Streams []struct {
			Type string `json:"codec_type"`
			Name string `json:"codec_name"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", "", err
	}
	for _, s := range r.Streams {
		switch {
		case s.Type == "video" && video == "":
			video = s.Name
		case s.Type == "audio" && audio == "":
			audio = s.Name
		}
	}
	return video, audio, nil
}

// RemuxArgs builds the ffmpeg arguments: copy video, optionally transcode audio to AAC,
// fragmented MP4 on stdout.
func RemuxArgs(audioAAC bool) []string {
	a := []string{"-hide_banner", "-loglevel", "error", "-i", "pipe:0", "-map", "0:v:0", "-map", "0:a:0?", "-c:v", "copy"}
	if audioAAC {
		a = append(a, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	} else {
		a = append(a, "-c:a", "copy")
	}
	return append(a, "-sn", "-movflags", "frag_keyframe+empty_moov+default_base_moof", "-f", "mp4", "pipe:1")
}
