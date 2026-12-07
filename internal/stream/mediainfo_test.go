package stream

import (
	"context"
	"os"
	"testing"

	"github.com/gravity-zero/mkvgo/matroska"
)

// TORRFLIX_TEST_MKV=/path/to/file.mkv checks the header reader on a real file.
func TestMatroskaInfoFromARealFile(t *testing.T) {
	path := os.Getenv("TORRFLIX_TEST_MKV")
	if path == "" {
		t.Skip("set TORRFLIX_TEST_MKV to an .mkv file")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := matroska.ReadMeta(context.Background(), f, path, matroska.WithKeyframeIndex())
	if err != nil {
		t.Fatal(err)
	}
	pi := fromContainer(c)
	t.Logf("video %s %d-bit, audio %s, %.1f s, %d keyframes", pi.Video, pi.BitDepth(), pi.Audio, pi.Duration, len(pi.Keyframes))
	if pi.Video == "" || pi.Duration <= 0 || len(pi.Keyframes) < 2 || pi.Keyframes[0] != 0 {
		t.Fatalf("incomplete: %+v", pi)
	}
	plan := hlsPlan(pi.Duration, pi.Keyframes, true)
	longest := 0.0
	for i := range plan {
		end := pi.Duration
		if i+1 < len(plan) {
			end = plan[i+1]
		}
		longest = max(longest, end-plan[i])
	}
	t.Logf("HLS copy plan: %d segments, longest %.1f s", len(plan), longest)
}
