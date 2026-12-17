package script

import "testing"

func TestPronouncer(t *testing.T) {
	p := NewPronouncer([]Rule{
		{Word: "Nguyen", SayAs: "win"},
		{Word: "nguyen", SayAs: "ignored, same word"},
		{Word: "Nguyen Dental", SayAs: "Win Dental"},
		{Word: "US", SayAs: "U S", MatchCase: true},
		{Word: "C++", SayAs: "C plus plus"},
		{Word: "win", SayAs: "never applied to replacements"},
	})
	cases := map[string]string{
		"Welcome to Nguyen Dental.":      "Welcome to Win Dental.",
		"Ask for Dr. NGUYEN or nguyens.": "Ask for Dr. win or nguyens.",
		"Call us in the US.":             "Call us in the U S.",
		"We teach C++ and C.":            "We teach C plus plus and C.",
		"A win for all":                  "A never applied to replacements for all",
		"":                               "",
	}
	for in, want := range cases {
		if got := p.Apply(in); got != want {
			t.Errorf("Apply(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NewPronouncer(nil).Apply("same"); got != "same" {
		t.Error(got)
	}
}
