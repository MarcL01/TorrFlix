// Package release parses torrent release names ("Movie.2021.1080p.BluRay.x264-GRP").
package release

import (
	"regexp"
	"strconv"
	"strings"
)

// Info is the structured result of parsing a release title.
type Info struct {
	Title      string // cleaned title portion before year / season / quality tags
	Year       int
	Season     int // 0 if none
	Episode    int // 0 if none
	IsPack     bool
	Resolution string
	Source     string
	Codec      string
	HDR        string
	Audio      string
	Group      string
	LowQuality bool
}

var (
	reYear     = regexp.MustCompile(`(?:^|[^0-9a-zA-Z])((?:19|20)[0-9]{2})(?:[^0-9a-zA-Z]|$)`)
	reSxxExx   = regexp.MustCompile(`(?i)\bS(\d{1,2})[ ._-]?E(\d{1,3})(?:[ ._-]?(?:E|-E?)\d{1,3})*\b`)
	reNxNN     = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{2,3})\b`)
	reSeason   = regexp.MustCompile(`(?i)\b(?:S(\d{1,2})|Season[ ._-]?(\d{1,2}))\b`)
	reComplete = regexp.MustCompile(`(?i)\b(complete|collection|integrale|full[ ._-]?series)\b`)
	reRes      = regexp.MustCompile(`(?i)\b(2160p|4k|uhd|1080[pi]|720p|576p|480p|360p)\b`)
	reCodec    = regexp.MustCompile(`(?i)\b(x[ .]?265|h[ .]?265|hevc|x[ .]?264|h[ .]?264|avc|av1|xvid|divx|vp9)\b`)
	reHDR      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(hdr10\+|hdr10plus|hdr10|hdr|dolby[ ._-]?vision|dovi|dv)(?:[^a-z0-9]|$)`)
	reAudio    = regexp.MustCompile(`(?i)\b(atmos|truehd|dts[ ._-]?hd(?:[ ._-]?ma)?|dts[ ._-]?x|dts|ddp?[ ._]?(?:5[ .]1|7[ .]1|2[ .]0)?|eac3|e[ -]ac[ -]?3|ac3|aac(?:[ ._]?(?:2[ .]0|5[ .]1))?|flac|opus|mp3)\b`)
	reAtmos    = regexp.MustCompile(`(?i)\batmos\b`)
	reLow      = regexp.MustCompile(`(?i)\b(cam(?:rip)?|hdcam|ts|hdts|telesync|tc|telecine|hdtc|scr|screener|dvdscr|r5|workprint|pdvd)\b`)
	reGroup    = regexp.MustCompile(`-([A-Za-z0-9]{2,15})(?:\[[^\]]*\])?$`)
	reSep      = regexp.MustCompile(`[._]+`)
	reSpaces   = regexp.MustCompile(`\s+`)
	reBracket  = regexp.MustCompile(`\[[^\]]*\]|\{[^}]*\}`)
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

	if m := reYear.FindStringSubmatchIndex(norm); m != nil {
		in.Year, _ = strconv.Atoi(norm[m[2]:m[3]])
		if m[2] < cut && m[2] > 0 {
			cut = m[2]
		}
	}
	if m := reSxxExx.FindStringSubmatchIndex(norm); m != nil {
		in.Season, _ = strconv.Atoi(norm[m[2]:m[3]])
		in.Episode, _ = strconv.Atoi(norm[m[4]:m[5]])
		cut = min(cut, m[0])
	} else if m := reNxNN.FindStringSubmatchIndex(norm); m != nil {
		in.Season, _ = strconv.Atoi(norm[m[2]:m[3]])
		in.Episode, _ = strconv.Atoi(norm[m[4]:m[5]])
		cut = min(cut, m[0])
	} else if m := reSeason.FindStringSubmatchIndex(norm); m != nil {
		g := 2
		if m[2] < 0 {
			g = 4
		}
		in.Season, _ = strconv.Atoi(norm[m[g]:m[g+1]])
		in.IsPack = true
		cut = min(cut, m[0])
	}
	if in.Season == 0 && reComplete.MatchString(norm) && !reYear.MatchString(norm) {
		in.IsPack = true
	}
	if in.Season > 0 && in.Episode == 0 {
		in.IsPack = true
	}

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
	if m := reHDR.FindStringSubmatchIndex(norm); m != nil {
		in.HDR = normHDR(norm[m[2]:m[3]])
	}
	if reAtmos.MatchString(norm) {
		in.Audio = "Atmos"
	} else if m := reAudio.FindStringSubmatchIndex(norm); m != nil {
		in.Audio = normAudio(norm[m[2]:m[3]])
	}
	if reLow.MatchString(norm) && in.Source != "BluRay" && in.Source != "WEB-DL" && in.Source != "WEBRip" && in.Source != "REMUX" {
		in.LowQuality = true
	}
	if m := reGroup.FindStringSubmatch(strings.TrimSpace(name)); m != nil {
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
		if strings.HasPrefix(l, "dd") && !strings.HasPrefix(l, "ddp") {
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
