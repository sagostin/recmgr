package suggest

import (
	"reflect"
	"testing"

	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

func TestValues(t *testing.T) {
	in := Input{
		CompanyName: "Acme",
		Profile:     models.Profile{Phone: "250-555-1234", Website: " "},
		Variables:   map[string]string{"company": "Acme Dental", "reopen_date": "Jan 2", "blank": ""},
	}
	want := map[string]string{"company": "Acme Dental", "phone": "250-555-1234", "reopen_date": "Jan 2"}
	if got := in.Values(); !reflect.DeepEqual(got, want) {
		t.Errorf("Values() = %v, want %v", got, want)
	}
}

func TestCleanFixes(t *testing.T) {
	values := map[string]string{"website": "acme.com", "phone": "250-555-1234", "company": "Nguyen Dental"}
	existing := []script.Rule{{Word: "Nguyen", SayAs: "win"}}
	got := CleanFixes([]VariableFix{
		{Variable: "{{website}}", Word: " acme.com ", SayAs: "acme dot com"},
		{Variable: "phone", Word: "250-555-1234", SayAs: "two five zero, five five five, one two three four"},
		{Variable: "website", Word: "ACME.COM", SayAs: "duplicate word"},
		{Variable: "company", Word: "Nguyen", SayAs: "nwin"},           // already in the pronunciation list
		{Variable: "company", Word: "Smith", SayAs: "smyth"},           // not in the value
		{Variable: "missing", Word: "acme.com", SayAs: "acme dot com"}, // no such variable
		{Variable: "phone", Word: "", SayAs: "x"},
		{Variable: "company", Word: "Dental", SayAs: "dental"}, // no change
	}, values, existing)
	want := []VariableFix{
		{Variable: "website", Value: "acme.com", Word: "acme.com", SayAs: "acme dot com"},
		{Variable: "phone", Value: "250-555-1234", Word: "250-555-1234", SayAs: "two five zero, five five five, one two three four"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CleanFixes() =\n%+v\nwant\n%+v", got, want)
	}
}

// A fix the writer proposes for a value must change what the voice says once the
// value is substituted into a block, the way the store builds the spoken text.
func TestFixAppliesAfterVariables(t *testing.T) {
	vars := map[string]string{"website": "acme.com"}
	pr := script.NewPronouncer([]script.Rule{{Word: "acme.com", SayAs: "acme dot com"}})
	got := pr.Apply(script.ApplyVariables("Visit {{website}} today.", vars))
	if want := "Visit acme dot com today."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
