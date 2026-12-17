package store

import (
	"strings"
	"testing"

	"recording-manager/internal/models"
)

func TestSampleText(t *testing.T) {
	if got, _ := SampleText("  "); got != DefaultSampleText {
		t.Errorf("empty = %q", got)
	}
	if got, _ := SampleText(" Hello \n  there "); got != "Hello there" {
		t.Errorf("tidy = %q", got)
	}
	if _, err := SampleText(strings.Repeat("é", maxSampleText+1)); err == nil {
		t.Error("too long should fail")
	}
	if _, err := SampleText(strings.Repeat("é", maxSampleText)); err != nil {
		t.Errorf("at the limit: %v", err)
	}
}

func TestSampleKeys(t *testing.T) {
	p := models.Provider{ID: "el", Type: "elevenlabs", Model: "m1"}
	p.Options.V = map[string]string{"stability": "0.5"}
	v1, k1 := sampleKeys(p, "anna", "Hi", 1)
	v2, k2 := sampleKeys(p, "ben", "Hi", 1)
	if v1 != v2 || k1 == k2 {
		t.Error("voices share a variant but not a key")
	}
	for name, q := range map[string]models.Provider{
		"model":   {ID: "el", Type: "elevenlabs", Model: "m2", Options: p.Options},
		"options": {ID: "el", Type: "elevenlabs", Model: "m1"},
	} {
		if v, _ := sampleKeys(q, "anna", "Hi", 1); v == v1 {
			t.Errorf("changing the %s should make new samples", name)
		}
	}
	if v, _ := sampleKeys(p, "anna", "Hi", 1.1); v == v1 {
		t.Error("speed should change the variant")
	}
	if SampleSpeed(0) != 1 || SampleSpeed(5) != 2 || SampleSpeed(0.1) != 0.5 {
		t.Error("speed bounds")
	}
}
