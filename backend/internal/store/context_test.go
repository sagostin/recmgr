package store

import (
	"strings"
	"testing"

	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

func speechView(id, voice, text string) BlockView {
	return BlockView{Block: models.Block{ID: id, Kind: script.KindSpeech}, Spec: Spec{Provider: "el", Voice: voice, Text: text}}
}

func TestReadingContext(t *testing.T) {
	secs := []SectionView{
		{Blocks: []BlockView{
			speechView("a", "v1", "Thank you for calling."),
			{Block: models.Block{ID: "p", Kind: script.KindPause}},
			speechView("b", "v1", "Press one for sales."),
		}},
		{Blocks: []BlockView{
			speechView("c", "v1", "Press two for support."),
			speechView("d", "v2", "Goodbye."),
		}},
	}
	got := readingContext(secs)
	if g := got["a"]; g.prev != "" || g.next != "Press one for sales. Press two for support." {
		t.Errorf("a: %+v", g)
	}
	if g := got["b"]; g.prev != "Thank you for calling." || g.next != "Press two for support." {
		t.Errorf("b: across pause and section: %+v", g)
	}
	if g := got["c"]; g.next != "" {
		t.Errorf("c: a different voice should not be context: %+v", g)
	}
	if g := got["d"]; g.prev != "" || g.next != "" {
		t.Errorf("d: %+v", g)
	}
}

func TestContextCapped(t *testing.T) {
	long := strings.Repeat("word ", 300)
	got := readingContext([]SectionView{{Blocks: []BlockView{speechView("a", "v", long), speechView("b", "v", "Hi.")}}})
	if p := got["b"].prev; len(p) > contextChars || strings.HasPrefix(p, " ") {
		t.Errorf("prev not capped on a word: %d %q", len(p), p[:10])
	}
}
