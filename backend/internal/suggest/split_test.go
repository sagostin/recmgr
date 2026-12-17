package suggest

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitApply(t *testing.T) {
	src := strings.Join([]string{
		"Thank you for calling", "Acme Dental.", "For bookings, press 1.", "[pause 1s]", "Call 555 1234.",
		"Our office is now closed.", "Please call Acme Dental tomorrow.",
	}, "\n\n")
	lines := Lines(src)
	if len(lines) != 7 || lines[3].PauseMs != 1000 {
		t.Fatalf("lines: %+v", lines)
	}
	p := Plan{Greetings: []PlanGreeting{
		{Name: "After hours", Type: "after_hours", Start: 5, Variables: []PlanVariable{{Name: "company", Value: "Acme Dental"}}},
		{Name: "Main", Type: "day", Start: 1, // off by one: should still open at line 0
			Sections:    []PlanSection{{Title: "Welcome", Start: 2}, {Title: "Menu", Start: 2}},
			BlockStarts: []int{99, 2},
			Variables:   []PlanVariable{{Name: "{{company}}", Value: "Acme Dental"}, {Name: "phone", Value: "555 1234"}, {Name: "bad name", Value: "x"}}},
	}}
	p.Normalize(lines, true)
	if p.LineCount != 7 || len(p.Greetings) != 2 || p.Greetings[0].Start != 0 || p.Greetings[1].Start != 5 {
		t.Fatalf("greetings: %+v", p.Greetings)
	}
	if got := p.Greetings[0].BlockStarts; !reflect.DeepEqual(got, []int{0, 2, 3, 4}) {
		t.Fatalf("block starts %v", got)
	}
	parts := p.Apply(lines)
	if len(parts) != 2 {
		t.Fatal(len(parts))
	}
	want := "# Welcome\n\nThank you for calling {{company}}.\n\nFor bookings, press 1.\n\n[pause 1s]\n\nCall {{phone}}.\n"
	if parts[0].Script != want {
		t.Errorf("script:\n%q\nwant\n%q", parts[0].Script, want)
	}
	if !reflect.DeepEqual(parts[0].Sources, [][]int{{0, 1}, {2}, {3}}) {
		t.Errorf("sources %v", parts[0].Sources)
	}
	if !reflect.DeepEqual(parts[0].Variables, map[string]string{"company": "Acme Dental", "phone": "555 1234"}) {
		t.Errorf("vars %v", parts[0].Variables)
	}
	if parts[1].Script != "Our office is now closed. Please call {{company}} tomorrow.\n" || !reflect.DeepEqual(parts[1].Sources, [][]int{{4, 5}}) {
		t.Errorf("part 2: %q %v", parts[1].Script, parts[1].Sources)
	}

	p.Greetings[1].Include = false
	if n := len(p.Apply(lines)); n != 1 {
		t.Errorf("excluded greeting still built: %d", n)
	}
}
