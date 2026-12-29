package device

import (
	"strings"
	"testing"
)

func TestCleanOwnName(t *testing.T) {
	for in, want := range map[string]string{
		"":                           "",
		"   ":                        "",
		"  Zolder \t links ":         "Zolder links",
		"Café 2":                     "Café 2",
		strings.Repeat("é", 20):      strings.Repeat("é", 20),
		" " + strings.Repeat("a", 20): strings.Repeat("a", 20),
	} {
		if got, err := CleanOwnName(in); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{strings.Repeat("a", 21), "a\x00b", "a\u202eb", "\xff"} {
		if got, err := CleanOwnName(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}
