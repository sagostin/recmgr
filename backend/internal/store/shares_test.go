package store

import "testing"

func TestEmailAllowed(t *testing.T) {
	list, err := cleanEmails([]string{"Jane@Acme.com, @acme.co.uk", "bob@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0] != "jane@acme.com" {
		t.Fatalf("cleaned list = %v", list)
	}
	for email, want := range map[string]bool{
		"jane@acme.com":     true,
		" JANE@acme.com ":   true,
		"sam@acme.co.uk":    true,
		"sam@notacme.co.uk": false,
		"bob@example.org":   false,
		"":                  false,
	} {
		if got := EmailAllowed(list, email); got != want {
			t.Errorf("EmailAllowed(%q) = %v, want %v", email, got, want)
		}
	}
	if !EmailAllowed(nil, "") {
		t.Error("an empty list should let anyone in")
	}
	if _, err := cleanEmails([]string{"not-an-email"}); err == nil {
		t.Error("expected an error for a bad address")
	}
}

func TestReadable(t *testing.T) {
	got := readable("Thanks for calling {{company}}. [laughs] We're open {{hours}}.", map[string]string{"company": "Acme"})
	if got != "Thanks for calling Acme. We're open {{hours}}." {
		t.Errorf("readable = %q", got)
	}
}

func TestSnapshotText(t *testing.T) {
	pg := PublicGreeting{Sections: []PublicSection{
		{Title: "Welcome", Blocks: []PublicBlock{{Kind: "speech", Text: "Hello."}, {Kind: "pause", PauseMs: 500}}},
		{Blocks: []PublicBlock{{Kind: "speech", Text: "Press 1."}}},
	}}
	want := "# Welcome\nHello.\n[pause 500ms]\n\nPress 1."
	if got := snapshotText(pg); got != want {
		t.Errorf("snapshotText = %q, want %q", got, want)
	}
}
