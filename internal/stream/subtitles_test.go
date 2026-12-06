package stream

import (
	"strings"
	"testing"
)

func TestSrtToVTT(t *testing.T) {
	in := "1\r\n00:00:01,5 --> 00:00:03,250\r\nHello\r\n\r\n2\r\n01:02:03,004 --> 01:02:04,000\r\nWorld\r\n"
	out := string(ToVTT(".srt", []byte(in)))
	for _, want := range []string{"WEBVTT", "00:00:01.500 --> 00:00:03.250", "01:02:03.004 --> 01:02:04.000", "Hello"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, ",") && strings.Contains(out, "-->") && strings.Contains(strings.Split(out, "-->")[0], ",") {
		t.Fatal("comma timestamps left")
	}
}

func TestAssToVTT(t *testing.T) {
	in := "[Events]\nDialogue: 0,0:00:01.50,0:00:03.00,Default,,0,0,0,,{\\i1}Hi\\Nthere{\\i0}\n"
	out := string(ToVTT(".ass", []byte(in)))
	if !strings.Contains(out, "00:00:01.500 --> 00:00:03.000") || !strings.Contains(out, "Hi\nthere") {
		t.Fatal(out)
	}
}

func TestGuessLang(t *testing.T) {
	if GuessLang("Movie.2020.English.srt") != "en" || GuessLang("x.fr.srt") != "fr" || GuessLang("plain.srt") != "" {
		t.Fatal("lang guess")
	}
}
