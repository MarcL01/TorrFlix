// Package release parses torrent release names ("Movie.2021.1080p.BluRay.x264-GRP").
package release

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Info is the structured result of parsing a release title.
type Info struct {
	Title      string // cleaned title portion before year / season / quality tags
	Year       int
	Season     int  // 0 if none
	SeasonEnd  int  // last season of a multi-season pack ("S01-S03": 3); 0 if one season
	Episode    int  // 0 if none
	EpisodeEnd int  // last episode of a multi-episode release ("S01E01E02": 2); 0 if one episode
	IsPack     bool // a season pack, a multi-season pack, or (Season 0) a complete series
	Resolution string
	Source     string
	Codec      string
	HDR        string
	Audio      string
	Group      string
	LowQuality bool
}

var (
	reYear   = regexp.MustCompile(`\b((?:19|20)[0-9]{2})\b`)
	reSxxExx = regexp.MustCompile(`(?i)\bS(\d{1,2})[ ._-]?E(\d{1,3})(?:(?:[ -]?E|-)(\d{1,3}))*\b`)
	reNxNN   = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{2,3})\b`)
	// reSeasons is a multi-season pack: "S01-S03", "S01-03", "S01 - S03",
	// "Season 1-3", "Seasons 1 to 3". A spaced dash needs the second S, so
	// anime-style "Show S2 - 03" (season 2 episode 3) is not read as a range.
	reSeasons  = regexp.MustCompile(`(?i)\b(?:S(\d{1,2})-S?(\d{1,2})|S(\d{1,2}) ?- ?S(\d{1,2})|Seasons? ?(\d{1,2}) ?(?:-|to|&) ?(?:Seasons? ?)?(\d{1,2}))\b`)
	reSeason   = regexp.MustCompile(`(?i)\b(?:S(\d{1,2})|Season[ ._-]?(\d{1,2}))\b`)
	reComplete = regexp.MustCompile(`(?i)\b(?:the )?(complete|collection|integrale|full[ -]?series)\b`)
	// reCompleteSeries always means every season of a show, even beside a year
	// ("Friends.1994.Complete.Series"); a bare "Complete" beside a year does
	// not ("A.Complete.Unknown.2024").
	reCompleteSeries = regexp.MustCompile(`(?i)\b(?:the )?(?:complete (?:series|collection|box ?set)|full[ -]?series|integrale)\b`)
	reRes            = regexp.MustCompile(`(?i)\b(2160p|4k|uhd|1080[pi]|720p|576p|480p|360p)\b`)
	reCodec          = regexp.MustCompile(`(?i)\b(x[ .]?265|h[ .]?265|hevc|x[ .]?264|h[ .]?264|avc|av1|xvid|divx|vp9)\b`)
	reHDR            = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(hdr10\+|hdr10plus|hdr10|hdr|dolby[ ._-]?vision|dovi|dv)(?:[^a-z0-9]|$)`)
	reAudio          = regexp.MustCompile(`(?i)\b(atmos|truehd|dts[ ._-]?hd(?:[ ._-]?ma)?|dts[ ._-]?x|dts|dd\+ ?(?:5[ .]1|7[ .]1|2[ .]0)?|ddp?[ ._]?(?:5[ .]1|7[ .]1|2[ .]0)?|eac3|e[ -]ac[ -]?3|ac3|aac(?:[ ._]?(?:2[ .]0|5[ .]1))?|flac|opus|mp3)\b`)
	reAtmos          = regexp.MustCompile(`(?i)\batmos\b`)
	reLow            = regexp.MustCompile(`(?i)\b(cam(?:rip)?|hdcam|ts|hdts|telesync|tc|telecine|hdtc|scr|screener|dvdscr|r5|workprint|pdvd)\b`)
	reGroup          = regexp.MustCompile(`-([A-Za-z0-9]{2,15})(?:\[[^\]]*\])?$`)
	reSep            = regexp.MustCompile(`[._]+`)
	reSpaces         = regexp.MustCompile(`\s+`)
	reBracket        = regexp.MustCompile(`\[[^\]]*\]|\{[^}]*\}`)
)

var sourceTags = []struct {
	re  *regexp.Regexp
	val string
}{
	{regexp.MustCompile(`(?i)\bremux\b`), "REMUX"},
	{regexp.MustCompile(`(?i)\b(blu[ ._-]?ray|bdrip|brrip|bdremux|bd25|bd50)\b`), "BluRay"},
	{regexp.MustCompile(`(?i)\bweb[ ._-]?dl\b`), "WEB-DL"},
	{regexp.MustCompile(`(?i)\bweb[ ._-]?rip\b`), "WEBRip"},
	{regexp.MustCompile(`(?i)\bweb\b`), "WEB"},
	{regexp.MustCompile(`(?i)\b(hdtv|pdtv|tvrip)\b`), "HDTV"},
	{regexp.MustCompile(`(?i)\b(dvd[ ._-]?rip|dvd[ ._-]?r|dvd)\b`), "DVD"},
	{regexp.MustCompile(`(?i)\b(hdrip)\b`), "HDRip"},
}

