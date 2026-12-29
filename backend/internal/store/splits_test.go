package store

import (
	"slices"
	"testing"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// Two sections: a (1s), a 300ms gap, b (2s), then a 500ms pause and c (1s).
func splitFixture() ([]models.Block, []audio.Span) {
	blocks := []models.Block{
		{ID: "a", Kind: script.KindSpeech, SectionTitle: "Welcome"},
		{ID: "b", Kind: script.KindSpeech, SectionTitle: "Welcome"},
		{ID: "p", Kind: script.KindPause, SectionTitle: "Menu", SectionIndex: 1},
		{ID: "c", Kind: script.KindSpeech, SectionTitle: "Menu", SectionIndex: 1},
	}
	return blocks, []audio.Span{
		{Piece: 0, Kind: audio.SpanSpeech, StartMs: 0, DurMs: 1000},
		{Piece: -1, Kind: audio.SpanGap, StartMs: 1000, DurMs: 300},
		{Piece: 1, Kind: audio.SpanSpeech, StartMs: 1300, DurMs: 2000},
		{Piece: 2, Kind: audio.SpanPause, StartMs: 3300, DurMs: 500},
		{Piece: 3, Kind: audio.SpanSpeech, StartMs: 3800, DurMs: 1000},
	}
}

func TestSplitPinsAndFalls(t *testing.T) {
	blocks, spans := splitFixture()
	const lead = 400
	for _, c := range []struct {
		at      int
		anchor  string
		offset  int
		fromEnd bool
	}{
		{100, "a", -300, false},  // in the lead-in
		{400, "a", 0, false},     // on a block's start
		{900, "a", 500, false},   // inside a block
		{1500, "b", -200, false}, // in a gap: pinned to what follows
		{3900, "p", 200, false},  // inside a pause
		{5700, "c", 500, true},   // after the last word
	} {
		var x models.Split
		pinSplit(&x, c.at, blocks, spans, lead)
		if x.AnchorBlockID == nil || *x.AnchorBlockID != c.anchor || x.OffsetMs != c.offset || x.FromEnd != c.fromEnd {
			t.Errorf("pin at %d = %+v", c.at, x)
		}
		if got := splitTimes([]models.Split{x}, blocks, spans, lead); got[0] != c.at {
			t.Errorf("split at %d reads back as %d", c.at, got[0])
		}
	}

	// When audio changes length, a split never reaches into the next block or
	// the one before the gap it was put in.
	a, b := "a", "b"
	got := splitTimes([]models.Split{{AnchorBlockID: &a, OffsetMs: 1800}, {AnchorBlockID: &b, OffsetMs: -900}}, blocks, spans, 0)
	if !slices.Equal(got, []int{1000, 1000}) {
		t.Errorf("clamped = %v", got)
	}
}

func TestCutPoints(t *testing.T) {
	if got := cutPoints([]int{3000, 20, 1000, 1040, 4980, 9000}, 5000); !slices.Equal(got, []int{1000, 3000}) {
		t.Errorf("cuts = %v", got)
	}
}

func TestPartsOf(t *testing.T) {
	blocks, spans := splitFixture()
	parts := partsOf([]int{1150, 3300, 4850}, 6000, 0, blocks, spans)
	want := []struct {
		name       string
		start, dur int
		blocks     []int
	}{
		{"01-welcome", 0, 1150, []int{0}},
		{"02-welcome", 1150, 2150, []int{1}},
		{"03-menu", 3300, 1550, []int{3}},
		{"04-part-4", 4850, 1150, nil}, // music only
	}
	if len(parts) != len(want) {
		t.Fatalf("parts %+v", parts)
	}
	for i, w := range want {
		p := parts[i]
		if p.Name != w.name || p.StartMs != w.start || p.DurationMs != w.dur || !slices.Equal(p.blocks, w.blocks) {
			t.Errorf("part %d = %+v, want %+v", i+1, p, w)
		}
	}
	if one := partsOf(nil, 4800, 0, blocks, spans); len(one) != 1 || one[0].DurationMs != 4800 {
		t.Errorf("unsplit = %+v", one)
	}
}

func TestRepin(t *testing.T) {
	order := []string{"a", "b", "c"}
	at := func(id string, off int, end bool) models.Split {
		return models.Split{AnchorBlockID: &id, OffsetMs: off, FromEnd: end}
	}
	for _, c := range []struct {
		x       models.Split
		dropped []string
		want    string // "" = goes away
		offset  int
	}{
		{at("b", 700, false), []string{"b"}, "c", 0},
		{at("a", 700, false), []string{"a", "b"}, "c", 0},
		{at("c", 0, false), []string{"c"}, "", 0},
		{at("c", 250, true), []string{"c"}, "b", 250},
	} {
		got, ok := repin(c.x, order, c.dropped)
		if ok != (c.want != "") || (ok && (*got.AnchorBlockID != c.want || got.OffsetMs != c.offset)) {
			t.Errorf("repin %s off %v = %s %+v %v", *c.x.AnchorBlockID, c.dropped, *got.AnchorBlockID, got, ok)
		}
	}
}

func TestPlainTimelineIgnoresTakesAndRowIDs(t *testing.T) {
	one, two := "t1", "t2"
	a := &models.TimelineState{Blocks: []models.BlockState{{ID: "b", TakeID: &one}}, Layers: []models.LayerState{{Layer: models.Layer{ID: "x", FileID: "f"}}}}
	b := &models.TimelineState{Blocks: []models.BlockState{{ID: "b", TakeID: &two}}, Layers: []models.LayerState{{Layer: models.Layer{ID: "y", FileID: "f"}}}}
	if !sameJSON(plainTimeline(a, false), plainTimeline(b, false)) {
		t.Error("a new recording or a re-added track isn't a timeline change")
	}
	if sameJSON(plainTimeline(a, true), plainTimeline(b, true)) {
		t.Error("with takes, a different recording is a difference")
	}
	b.Blocks[0].TrimEndMs = 10
	if sameJSON(plainTimeline(a, false), plainTimeline(b, false)) {
		t.Error("a cut is a timeline change")
	}
}
