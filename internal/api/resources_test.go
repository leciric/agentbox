package api

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// Rounded to the second, until would leave out what started just before it.
func TestResourceQueryKeepsFractions(t *testing.T) {
	t.Parallel()
	since := time.Date(2026, 1, 2, 12, 34, 56, 250e6, time.UTC)
	until := since.Add(time.Second / 4)
	v, err := url.ParseQuery(strings.TrimPrefix(ResourceQuery{Since: since, Until: until}.query(), "?"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]time.Time{"since": since, "until": until} {
		if got, err := time.Parse(time.RFC3339, v.Get(name)); err != nil || !got.Equal(want) {
			t.Errorf("%s = %v, %v; want %v", name, got, err, want)
		}
	}
}