// Parse extracts structured information from a release title.
func Parse(name string) Info {
	var in Info
	s := name
	// Keep an unbracketed copy for matching tags; bracket groups often hold release group tags.
	norm := reSep.ReplaceAllString(s, " ")
	norm = strings.ReplaceAll(norm, "[", " ")
	norm = strings.ReplaceAll(norm, "]", " ")
	norm = strings.ReplaceAll(norm, "(", " ")
	norm = strings.ReplaceAll(norm, ")", " ")
	norm = reSpaces.ReplaceAllString(norm, " ")

	cut := len(norm) // index in norm where the title ends

	// Season / episode markers.
	if m := reSxxExx.FindStringSubmatchIndex(norm); m != nil {
		in.Season, in.Episode = group(norm, m, 1), group(norm, m, 2)
		if last := group(norm, m, 3); last > in.Episode {
			in.EpisodeEnd = last
		}
		cut = m[0]
	} else if m := reNxNN.FindStringSubmatchIndex(norm); m != nil {
		in.Season, in.Episode = group(norm, m, 1), group(norm, m, 2)
		cut = m[0]
	} else if first, last, at, ok := seasonRange(norm); ok {
		in.Season, in.SeasonEnd, in.IsPack = first, last, true
		cut = at
	} else if m := reSeason.FindStringSubmatchIndex(norm); m != nil {
		in.Season = group(norm, m, 1)
		if in.Season == 0 {
			in.Season = group(norm, m, 2)
		}
		in.IsPack = true
		cut = m[0]
	}
	if in.Season > 0 && in.Episode == 0 {
		in.IsPack = true
	}

	// Quality tags.
	if m := reRes.FindStringSubmatchIndex(norm); m != nil {
		in.Resolution = normRes(norm[m[2]:m[3]])
		cut = min(cut, m[0])
	}
	for _, st := range sourceTags {
		if loc := st.re.FindStringIndex(norm); loc != nil {
			in.Source = st.val
			cut = min(cut, loc[0])
			break
		}
	}
	if m := reCodec.FindStringSubmatchIndex(norm); m != nil {
		in.Codec = normCodec(norm[m[2]:m[3]])
		cut = min(cut, m[0])
	}

	// The year: the last plausible one before the markers and tags above, so
	// a title that is or holds a year keeps it ("1917.2019", "Blade.Runner.2049.2017").
	// A year that opens the name with no other after it is the title ("1917.1080p"),
	// not a year.
	if at, year := pickYear(norm, cut); year > 0 {
		in.Year = year
		if at > 0 {
			cut = min(cut, at)
		}
	}

	// A whole series: "Complete Series" (beside a year too), or a bare
	// "Complete"/"Collection" when there is no year (a year means a movie).
	if in.Season == 0 && in.Episode == 0 {
		m := reCompleteSeries.FindStringIndex(norm)
		if m == nil && in.Year == 0 {
			m = reComplete.FindStringIndex(norm)
		}
		if m != nil {
			in.IsPack = true
			if m[0] > 0 {
				cut = min(cut, m[0])
			}
		}
	}

	if m := reHDR.FindStringSubmatchIndex(norm); m != nil {
		in.HDR = normHDR(norm[m[2]:m[3]])
	}
	if reAtmos.MatchString(norm) {
		in.Audio = "Atmos"
	} else if m := reAudio.FindStringSubmatchIndex(norm); m != nil {
		in.Audio = normAudio(norm[m[2]:m[3]])
	}
	switch in.Source {
	case "BluRay", "REMUX", "WEB-DL", "WEBRip", "WEB", "HDTV":
		// A real source: "Cam" or "TS" in it is a word of the title.
	default:
		for _, m := range reLow.FindAllStringIndex(norm, -1) {
			// Only past the title ("Cam.2018…" is a film called Cam).
			if m[0] >= cut || cut == len(norm) {
				in.LowQuality = true
				break
			}
		}
	}
	if m := reGroup.FindStringSubmatch(strings.TrimSpace(name)); m != nil && !notGroup[strings.ToLower(m[1])] {
		in.Group = m[1]
	}

	title := norm
	if cut > 0 && cut < len(title) {
		title = title[:cut]
	}
	title = strings.TrimSpace(reBracket.ReplaceAllString(title, ""))
	title = strings.Trim(title, " -–—:.")
	in.Title = title
	return in
}

// notGroup are tails of tags that end a name with a dash but are no release
// group ("WEB-DL", "Blu-Ray", "DTS-HD").
var notGroup = map[string]bool{"dl": true, "rip": true, "ray": true, "hd": true, "ma": true}

// group is submatch g of m in s as a number (0 when it did not take part).
func group(s string, m []int, g int) int {
	if 2*g+1 >= len(m) || m[2*g] < 0 {
		return 0
	}
	n, _ := strconv.Atoi(s[m[2*g]:m[2*g+1]])
	return n
}

// seasonRange finds a multi-season pack ("S01-S03", "Seasons 1 to 3"): its
// first and last season and where it starts in s.
func seasonRange(s string) (first, last, at int, ok bool) {
	m := reSeasons.FindStringSubmatchIndex(s)
	if m == nil {
		return 0, 0, 0, false
	}
	for g := 1; g <= 5; g += 2 {
		if m[2*g] >= 0 {
			first, last = group(s, m, g), group(s, m, g+1)
			break
		}
	}
	if first <= 0 || last <= first {
		return 0, 0, 0, false
	}
	return first, last, m[0], true
}

