package stream

import (
	"bufio"
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	reSrtTime = regexp.MustCompile(`(\d{1,2}):(\d{2}):(\d{2})[,.](\d{1,3})`)
	reAssTags = regexp.MustCompile(`\{[^}]*\}`)
)

// ToVTT converts SRT, ASS/SSA or VTT subtitle text to WebVTT.
func ToVTT(ext string, data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(data) { // latin1 fallback
		rs := make([]rune, len(data))
		for i, b := range data {
			rs[i] = rune(b)
		}
		data = []byte(string(rs))
	}
	switch strings.ToLower(ext) {
	case ".vtt":
		if bytes.HasPrefix(bytes.TrimSpace(data), []byte("WEBVTT")) {
			return data
		}
		return append([]byte("WEBVTT\n\n"), data...)
	case ".ass", ".ssa":
		return assToVTT(data)
	}
	return srtToVTT(data)
}

func srtToVTT(data []byte) []byte {
	var out bytes.Buffer
	out.WriteString("WEBVTT\n\n")
	s := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "-->") {
			line = reSrtTime.ReplaceAllStringFunc(line, func(m string) string {
				p := reSrtTime.FindStringSubmatch(m)
				ms := p[4]
				for len(ms) < 3 {
					ms += "0"
				}
				h, _ := strconv.Atoi(p[1])
				return fmt.Sprintf("%02d:%s:%s.%s", h, p[2], p[3], ms)
			})
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return out.Bytes()
}

func assToVTT(data []byte) []byte {
	var out bytes.Buffer
	out.WriteString("WEBVTT\n\n")
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "Dialogue:") {
			continue
		}
		f := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(line, "Dialogue:")), ",", 10)
		if len(f) < 10 {
			continue
		}
		text := reAssTags.ReplaceAllString(f[9], "")
		text = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ").Replace(text)
		n++
		fmt.Fprintf(&out, "%d\n%s --> %s\n%s\n\n", n, assTime(f[1]), assTime(f[2]), strings.TrimSpace(text))
	}
	return out.Bytes()
}

// assTime converts H:MM:SS.cc to HH:MM:SS.mmm.
func assTime(s string) string {
	s = strings.TrimSpace(s)
	var h, m, sec, cs int
	fmt.Sscanf(strings.NewReplacer(".", ":").Replace(s), "%d:%d:%d:%d", &h, &m, &sec, &cs)
	return fmt.Sprintf("%02d:%02d:%02d.%03d", h, m, sec, cs*10)
}

var langWords = map[string]string{
	"pl": "pl", "english": "en", "eng": "en", "en": "en", "spanish": "es", "spa": "es", "es": "es", "french": "fr", "fre": "fr", "fra": "fr", "fr": "fr",
	"german": "de", "ger": "de", "deu": "de", "de": "de", "italian": "it", "ita": "it", "it": "it", "portuguese": "pt", "por": "pt", "pt": "pt",
	"dutch": "nl", "nl": "nl", "russian": "ru", "rus": "ru", "ru": "ru", "japanese": "ja", "jpn": "ja", "ja": "ja", "korean": "ko", "kor": "ko",
	"chinese": "zh", "chi": "zh", "zh": "zh", "arabic": "ar", "ara": "ar", "turkish": "tr", "tur": "tr", "polish": "pl", "pol": "pl", "swedish": "sv", "swe": "sv",
}

// GuessLang looks for a language word in a subtitle file name ("Movie.en.srt", "2_English.srt").
func GuessLang(name string) string {
	parts := regexp.MustCompile(`[^a-zA-Z]+`).Split(strings.ToLower(name), -1)
	for i := len(parts) - 1; i >= 0; i-- {
		if l, ok := langWords[parts[i]]; ok {
			return l
		}
	}
	return ""
}

var reVTTTime = regexp.MustCompile(`(?:(\d+):)?(\d{2}):(\d{2})\.(\d{3})`)

// ShiftVTT moves every cue `by` seconds earlier, for a video that starts `by`
// seconds into the file (a remux restarted at a seek). Cues that end before the
// new start are dropped; ones that straddle it start at 0.
func ShiftVTT(vtt []byte, by float64) []byte {
	if by <= 0 {
		return vtt
	}
	parse := func(s string) float64 {
		p := reVTTTime.FindStringSubmatch(s)
		if p == nil {
			return -1
		}
		h, _ := strconv.Atoi(p[1])
		m, _ := strconv.Atoi(p[2])
		sec, _ := strconv.Atoi(p[3])
		ms, _ := strconv.Atoi(p[4])
		return float64(h*3600+m*60+sec) + float64(ms)/1000
	}
	format := func(t float64) string {
		ms := int64(t*1000 + 0.5)
		return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
	}
	s := strings.ReplaceAll(strings.ReplaceAll(string(vtt), "\r\n", "\n"), "\r", "\n")
	var out strings.Builder
	for _, block := range strings.Split(s, "\n\n") {
		lines := strings.Split(block, "\n")
		keep := true
		for i, line := range lines {
			from, rest, ok := strings.Cut(line, "-->")
			if !ok {
				continue
			}
			start, end := parse(from), parse(rest)
			if start < 0 || end < 0 {
				break
			}
			start, end = max(0, start-by), end-by
			if end <= 0 {
				keep = false
				break
			}
			// Keep cue settings ("line:90% align:center") that follow the end time.
			settings := strings.TrimSpace(reVTTTime.ReplaceAllString(rest, ""))
			lines[i] = strings.TrimSpace(format(start) + " --> " + format(end) + " " + settings)
			break
		}
		if keep && strings.TrimSpace(block) != "" {
			out.WriteString(strings.Join(lines, "\n"))
			out.WriteString("\n\n")
		}
	}
	return []byte(out.String())
}
