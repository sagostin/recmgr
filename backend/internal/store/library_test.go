package store

import "testing"

func TestAssetName(t *testing.T) {
	for in, want := range map[string][2]string{
		"Hold Music.MP3":     {"Hold Music", ".mp3"},
		"/tmp/x/chime.wav":   {"chime", ".wav"},
		"  no extension  ":   {"no extension", ""},
		"pack.v2.final.flac": {"pack.v2.final", ".flac"},
	} {
		if n, e := AssetName(in); n != want[0] || e != want[1] {
			t.Errorf("AssetName(%q) = %q, %q; want %q, %q", in, n, e, want[0], want[1])
		}
	}
}

func TestGuessKind(t *testing.T) {
	for ms, want := range map[int]string{800: "effect", 3000: "effect", 8000: "jingle", 29999: "jingle", 30000: "music", 180000: "music"} {
		if got := GuessKind(ms); got != want {
			t.Errorf("GuessKind(%d) = %s, want %s", ms, got, want)
		}
	}
}
