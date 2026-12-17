package studio

import (
	"reflect"
	"testing"
)

func TestParseCaptions(t *testing.T) {
	srt := "1\r\n00:00:00,000 --> 00:00:02,500\r\nThank you for calling\r\n<i>Acme</i>.\r\n\r\n2\r\n00:00:03,100 --> 00:00:05,000\r\nFor sales, press 1.\r\n"
	got := ParseCaptions([]byte(srt))
	want := []Cue{{0, 2500, "Thank you for calling Acme."}, {3100, 5000, "For sales, press 1."}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("srt: got %+v", got)
	}
	vtt := "WEBVTT\n\n00:01.200 --> 00:02.000\nHello\n\nnote-id\n01:00:00.5 --> 01:00:01.000\nLater"
	got = ParseCaptions([]byte(vtt))
	if len(got) != 2 || got[0].StartMs != 1200 || got[1].StartMs != 3600500 || got[1].Text != "Later" {
		t.Fatalf("vtt: got %+v", got)
	}
}

func TestSortAndScript(t *testing.T) {
	f := []InFile{{Name: "Block 10.mp3"}, {Name: "Block 2.mp3"}, {Name: "block 1.mp3"}}
	SortNatural(f)
	if f[0].Name != "block 1.mp3" || f[1].Name != "Block 2.mp3" || f[2].Name != "Block 10.mp3" {
		t.Fatalf("sort: %+v", f)
	}
	if s := TextToScript("Hello there.\nPress 1.\n"); s != "Hello there.\n\nPress 1." {
		t.Fatalf("script: %q", s)
	}
	if s := TextToScript("# A\nHi\n\n# B\nBye"); s != "# A\nHi\n\n# B\nBye" {
		t.Fatalf("script kept: %q", s)
	}
	if n := CleanName("02_welcome-msg.mp3"); n != "Welcome msg" {
		t.Fatalf("name: %q", n)
	}
}
