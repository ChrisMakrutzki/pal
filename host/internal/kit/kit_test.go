package kit

import "testing"

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"claude":    "claude",
		"--model=x": "--model=x",
		"a b":       "'a b'",
		"it's":      `'it'\''s'`,
		"":          "''",
	} {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
