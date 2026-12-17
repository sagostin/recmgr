package store

import "testing"

func TestDiffStats(t *testing.T) {
	cases := []struct {
		a, b         string
		added, rmved int
	}{
		{"", "", 0, 0},
		{"", "a\nb", 2, 0},
		{"a\nb", "", 0, 2},
		{"a\nb\nc", "a\nB\nc", 1, 1},
		{"a\nb\nc", "a\nc", 0, 1},
		{"# W\nhello\n\n# M\nmenu", "# W\nhello there\n\n# M\nmenu\n\nbye", 3, 1},
	}
	for _, c := range cases {
		ad, rm := diffStats(c.a, c.b)
		if ad != c.added || rm != c.rmved {
			t.Errorf("diffStats(%q,%q) = +%d -%d, want +%d -%d", c.a, c.b, ad, rm, c.added, c.rmved)
		}
	}
}
