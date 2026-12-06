package release

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want Info
	}{
		{"Dune.Part.Two.2024.2160p.UHD.BluRay.REMUX.HDR10+.HEVC.TrueHD.7.1.Atmos-FraMeSToR",
			Info{Title: "Dune Part Two", Year: 2024, Resolution: "2160p", Source: "REMUX", Codec: "HEVC", HDR: "HDR10+", Audio: "Atmos", Group: "FraMeSToR"}},
		{"The.Boys.S04E03.1080p.WEB-DL.DDP5.1.H.264-NTb",
			Info{Title: "The Boys", Season: 4, Episode: 3, Resolution: "1080p", Source: "WEB-DL", Codec: "H.264", Audio: "DD+ 5.1", Group: "NTb"}},
		{"Breaking Bad Season 2 Complete 720p BluRay x264",
			Info{Title: "Breaking Bad", Season: 2, IsPack: true, Resolution: "720p", Source: "BluRay", Codec: "H.264"}},
		{"Some Movie (2019) 1080p HDCAM x264",
			Info{Title: "Some Movie", Year: 2019, Resolution: "1080p", Codec: "H.264", LowQuality: true}},
		{"Show.Name.1x07.HDTV.XviD-LOL", Info{Title: "Show Name", Season: 1, Episode: 7, Source: "HDTV", Codec: "XVID", Group: "LOL"}},
		{"Big Buck Bunny", Info{Title: "Big Buck Bunny"}},
	}
	for _, c := range cases {
		got := Parse(c.in)
		w := c.want
		if got.Title != w.Title || got.Year != w.Year || got.Season != w.Season || got.Episode != w.Episode ||
			got.IsPack != w.IsPack || got.Resolution != w.Resolution || got.Source != w.Source ||
			got.Codec != w.Codec || got.HDR != w.HDR || got.Audio != w.Audio || got.LowQuality != w.LowQuality || got.Group != w.Group {
			t.Errorf("%q\n got  %+v\n want %+v", c.in, got, w)
		}
	}
}

func TestNormalizeTitle(t *testing.T) {
	if NormalizeTitle("The Lord of the Rings: The Fellowship") != "lord of the rings the fellowship" {
		t.Fatal(NormalizeTitle("The Lord of the Rings: The Fellowship"))
	}
}
