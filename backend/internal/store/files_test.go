package store

import (
	"testing"

	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

func TestFileUses(t *testing.T) {
	files := []models.File{
		{ID: "old", Name: "hold music.mp3"},
		{ID: "dup", Name: "hold music.mp3"}, // same clip name: the older file plays
		{ID: "logo", Name: "logo [v2].wav"},
		{ID: "spare", Name: "spare.wav"},
	}
	blocks := []models.Block{
		{Kind: script.KindClip, Text: script.ClipName("hold music.mp3")},
		{Kind: script.KindClip, Text: script.ClipName("hold music.mp3")},
		{Kind: script.KindClip, Text: script.ClipName("logo [v2].wav")},
		{Kind: script.KindClip, Text: "missing.wav"},
		{Kind: script.KindSpeech, Text: script.ClipName("spare.wav")},
	}
	layers := []models.Layer{{FileID: "logo"}, {FileID: "dup"}, {FileID: "dup"}}
	got := fileUses(files, blocks, layers)
	want := map[string]models.FileUses{
		"old":  {Clips: 2},
		"dup":  {Layers: 2},
		"logo": {Clips: 1, Layers: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: got %+v, want %+v", id, got[id], w)
		}
	}
	if got["spare"] != (models.FileUses{}) {
		t.Errorf("spare should be unused, got %+v", got["spare"])
	}
}
