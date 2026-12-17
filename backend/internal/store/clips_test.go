package store

import (
	"strings"
	"testing"

	"recording-manager/internal/models"
)

func order(secs []blockSection) string {
	var parts []string
	for _, s := range secs {
		var ids []string
		for _, b := range s.Blocks {
			ids = append(ids, b.ID)
		}
		parts = append(parts, strings.Join(ids, ","))
	}
	return strings.Join(parts, "|")
}

func TestPlace(t *testing.T) {
	mk := func() []blockSection {
		return []blockSection{
			{Title: "A", Blocks: []*models.Block{{ID: "a1"}, {ID: "a2"}}},
			{Title: "B", Blocks: []*models.Block{{ID: "b1"}}},
		}
	}
	one := 0
	for _, c := range []struct {
		at   Anchor
		want string
	}{
		{Anchor{BlockID: "a2"}, "a1,x,a2|b1"},
		{Anchor{BlockID: "a2", After: true}, "a1,a2,x|b1"},
		{Anchor{BlockID: "b1"}, "a1,a2|x,b1"},
		{Anchor{Section: &one}, "a1,a2|b1,x"}, // index 1 is section B
		{Anchor{BlockID: "gone"}, "a1,a2|b1,x"},
		{Anchor{}, "a1,a2|b1,x"},
	} {
		secs := mk()
		if c.at.Section != nil {
			n := 1
			c.at.Section = &n
		}
		place(&secs, &models.Block{ID: "x"}, c.at)
		if got := order(secs); got != c.want {
			t.Errorf("place(%+v) = %s, want %s", c.at, got, c.want)
		}
	}
	var empty []blockSection
	place(&empty, &models.Block{ID: "x"}, Anchor{})
	if order(empty) != "x" {
		t.Errorf("into nothing: %s", order(empty))
	}
}

func TestCutLength(t *testing.T) {
	if got := cutLength(2000, models.Block{TrimStartMs: 300, TrimEndMs: 200}); got != 1500 {
		t.Errorf("cut = %d", got)
	}
	if got := cutLength(2000, models.Block{TrimStartMs: 3000}); got != 50 {
		t.Errorf("over-cut = %d", got)
	}
	if got := cutLength(0, models.Block{}); got != 0 {
		t.Errorf("empty = %d", got)
	}
}
