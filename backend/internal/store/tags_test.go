package store

import (
	"reflect"
	"testing"
)

func TestNormalizeTags(t *testing.T) {
	got := NormalizeTags([]string{" After Hours ", "#Christmas", "after-hours", "", "SPANISH", "-x-"})
	want := []string{"after-hours", "christmas", "spanish", "x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}
