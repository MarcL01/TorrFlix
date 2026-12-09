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
		{"Show.Name.S01E02.1080p.WEB-DL.DDP5.1.H.264-GRP",
			Info{Title: "Show Name", Season: 1, Episode: 2, Resolution: "1080p", Source: "WEB-DL", Codec: "H.264", Audio: "DD+ 5.1", Group: "GRP"}},
		{"Movie.2019.2160p.UHD.BluRay.x265.10bit.HDR.DTS-HD.MA.7.1-GRP",
			Info{Title: "Movie", Year: 2019, Resolution: "2160p", Source: "BluRay", Codec: "HEVC", HDR: "HDR", Audio: "DTS-HD", Group: "GRP"}},
		{"Movie.2020.1080p.WEB-DL.DD+5.1.H.264-GRP",
			Info{Title: "Movie", Year: 2020, Resolution: "1080p", Source: "WEB-DL", Codec: "H.264", Audio: "DD+ 5.1", Group: "GRP"}},

		// Titles that are, or hold, a year.
		{"1917.2019.1080p.BluRay.x264-GRP", Info{Title: "1917", Year: 2019, Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"2012.2009.1080p.BluRay.x264-GRP", Info{Title: "2012", Year: 2009, Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"Blade.Runner.2049.2017.1080p.BluRay.x264-GRP",
			Info{Title: "Blade Runner 2049", Year: 2017, Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"Blade.Runner.2049.1080p.BluRay.x264-GRP",
			Info{Title: "Blade Runner 2049", Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"1917.1080p.BluRay.x264-GRP", Info{Title: "1917", Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"2001.A.Space.Odyssey.1968.1080p.BluRay.x264-GRP",
			Info{Title: "2001 A Space Odyssey", Year: 1968, Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"Doctor.Who.2005.S01E01.720p.WEB.h264-GRP",
			Info{Title: "Doctor Who", Year: 2005, Season: 1, Episode: 1, Resolution: "720p", Source: "WEB", Codec: "H.264", Group: "GRP"}},
		{"1923.S01E01.1080p.WEB.h264-GRP", Info{Title: "1923", Season: 1, Episode: 1, Resolution: "1080p", Source: "WEB", Codec: "H.264", Group: "GRP"}},

		// Packs.
		{"Show.Name.S01-S03.1080p.BluRay.x264-GRP",
			Info{Title: "Show Name", Season: 1, SeasonEnd: 3, IsPack: true, Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"Show.Name.S01-03.1080p.BluRay.x264-GRP",
			Info{Title: "Show Name", Season: 1, SeasonEnd: 3, IsPack: true, Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"Show Name S01 - S03 Complete 1080p", Info{Title: "Show Name", Season: 1, SeasonEnd: 3, IsPack: true, Resolution: "1080p"}},
		{"Show.Name.Season.1-3.1080p.WEB-DL", Info{Title: "Show Name", Season: 1, SeasonEnd: 3, IsPack: true, Resolution: "1080p", Source: "WEB-DL"}},
		{"Show Name Seasons 1 to 3 720p", Info{Title: "Show Name", Season: 1, SeasonEnd: 3, IsPack: true, Resolution: "720p"}},
		{"Show S2 - 03 [1080p]", Info{Title: "Show", Season: 2, IsPack: true, Resolution: "1080p"}},
		{"Show.Name.Complete.Series.1080p.BluRay.x264-GRP",
			Info{Title: "Show Name", IsPack: true, Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"Show.Name.The.Complete.Collection.720p", Info{Title: "Show Name", IsPack: true, Resolution: "720p"}},
		{"Friends.1994.Complete.Series.1080p.BluRay.x264-GRP",
			Info{Title: "Friends", Year: 1994, IsPack: true, Resolution: "1080p", Source: "BluRay", Codec: "H.264", Group: "GRP"}},
		{"A.Complete.Unknown.2024.1080p.WEB-DL.H.264-GRP",
			Info{Title: "A Complete Unknown", Year: 2024, Resolution: "1080p", Source: "WEB-DL", Codec: "H.264", Group: "GRP"}},

		// Episodes.
		{"Show.Name.1x05.720p.HDTV.x264-GRP", Info{Title: "Show Name", Season: 1, Episode: 5, Resolution: "720p", Source: "HDTV", Codec: "H.264", Group: "GRP"}},
		{"Show.Name.S01E01E02.1080p.WEB.h264-GRP",
			Info{Title: "Show Name", Season: 1, Episode: 1, EpisodeEnd: 2, Resolution: "1080p", Source: "WEB", Codec: "H.264", Group: "GRP"}},
		{"Show.Name.S01E01-E02.1080p.WEB.h264-GRP",
			Info{Title: "Show Name", Season: 1, Episode: 1, EpisodeEnd: 2, Resolution: "1080p", Source: "WEB", Codec: "H.264", Group: "GRP"}},
		{"Show.Name.S01E05-720p.WEB.h264-GRP",
			Info{Title: "Show Name", Season: 1, Episode: 5, Resolution: "720p", Source: "WEB", Codec: "H.264", Group: "GRP"}},

		// Low quality only past the title, and not beside a real source.
		{"Cam.2018.1080p.NF.WEB.h264-GRP", Info{Title: "Cam", Year: 2018, Resolution: "1080p", Source: "WEB", Codec: "H.264", Group: "GRP"}},
		{"Cam.2018.1080p.WEB-DL.H.264-GRP", Info{Title: "Cam", Year: 2018, Resolution: "1080p", Source: "WEB-DL", Codec: "H.264", Group: "GRP"}},
		{"New.Movie.2025.HDTS.x264-GRP", Info{Title: "New Movie", Year: 2025, Codec: "H.264", Group: "GRP", LowQuality: true}},
	}
	for _, c := range cases {
		if got := Parse(c.in); got != c.want {
			t.Errorf("%q\n got  %+v\n want %+v", c.in, got, c.want)
		}
	}
}

func TestCovers(t *testing.T) {
	cases := []struct {
		name            string
		season, episode int
		want            bool
	}{
		{"Show.S02E05.1080p", 2, 5, true},
		{"Show.S02E05.1080p", 2, 6, false},
		{"Show.S02E05.1080p", 2, 0, true},
		{"Show.S02E05.1080p", 1, 0, false},
		{"Show.S02E05E06.1080p", 2, 6, true},
		{"Show.S02E05E06.1080p", 2, 7, false},
		{"Show.S02.1080p", 2, 5, true},
		{"Show.S02.1080p", 2, 0, true},
		{"Show.S02.1080p", 3, 1, false},
		{"Show.S01-S03.1080p", 2, 0, true},
		{"Show.S01-S03.1080p", 3, 4, true},
		{"Show.S01-S03.1080p", 4, 1, false},
		{"Show.Complete.Series.1080p", 5, 0, true},
		{"Show.Complete.Series.1080p", 5, 2, true},
		{"Show.2019.1080p", 1, 0, false},
		{"Show.2019.1080p", 0, 0, true},
	}
	for _, c := range cases {
		if got := Parse(c.name).Covers(c.season, c.episode); got != c.want {
			t.Errorf("%q covers S%dE%d = %v, want %v", c.name, c.season, c.episode, got, c.want)
		}
	}
}

func TestSameTitle(t *testing.T) {
	cases := []struct {
		parsed, name string
		want         bool
	}{
		{"The Office US", "The Office", true},
		{"The Office UK", "The Office", true},
		{"The Office", "The Office", true},
		{"Shameless US", "Shameless (US)", true},
		{"The Office US", "The Office (UK)", false},
		{"The Office", "The Office (US)", false},
		{"Office Space", "The Office", false},
		{"1917 2019", "1917", false},
	}
	for _, c := range cases {
		if got := SameTitle(c.parsed, c.name); got != c.want {
			t.Errorf("SameTitle(%q, %q) = %v, want %v", c.parsed, c.name, got, c.want)
		}
	}
}

func TestNormalizeTitle(t *testing.T) {
	if NormalizeTitle("The Lord of the Rings: The Fellowship") != "lord of the rings the fellowship" {
		t.Fatal(NormalizeTitle("The Lord of the Rings: The Fellowship"))
	}
}
