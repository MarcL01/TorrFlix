package stream

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHasEncoder(t *testing.T) {
	list := "Encoders:\n V..... = Video\n ------\n V....D libx264              libx264 H.264\n V....D h264_nvenc           NVIDIA NVENC H.264 encoder (codec h264)\n"
	if !hasEncoder(list, EncoderNVENC) || !hasEncoder(list, EncoderCPU) || hasEncoder(list, "hevc_nvenc") || hasEncoder(list, "NVIDIA") {
		t.Fatal("hasEncoder")
	}
}

func TestRemuxArgsNVENC(t *testing.T) {
	g := &GPU{Preset: "p4", Decode: true}
	a := RemuxArgs(RemuxOptions{Input: "in", Start: 30, Video: VideoH264, GPU: g})
	hw, in := slices.Index(a, "-hwaccel"), slices.Index(a, "-i")
	if hw < 0 || a[hw+1] != "cuda" || hw > in {
		t.Fatalf("-hwaccel cuda must come before -i: %q", a)
	}
	for _, seq := range [][]string{{"-c:v", EncoderNVENC, "-preset", "p4"}, {"-pix_fmt", "yuv420p"}, {"-forced-idr", "1"}} {
		if !hasSeq(a, seq...) {
			t.Errorf("missing %q in %q", seq, a)
		}
	}
	if slices.Contains(a, EncoderCPU) {
		t.Errorf("libx264 with a GPU: %q", a)
	}
	// The whole conversion on the GPU: no -pix_fmt (the frames live on the GPU), scale_cuda instead.
	a = RemuxArgs(RemuxOptions{Input: "in", Video: VideoH264, GPU: &GPU{Preset: "p4", Decode: true, Scale: true}})
	if !hasSeq(a, "-hwaccel", "cuda", "-hwaccel_output_format", "cuda", "-i") || !hasSeq(a, "-vf", scaleCUDA(DefaultMaxWidth)) || slices.Contains(a, "-pix_fmt") {
		t.Errorf("all on the GPU: %q", a)
	}
	// No CUDA decoding: NVENC only.
	if a := RemuxArgs(RemuxOptions{Input: "in", Video: VideoH264, GPU: &GPU{Preset: "fast"}}); slices.Contains(a, "-hwaccel") || !hasSeq(a, "-preset", "fast") {
		t.Errorf("encode only: %q", a)
	}
	// Copying never touches the GPU.
	if a := RemuxArgs(RemuxOptions{Input: "in", Video: VideoHVC1, GPU: g}); slices.Contains(a, "-hwaccel") || slices.Contains(a, EncoderNVENC) {
		t.Errorf("hvc1: %q", a)
	}
	var f *FFmpeg
	if f.gpuFor(VideoH264) != nil || f.Encoder() != EncoderCPU {
		t.Error("nil FFmpeg")
	}
	f = &FFmpeg{GPU: g}
	if f.gpuFor(VideoH264) != g || f.gpuFor(VideoCopy) != nil || f.Encoder() != EncoderNVENC {
		t.Error("gpuFor/Encoder")
	}
}

func TestRemuxArgsMaxWidth(t *testing.T) {
	// Default: the 1080p cap, on the CPU and the GPU.
	if a := RemuxArgs(RemuxOptions{Input: "in", Video: VideoH264}); !hasSeq(a, "-vf", "scale=w='trunc(min(1920,iw)/2)*2':h=-2") {
		t.Errorf("default: %q", a)
	}
	a := RemuxArgs(RemuxOptions{Input: "in", Video: VideoH264, MaxWidth: 1280})
	if !hasSeq(a, "-vf", "scale=w='trunc(min(1280,iw)/2)*2':h=-2") || !hasSeq(a, "-c:v", EncoderCPU) {
		t.Errorf("720p on the CPU: %q", a)
	}
	a = RemuxArgs(RemuxOptions{Input: "in", Video: VideoH264, MaxWidth: 2560, GPU: &GPU{Preset: "p4", Decode: true, Scale: true}})
	if !hasSeq(a, "-vf", "scale_cuda=w='trunc(min(2560,iw)/2)*2':h=-2:format=yuv420p") || !hasSeq(a, "-maxrate", "20M", "-bufsize", "40M") {
		t.Errorf("1440p on the GPU: %q", a)
	}
	if a := RemuxArgs(RemuxOptions{Input: "in", Video: VideoH264, MaxWidth: 1280, GPU: &GPU{Preset: "p4"}}); !hasSeq(a, "-maxrate", "6M") {
		t.Errorf("720p NVENC rate cap: %q", a)
	}
}

