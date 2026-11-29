package main

import (
	"regexp"
	"testing"
)

// TestCollapseBlanksIsTheOldRegexp: collapseBlanks does what the regular expression it replaced did, on every kind of run.
func TestCollapseBlanksIsTheOldRegexp(t *testing.T) {
	re := regexp.MustCompile(`[ \t]{2,}`)
	for _, s := range []string{"", "a", "a b", "a  b", "a   b    c", "a\tb", "a\t\tb", "a \t b", " a", "  a", "a  ", "a ", "\t\t", " ", "x  y\nz  w", "é  é", "a  b c   d e"} {
		if got, want := collapseBlanks(s), re.ReplaceAllString(s, " "); got != want {
			t.Errorf("%q: %q, want %q", s, got, want)
		}
	}
}
