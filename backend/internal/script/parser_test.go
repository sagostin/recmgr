package script

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	src := `Thank you for calling {{company}}. [pause 500ms] We're glad you called.

# Menu
[voice: nova] [speed: 0.9] For sales, press 1. [break] For support, press 2.
[pause 1.5s]
[laughs] Otherwise stay on the line.

#
Trailing untitled section.`

	got := Parse(src)
	f := 0.9
	want := []Section{
		{Title: "", Blocks: []Block{
			{Kind: KindSpeech, Text: "Thank you for calling {{company}}."},
			{Kind: KindPause, PauseMs: 500},
			{Kind: KindSpeech, Text: "We're glad you called."},
		}},
		{Title: "Menu", Blocks: []Block{
			{Kind: KindSpeech, Text: "For sales, press 1.", Voice: "nova", Speed: &f},
			{Kind: KindSpeech, Text: "For support, press 2.", Voice: "nova", Speed: &f},
			{Kind: KindPause, PauseMs: 1500},
			{Kind: KindSpeech, Text: "[laughs] Otherwise stay on the line.", Voice: "nova", Speed: &f},
		}},
		{Title: "", Blocks: []Block{{Kind: KindSpeech, Text: "Trailing untitled section."}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	// Round trip.
	again := Parse(Serialize(got))
	if !reflect.DeepEqual(again, got) {
		t.Fatalf("round trip mismatch:\n%s\n%+v", Serialize(got), again)
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]int{"": 1000, "2": 2000, "1.5s": 1500, "250ms": 250, "3 seconds": 3000, "bogus": 1000, "999s": MaxPauseMs}
	for in, want := range cases {
		if got := ParseDuration(in); got != want {
			t.Errorf("ParseDuration(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestVariables(t *testing.T) {
	vars := map[string]string{"company": "Acme"}
	if got := ApplyVariables("Hi {{ company }} and {{x}}", vars); got != "Hi Acme and {{x}}" {
		t.Fatal(got)
	}
	if got := UnresolvedVariables("{{company}} {{hours}}", vars); !reflect.DeepEqual(got, []string{"hours"}) {
		t.Fatal(got)
	}
}

func TestClips(t *testing.T) {
	secs := Parse("# Hello\n[audio: Hold chime.mp3] Thanks for calling. [sound: ding]\n\n[clip:  two  words ]")
	var kinds, texts []string
	for _, b := range secs[0].Blocks {
		kinds = append(kinds, b.Kind)
		texts = append(texts, b.Text)
	}
	if strings.Join(kinds, ",") != "clip,speech,clip,clip" {
		t.Fatalf("kinds %v (%q)", kinds, texts)
	}
	if texts[0] != "Hold chime.mp3" || texts[2] != "ding" || texts[3] != "two words" {
		t.Fatalf("texts %q", texts)
	}
	again := Parse(Serialize(secs))
	if len(again[0].Blocks) != 4 || again[0].Blocks[0].Kind != KindClip || again[0].Blocks[0].Text != "Hold chime.mp3" {
		t.Fatalf("round trip %+v", again)
	}
	if ClipName(" a [b]  c ") != "a (b) c" {
		t.Fatal(ClipName(" a [b]  c "))
	}
}
