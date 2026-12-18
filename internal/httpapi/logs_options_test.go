package httpapi

import (
	"net/url"
	"testing"
)

func TestLogOptionsDefaultsAndClamps(t *testing.T) {
	cases := map[string]struct {
		query string
		tail  int64
	}{
		"default":  {"", 500},
		"low":      {"tailLines=0", 1},
		"high":     {"tailLines=99999", 5000},
		"in range": {"tailLines=42", 42},
		"negative": {"tailLines=-7", 1},
	}
	for name, tc := range cases {
		query, _ := url.ParseQuery(tc.query)
		options, err := logOptions(query)
		if err != nil || options.TailLines != tc.tail {
			t.Errorf("%s: tail = %d, err = %v, want %d", name, options.TailLines, err, tc.tail)
		}
	}
	query, _ := url.ParseQuery("follow=true&previous=1")
	options, err := logOptions(query)
	if err != nil || !options.Follow || !options.Previous {
		t.Fatalf("follow/previous not parsed: %+v, %v", options, err)
	}
	query, _ = url.ParseQuery("follow=yes")
	if _, err := logOptions(query); err == nil {
		t.Fatal("follow=yes should be rejected")
	}
}
