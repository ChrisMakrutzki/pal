package prompt

import "testing"

func TestTier(t *testing.T) {
	for _, tc := range []struct {
		name, more, typed string
		want              int
	}{
		{"space new", "make a worktree", "sp", tierStart},
		{"space new", "make a worktree", "new", tierName},
		{"space new", "make a worktree", "new sp", tierName},
		{"space new", "make a worktree", "sn", tierFuzzy},
		{"space new", "make a worktree", "spnew", tierFuzzy},
		{"agent start", "start an agent in a new tab of this space", "new sp", tierMore},
		{"space new", "make a worktree", "worktree", tierMore},
		{"space new", "make a worktree", "xyz", tierNone},
		{"status", "", "stts", tierNone}, // letters in order, but not along the words
		{"run logs", "", "rl", tierFuzzy},
		{"feature/bridge-x-setup", "", "bxs", tierFuzzy},
	} {
		if got := tier(tc.name, tc.more, tc.typed); got != tc.want {
			t.Errorf("tier(%q, %q) = %d, want %d", tc.name, tc.typed, got, tc.want)
		}
	}
}

func TestMarksAndCutMiddle(t *testing.T) {
	m := marks("space new", "sn")
	if len(m) != 2 || !m[0] || !m[6] {
		t.Errorf("marks sn: %v", m)
	}
	if m := marks("space new", "new"); len(m) != 3 || !m[6] {
		t.Errorf("marks new: %v", m)
	}
	if got := cutMiddle("storefront-tech-temperature-slider-cleanup", 21); got != "storefront…er-cleanup" || len([]rune(got)) != 21 {
		t.Errorf("cutMiddle: %q", got)
	}
}
