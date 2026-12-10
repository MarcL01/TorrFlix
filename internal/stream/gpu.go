package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GPU is a working NVIDIA video encoder found by DetectFFmpeg: video converted
// to H.264 is encoded with h264_nvenc instead of libx264 on the CPU.
type GPU struct {
	Name   string // e.g. "NVIDIA GeForce GTX 1060 6GB" ("" when nvidia-smi isn't installed)
	Preset string // the h264_nvenc -preset this ffmpeg accepts ("p4", or "fast" on old builds)
	// Decode: -hwaccel cuda works too, so the GPU also decodes the source where it
	// can (codecs it can't decode fall back to the CPU inside ffmpeg).
	Decode bool
	// Scale: frames can stay on the GPU from decoder to encoder, resized and
	// converted to 8-bit by scale_cuda. The CPU hardly works at all then; without
	// it every decoded frame (24 MB at 4K 10-bit) comes back for the CPU to scale.
	Scale bool
}

// fallback is the next thing to try when a conversion with g won't start: frames
// through system memory, then decoding on the CPU too, then no GPU at all (nil).
// A source NVDEC can't decode, or every NVENC session in use, ends up there.
func (g *GPU) fallback() *GPU {
	if g == nil || !g.Scale && !g.Decode {
		return nil
	}
	c := *g
	if c.Scale {
		c.Scale = false
	} else {
		c.Decode = false
	}
	return &c
}

// gpuMode describes how a conversion with g runs, for logs.
func gpuMode(g *GPU) string {
	switch {
	case g == nil:
		return "the CPU"
	case g.Scale:
		return "the GPU"
	case g.Decode:
		return "the GPU, scaling on the CPU"
	}
	return "the GPU, decoding and scaling on the CPU"
}

// Encoder names, as shown in the system info.
const (
	EncoderCPU   = "libx264"
	EncoderNVENC = "h264_nvenc"
)

// nvencArgs are the h264_nvenc settings for video up to width pixels wide:
// constant quality, as on the CPU, capped so a busy scene can't flood a slow
// uplink, with B-frames and lookahead (which every NVENC generation since
// Pascal has) to spend the bits well.
func nvencArgs(preset string, width int) []string {
	maxrate := 12
	switch {
	case width <= 1280:
		maxrate = 6
	case width > 2560:
		maxrate = 35
	case width > 1920:
		maxrate = 20
	}
	a := []string{"-c:v", EncoderNVENC, "-preset", preset}
	if strings.HasPrefix(preset, "p") {
		a = append(a, "-tune", "hq") // arrived with the p1-p7 presets
	}
	return append(a, "-rc", "vbr", "-cq", "24", "-b:v", "0",
		"-maxrate", strconv.Itoa(maxrate)+"M", "-bufsize", strconv.Itoa(2*maxrate)+"M",
		"-bf", "3", "-rc-lookahead", "20", "-profile:v", "high")
}

// scaleCUDA is the GPU version of scaleCPU, ending in 8-bit 4:2:0.
func scaleCUDA(width int) string {
	return fmt.Sprintf("scale_cuda=w='trunc(min(%d,iw)/2)*2':h=-2:format=yuv420p", width)
}

// scaleCPU shrinks video wider than width, keeping its shape (and even dimensions).
func scaleCPU(width int) string {
	return fmt.Sprintf("scale=w='trunc(min(%d,iw)/2)*2':h=-2", width)
}

// gpuProbeTimeout bounds each test run: a wedged driver mustn't hold up startup.
const gpuProbeTimeout = 15 * time.Second

// detectNVENC checks that ffmpeg has h264_nvenc and that it really encodes (the
// encoder is compiled into most builds, GPU or not), then how much more of the
// conversion the GPU can take. The error says why the GPU can't be used.
func detectNVENC(ffmpeg string) (*GPU, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gpuProbeTimeout)
	defer cancel()
	encoders, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-encoders").Output()
	if err != nil {
		return nil, fmt.Errorf("list encoders: %w", err)
	}
	if !hasEncoder(string(encoders), EncoderNVENC) {
		return nil, errors.New("this ffmpeg build has no h264_nvenc encoder")
	}
	dir, err := os.MkdirTemp("", "torrflix-nvenc-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	src := []string{"-f", "lavfi", "-i", "testsrc2=s=320x240:r=24:d=1"}
	clip := filepath.Join(dir, "probe.mp4")
	g := &GPU{}
	var last error
	// p1-p7 arrived with ffmpeg 4.3 / NVENC SDK 10; older builds only know the named presets.
	for _, preset := range []string{"p4", "fast"} {
		args := append(slices.Clone(src), nvencArgs(preset, DefaultMaxWidth)...)
		if last = runProbe(ffmpeg, append(args, "-pix_fmt", "yuv420p", "-y", clip)...); last == nil {
			g.Preset = preset
			break
		}
	}
	if g.Preset == "" {
		return nil, fmt.Errorf("h264_nvenc test encode failed: %w", last)
	}
	g.Name = gpuName()
	if g.Decode = runProbe(ffmpeg, "-hwaccel", "cuda", "-i", clip, "-f", "null", "-") == nil; !g.Decode {
		return g, nil
	}
	// The whole trip on the GPU, from 10-bit HEVC like a 4K release when this card
	// can make some (an old ffmpeg's scale_cuda can't convert that to 8-bit).
	if hasEncoder(string(encoders), "hevc_nvenc") {
		hevc := filepath.Join(dir, "probe10.mp4")
		if runProbe(ffmpeg, append(slices.Clone(src), "-c:v", "hevc_nvenc", "-profile:v", "main10", "-pix_fmt", "p010le", "-y", hevc)...) == nil {
			clip = hevc
		}
	}
	args := append([]string{"-hwaccel", "cuda", "-hwaccel_output_format", "cuda", "-i", clip, "-vf", scaleCUDA(DefaultMaxWidth)},
		nvencArgs(g.Preset, DefaultMaxWidth)...)
	g.Scale = runProbe(ffmpeg, append(args, "-f", "null", "-")...) == nil
	return g, nil
}

// hasEncoder reports whether `ffmpeg -encoders` output lists name.
func hasEncoder(list, name string) bool {
	for line := range strings.Lines(list) {
		if f := strings.Fields(line); len(f) >= 2 && f[1] == name {
			return true
		}
	}
	return false
}

// runProbe runs one short ffmpeg test, returning its last error line on failure.
func runProbe(ffmpeg string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), gpuProbeTimeout)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpeg, append([]string{"-hide_banner", "-loglevel", "error", "-nostdin"}, args...)...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := lastLine(stderr.String()); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

// gpuName asks nvidia-smi for the first GPU's name ("" if it can't).
func gpuName() string {
	p, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, p, "--query-gpu=name", "--format=csv,noheader").Output()
	if err != nil {
		return ""
	}
	name, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(name)
}

// lastLine is the last non-empty line of s, which is where ffmpeg puts the reason it failed.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
