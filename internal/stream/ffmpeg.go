package stream

import (
	"context"
	"encoding/json"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// FFmpeg describes the optional ffmpeg/ffprobe installation (exec only, never linked).
type FFmpeg struct {
	Path      string
	ProbePath string
	Version   string
	Available bool
	// GPU is set when video converted to H.264 is encoded on an NVIDIA GPU;
	// GPUError says why not when the GPU was wanted (hwaccel auto or nvenc).
	GPU      *GPU
	GPUError string
	// MaxWidth caps converted video (0: DefaultMaxWidth); MaxResolution is the
	// ffmpeg.max_resolution it came from ("1080p"), for display.
	MaxWidth      int
	MaxResolution string
}

// DefaultMaxWidth is the 1080p cap converted video gets unless configured otherwise.
const DefaultMaxWidth = 1920

// maxWidth is the configured cap for converted video.
func (f *FFmpeg) maxWidth() int {
	if f == nil || f.MaxWidth <= 0 {
		return DefaultMaxWidth
	}
	return f.MaxWidth
}

// Encoder is the H.264 encoder used for converted video.
func (f *FFmpeg) Encoder() string {
	if f != nil && f.GPU != nil {
		return EncoderNVENC
	}
	return EncoderCPU
}

// gpuFor is the GPU to convert with in video mode v (nil: the CPU, or no conversion).
func (f *FFmpeg) gpuFor(v string) *GPU {
	if f == nil || v != VideoH264 {
		return nil
	}
	return f.GPU
}

// DetectFFmpeg finds ffmpeg (configured path or PATH). Absence disables remuxing.
// hwaccel is "none" to always encode on the CPU; otherwise ("auto", "nvenc") an
// NVIDIA GPU that passes a test encode is used for H.264.
func DetectFFmpeg(configured, hwaccel string) *FFmpeg {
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
	if hwaccel != "none" {
		if g, err := detectNVENC(p); err != nil {
			f.GPUError = err.Error()
		} else {
			f.GPU = g
		}
	}
	return f
}

// ProbeInfo is what ffprobe reports about a file: the first video and audio
// codec ("" when absent or unknown), the video pixel format and the duration.
type ProbeInfo struct {
	Video, Audio string
	PixFmt       string
	Depth        int       // video bit depth when the container says so (else guessed from PixFmt)
	Duration     float64   // seconds; 0 when unknown
	Keyframes    []float64 // video keyframe times in seconds (MKV/WebM index); nil when unknown
}

// BitDepth is the video bit depth (0 when unknown).
func (p ProbeInfo) BitDepth() int {
	switch {
	case p.Depth > 0:
		return p.Depth
	case p.PixFmt == "":
		return 0
	case strings.Contains(p.PixFmt, "p10"):
		return 10
	case strings.Contains(p.PixFmt, "p12"):
		return 12
	}
	return 8
}

// Probe asks ffprobe about the media at url.
func (f *FFmpeg) Probe(ctx context.Context, url string) (ProbeInfo, error) {
	var pi ProbeInfo
	if f == nil || f.ProbePath == "" {
		return pi, exec.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, f.ProbePath, "-v", "error",
		"-show_entries", "stream=codec_type,codec_name,pix_fmt:format=duration", "-of", "json", url).Output()
	if err != nil {
		return pi, err
	}
	return parseProbe(out)
}

func parseProbe(out []byte) (ProbeInfo, error) {
	var pi ProbeInfo
	var r struct {
		Streams []struct {
			Type   string `json:"codec_type"`
			Name   string `json:"codec_name"`
			PixFmt string `json:"pix_fmt"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return pi, err
	}
	for _, s := range r.Streams {
		switch {
		case s.Type == "video" && pi.Video == "" && s.Name != "mjpeg" && s.Name != "png":
			pi.Video, pi.PixFmt = s.Name, s.PixFmt // (cover art is reported as a video stream)
		case s.Type == "audio" && pi.Audio == "":
			pi.Audio = s.Name
		}
	}
	if d, err := strconv.ParseFloat(r.Format.Duration, 64); err == nil && d > 0 && !math.IsInf(d, 0) {
		pi.Duration = d
	}
	return pi, nil
}

// Video modes for the browser remux.
const (
	VideoCopy = "copy" // pass the video through untouched
	VideoHVC1 = "hvc1" // pass HEVC through, tagged hvc1 (what Safari and Chrome expect in MP4)
	VideoH264 = "h264" // re-encode to 8-bit H.264, which every browser decodes
)

// RemuxOptions describe one browser remux.
type RemuxOptions struct {
	Input    string  // ffmpeg input: a URL (seekable) or "pipe:0"
	Start    float64 // start this many seconds in
	Video    string  // VideoCopy, VideoHVC1 or VideoH264
	AudioAAC bool    // re-encode audio to stereo AAC (else copy it)
	// GPU encodes VideoH264 with NVENC (and decodes with CUDA when it can); nil: the CPU.
	GPU *GPU
	// MaxWidth shrinks wider VideoH264 output to this width (0: DefaultMaxWidth).
	MaxWidth int
	// KeepTime keeps timestamps where they are in the file (Start included)
	// instead of starting at 0, so HLS segments land on the playlist's timeline.
	KeepTime bool
}

// RemuxArgs builds the ffmpeg arguments for a fragmented MP4 on stdout that a
// <video> element can play while it is still being written.
func RemuxArgs(o RemuxOptions) []string {
	a := []string{"-hide_banner", "-loglevel", "error"}
	if o.Start > 0 {
		a = append(a, "-ss", strconv.FormatFloat(o.Start, 'f', 3, 64))
	}
	if o.Input == "" {
		o.Input = "pipe:0"
	}
	gpu := o.GPU
	if o.Video != VideoH264 {
		gpu = nil
	}
	switch {
	case gpu != nil && gpu.Scale:
		a = append(a, "-hwaccel", "cuda", "-hwaccel_output_format", "cuda")
	case gpu != nil && gpu.Decode:
		// Frames come back to system memory for the CPU scale filter, and anything
		// NVDEC can't decode (AV1 on older cards, say) decodes on the CPU instead.
		a = append(a, "-hwaccel", "cuda")
	}
	a = append(a, "-i", o.Input, "-map", "0:v:0", "-map", "0:a:0?")
	width := o.MaxWidth
	if width <= 0 {
		width = DefaultMaxWidth
	}
	switch o.Video {
	case VideoH264:
		if gpu != nil {
			a = append(a, nvencArgs(gpu.Preset, width)...)
			if gpu.Scale {
				a = append(a, "-vf", scaleCUDA(width))
			} else {
				a = append(a, "-pix_fmt", "yuv420p", "-vf", scaleCPU(width))
			}
			// Forced keyframes must be IDR frames to start an HLS segment.
			a = append(a, "-force_key_frames", "expr:gte(t,n_forced*2)", "-forced-idr", "1")
			break
		}
		// Fast enough to stay ahead of 1080p playback on most CPUs, and a keyframe
		// (so a new fragment) every 2 seconds for a quick start.
		a = append(a, "-c:v", "libx264", "-preset", "veryfast", "-crf", "21", "-profile:v", "high",
			"-pix_fmt", "yuv420p", "-vf", scaleCPU(width),
			"-force_key_frames", "expr:gte(t,n_forced*2)")
	case VideoHVC1:
		a = append(a, "-c:v", "copy", "-tag:v", "hvc1")
	default:
		a = append(a, "-c:v", "copy")
	}
	if o.AudioAAC {
		a = append(a, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	} else {
		a = append(a, "-c:a", "copy")
	}
	a = append(a, "-sn", "-dn")
	if o.KeepTime {
		// -ss shifts the output to start at 0; shift it back. make_zero would undo that.
		a = append(a, "-output_ts_offset", strconv.FormatFloat(o.Start, 'f', 3, 64), "-avoid_negative_ts", "make_non_negative")
	} else {
		a = append(a, "-avoid_negative_ts", "make_zero")
	}
	flags := "frag_keyframe+empty_moov+default_base_moof"
	if o.KeepTime {
		// Without frag_discont the muxer restarts fragment decode times at 0.
		flags += "+frag_discont"
	}
	return append(a, "-movflags", flags, "-f", "mp4", "pipe:1")
}
