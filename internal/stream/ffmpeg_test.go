package stream

import (
	"slices"
	"strings"
	"testing"
)

func TestParseProbe(t *testing.T) {
	out := []byte(`{"streams":[
		{"codec_type":"video","codec_name":"hevc","pix_fmt":"yuv420p10le"},
		{"codec_type":"audio","codec_name":"eac3"},
		{"codec_type":"subtitle","codec_name":"subrip"},
		{"codec_type":"audio","codec_name":"aac"}],
		"format":{"duration":"3412.480000"}}`)
	pi, err := parseProbe(out)
	if err != nil {
		t.Fatal(err)
	}
	if pi.Video != "hevc" || pi.Audio != "eac3" || pi.Duration != 3412.48 || pi.BitDepth() != 10 {
		t.Fatalf("got %+v (depth %d)", pi, pi.BitDepth())
	}
	// Cover art shows up as an mjpeg "video" stream; it must not hide the real one.
	pi, _ = parseProbe([]byte(`{"streams":[{"codec_type":"video","codec_name":"mjpeg","pix_fmt":"yuvj420p"},
		{"codec_type":"video","codec_name":"h264","pix_fmt":"yuv420p"}],"format":{"duration":"N/A"}}`))
	if pi.Video != "h264" || pi.BitDepth() != 8 || pi.Duration != 0 {
		t.Fatalf("cover art: %+v", pi)
	}
}

func TestRemuxArgs(t *testing.T) {
	has := func(a []string, seq ...string) bool {
		for i := range a {
			if i+len(seq) <= len(a) && slices.Equal(a[i:i+len(seq)], seq) {
				return true
			}
		}
		return false
	}

	a := RemuxArgs(RemuxOptions{Input: "http://127.0.0.1:8080/s/tok/f.mkv", Start: 754.25, Video: VideoH264, AudioAAC: true})
	// -ss must come before -i so ffmpeg seeks the input instead of decoding up to it.
	ss, in := slices.Index(a, "-ss"), slices.Index(a, "-i")
	if ss < 0 || in < ss || a[ss+1] != "754.250" || a[in+1] != "http://127.0.0.1:8080/s/tok/f.mkv" {
		t.Fatalf("seek/input: %q", a)
	}
	for _, seq := range [][]string{{"-c:v", "libx264"}, {"-pix_fmt", "yuv420p"}, {"-c:a", "aac"}, {"-f", "mp4", "pipe:1"}} {
		if !has(a, seq...) {
			t.Errorf("h264: missing %q in %q", seq, a)
		}
	}

	a = RemuxArgs(RemuxOptions{Video: VideoHVC1})
	if !has(a, "-c:v", "copy", "-tag:v", "hvc1") || !has(a, "-c:a", "copy") || !has(a, "-i", "pipe:0") || slices.Contains(a, "-ss") {
		t.Errorf("hvc1: %q", a)
	}
	a = RemuxArgs(RemuxOptions{Video: VideoCopy})
	if !has(a, "-c:v", "copy") || slices.Contains(a, "-tag:v") || slices.Contains(a, "libx264") {
		t.Errorf("copy: %q", a)
	}
	if mf := a[slices.Index(a, "-movflags")+1]; !strings.Contains(mf, "empty_moov") || !strings.Contains(mf, "frag_keyframe") {
		t.Errorf("movflags: %q", mf)
	}
}

func TestBrowserPlayable(t *testing.T) {
	cases := []struct {
		name string
		pi   ProbeInfo
		want bool
	}{
		{"a.mp4", ProbeInfo{Video: "h264", Audio: "aac", PixFmt: "yuv420p"}, true},
		{"a.mp4", ProbeInfo{Video: "h264", Audio: "aac", PixFmt: "yuv420p10le"}, false}, // Hi10P: no browser decodes it
		{"a.mp4", ProbeInfo{Video: "hevc", Audio: "aac"}, false},
		{"a.mp4", ProbeInfo{Video: "h264", Audio: "eac3"}, false},
		{"a.webm", ProbeInfo{Video: "vp9", Audio: "opus"}, true},
		{"a.mkv", ProbeInfo{Video: "h264", Audio: "aac"}, false}, // container: remux
		{"Show.S01E01.1080p.x265.mp4", ProbeInfo{}, false},       // no probe: name hints
		{"Show.S01E01.1080p.x264.mp4", ProbeInfo{}, true},
	}
	for _, c := range cases {
		if got := browserPlayable(c.name, c.pi); got != c.want {
			t.Errorf("browserPlayable(%s, %+v) = %v; want %v", c.name, c.pi, got, c.want)
		}
	}
}