func TestGPUFallback(t *testing.T) {
	g := &GPU{Name: "x", Preset: "p4", Decode: true, Scale: true}
	var steps []string
	for ; g != nil; g = g.fallback() {
		steps = append(steps, gpuMode(g))
	}
	want := []string{"the GPU", "the GPU, scaling on the CPU", "the GPU, decoding and scaling on the CPU"}
	if !slices.Equal(steps, want) {
		t.Fatalf("got %q", steps)
	}
	if gpuMode(nil) != "the CPU" {
		t.Fatal("nil")
	}
}

func hasSeq(a []string, seq ...string) bool {
	for i := range a {
		if i+len(seq) <= len(a) && slices.Equal(a[i:i+len(seq)], seq) {
			return true
		}
	}
	return false
}

// TORRFLIX_TEST_FFMPEG=/path/to/ffmpeg converts a generated clip to HLS on the
// GPU when it has one (TORRFLIX_TEST_NVENC=1 insists), and checks that a GPU
// encode that fails to start is redone on the CPU.
func TestNVENCWithRealFFmpeg(t *testing.T) {
	ff := os.Getenv("TORRFLIX_TEST_FFMPEG")
	if ff == "" {
		t.Skip("set TORRFLIX_TEST_FFMPEG")
	}
	clip := filepath.Join(t.TempDir(), "clip.mkv")
	if out, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=1280x720:r=24:d=8",
		"-f", "lavfi", "-i", "sine=d=8", "-c:v", "mpeg4", "-q:v", "5", "-g", "48", "-c:a", "aac", "-y", clip).CombinedOutput(); err != nil {
		t.Fatalf("make clip: %v\n%s", err, out)
	}
	t0 := time.Now()
	g, err := detectNVENC(ff)
	t.Logf("detectNVENC: %+v, %v (%v)", g, err, time.Since(t0).Round(time.Millisecond))
	if err != nil && os.Getenv("TORRFLIX_TEST_NVENC") != "" {
		t.Fatal(err)
	}

	convert := func(clip string, gpu *GPU) (failures []string) {
		s := newHLSSession(hlsKey{1, 0, VideoH264}, ProbeInfo{Video: "mpeg4", Audio: "aac", Duration: 8})
		s.input, s.ffmpeg, s.gpu = clip, ff, gpu
		s.onFailed = func(err error, stderr string) { failures = append(failures, err.Error()+": "+lastLine(stderr)) }
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		defer s.stop()
		init, err := s.initSegment(ctx)
		if err != nil {
			t.Fatalf("init: %v (%q)", err, failures)
		}
		if !strings.Contains(string(init), "avc1") {
			t.Errorf("init segment is not H.264")
		}
		for n := range len(s.bounds) {
			if seg, err := s.segment(ctx, n); err != nil || len(seg) == 0 {
				t.Fatalf("segment %d: %v (%q)", n, err, failures)
			}
		}
		return failures
	}
	if g != nil {
		if f := convert(clip, g); len(f) > 0 {
			t.Errorf("GPU conversion failed: %q", f)
		}
		if g.Scale {
			// NVDEC can't decode FFV1: frames come back through system memory instead.
			ffv1 := filepath.Join(t.TempDir(), "ffv1.mkv")
			if out, err := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=640x360:r=24:d=8",
				"-c:v", "ffv1", "-y", ffv1).CombinedOutput(); err != nil {
				t.Fatalf("make ffv1 clip: %v\n%s", err, out)
			}
			f := convert(ffv1, g)
			t.Logf("ffv1: %q", f)
			if len(f) != 1 || !strings.Contains(f[0], "retrying on the GPU, scaling on the CPU") {
				t.Errorf("ffv1 fallback: %q", f)
			}
		}
	}
	// A preset NVENC rejects stands in for a GPU that can't take another encode:
	// every GPU step fails, and the CPU converts it.
	bad := &GPU{Preset: "no-such-preset", Decode: true, Scale: true}
	f := convert(clip, bad)
	if len(f) != 3 || !strings.Contains(f[2], "retrying on the CPU") {
		t.Errorf("fallback: %q", f)
	}
}
