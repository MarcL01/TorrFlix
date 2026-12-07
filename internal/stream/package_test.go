package stream

import (
	"strings"
	"testing"
)

const testMaster = `#EXTM3U
#EXT-X-VERSION:7
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="Surround 5.1",AUTOSELECT=YES,LANGUAGE="en-US",CHANNELS="6",DEFAULT=YES,URI="audio1.m3u8"
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="en-US",AUTOSELECT=YES,LANGUAGE="en-US",URI="sub1.m3u8"
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="SDH",AUTOSELECT=YES,LANGUAGE="en-US",URI="sub2.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=13805724,RESOLUTION=1920x804,CODECS="hvc1.2.4.L120.90,ec-3",AUDIO="aud",SUBTITLES="subs"
playlist.m3u8
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=13805724,RESOLUTION=1920x804,CODECS="hvc1.2.4.L120.90",URI="iframe.m3u8"
`

func TestPkgMasterDropsIFramesKeepsSubs(t *testing.T) {
	got := string(pkgMaster([]byte(testMaster), true))
	if strings.Contains(got, "I-FRAME") {
		t.Fatalf("I-frame playlist kept:\n%s", got)
	}
	if strings.Count(got, "TYPE=SUBTITLES") != 2 || !strings.Contains(got, `SUBTITLES="subs"`) {
		t.Fatalf("subtitles lost:\n%s", got)
	}
	if !strings.HasSuffix(got, "playlist.m3u8\n") {
		t.Fatalf("variant lost:\n%s", got)
	}
}

func TestPkgMasterDropsUnindexedSubs(t *testing.T) {
	got := string(pkgMaster([]byte(testMaster), false))
	if strings.Contains(got, "SUBTITLES") || strings.Contains(got, "I-FRAME") {
		t.Fatalf("subtitles or I-frames kept:\n%s", got)
	}
	want := `#EXT-X-STREAM-INF:BANDWIDTH=13805724,RESOLUTION=1920x804,CODECS="hvc1.2.4.L120.90,ec-3",AUDIO="aud"` + "\nplaylist.m3u8\n"
	if !strings.Contains(got, want) || !strings.Contains(got, "TYPE=AUDIO") {
		t.Fatalf("variant or audio damaged:\n%s", got)
	}
}

func TestPkgFileInfoIsStable(t *testing.T) {
	a, b := fileInfo{name: "x.mkv", size: 42}, fileInfo{name: "x.mkv", size: 42}
	if !a.ModTime().Equal(b.ModTime()) || a.Size() != 42 || a.IsDir() {
		t.Fatal("a torrent file must look the same every time it is stat'ed")
	}
}