// pickYear chooses the release year in s: the last plausible year that starts
// before stop (where the season markers and quality tags begin) and not at
// the very start; else the first plausible one after stop. at is its index.
func pickYear(s string, stop int) (at, year int) {
	maxYear := time.Now().Year() + 1
	var after []int
	at, year = -1, 0
	for _, m := range reYear.FindAllStringSubmatchIndex(s, -1) {
		y, _ := strconv.Atoi(s[m[2]:m[3]])
		if y > maxYear || m[2] == 0 {
			continue
		}
		if m[2] < stop {
			at, year = m[2], y
		} else if after == nil {
			after = []int{m[2], y}
		}
	}
	if year == 0 && after != nil {
		return after[0], after[1]
	}
	return at, year
}

// Covers reports whether a release holds what a series page asks for:
// season (0: any) and, within it, episode (0: any). Season packs cover their
// seasons' episodes; a complete-series pack (Season 0) covers everything.
func (in Info) Covers(season, episode int) bool {
	if season <= 0 {
		return true
	}
	if in.Episode > 0 {
		if in.Season != season {
			return false
		}
		return episode <= 0 || (episode >= in.Episode && episode <= max(in.EpisodeEnd, in.Episode))
	}
	if !in.IsPack {
		return false
	}
	if in.Season == 0 {
		return true
	}
	return season >= in.Season && season <= max(in.SeasonEnd, in.Season)
}

// countryTags are what release names add to tell same-named shows apart
// ("The.Office.US"), which the title's own name usually lacks.
var countryTags = []string{"us", "uk", "au", "nz", "ca"}

// SameTitle reports whether a release's parsed title names the title called
// name, through NormalizeTitle; a trailing country tag the name lacks is
// allowed ("The Office US" is "The Office").
func SameTitle(parsed, name string) bool {
	p, n := NormalizeTitle(parsed), NormalizeTitle(name)
	if p == n {
		return true
	}
	for _, cc := range countryTags {
		if strings.HasSuffix(p, " "+cc) && strings.TrimSuffix(p, " "+cc) == n {
			return true
		}
	}
	return false
}

func normRes(s string) string {
	s = strings.ToLower(s)
	switch s {
	case "4k", "uhd", "2160p":
		return "2160p"
	case "1080i":
		return "1080p"
	}
	return s
}

func normCodec(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ToLower(strings.ReplaceAll(s, ".", ""))
	switch s {
	case "x265", "h265", "hevc":
		return "HEVC"
	case "x264", "h264", "avc":
		return "H.264"
	case "av1":
		return "AV1"
	case "vp9":
		return "VP9"
	}
	return strings.ToUpper(s)
}

func normHDR(s string) string {
	s = strings.ToLower(s)
	switch {
	case strings.Contains(s, "hdr10+") || s == "hdr10plus":
		return "HDR10+"
	case s == "hdr10":
		return "HDR10"
	case s == "hdr":
		return "HDR"
	default:
		return "DV"
	}
}

func normAudio(s string) string {
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "atmos"):
		return "Atmos"
	case strings.Contains(l, "truehd"):
		return "TrueHD"
	case strings.HasPrefix(l, "dts"):
		if strings.Contains(l, "x") && strings.HasPrefix(l, "dtsx") || strings.Contains(l, "dts-x") || strings.Contains(l, "dts x") {
			return "DTS:X"
		}
		if strings.Contains(l, "hd") {
			return "DTS-HD"
		}
		return "DTS"
	case strings.HasPrefix(l, "dd") || strings.HasPrefix(l, "eac3") || strings.HasPrefix(l, "e-ac") || strings.HasPrefix(l, "e ac"):
		out := "DD+"
		if strings.HasPrefix(l, "dd") && !strings.HasPrefix(l, "ddp") && !strings.HasPrefix(l, "dd+") {
			out = "DD"
		}
		if strings.Contains(l, "5 1") || strings.Contains(l, "5.1") {
			out += " 5.1"
		} else if strings.Contains(l, "7 1") || strings.Contains(l, "7.1") {
			out += " 7.1"
		}
		return out
	case strings.HasPrefix(l, "ac3"):
		return "AC3"
	case strings.HasPrefix(l, "aac"):
		return "AAC"
	}
	return strings.ToUpper(s)
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// NormalizeTitle lower-cases and strips punctuation for use in grouping keys.
func NormalizeTitle(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("&", " and ", "'", "", "’", "").Replace(s)
	s = nonAlnum.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	for _, art := range []string{"the ", "a ", "an "} {
		s = strings.TrimPrefix(s, art)
	}
	return s
}

// ResolutionRank orders resolutions for scoring.
func ResolutionRank(r string) int {
	switch r {
	case "2160p":
		return 4
	case "1080p":
		return 3
	case "720p":
		return 2
	case "576p", "480p":
		return 1
	}
	return 0
}
