package prompt

import (
	"strings"
	"unicode"
)

// How well a row fits what was typed, best first. Rows are ordered by tier, then by use.
const (
	tierNone  = iota
	tierMore  // some word only in the description
	tierFuzzy // every word in the name, some by its initials (sn: space new) or its letters in order (spnew)
	tierName  // every word in the name as written
	tierStart // the name starts with what was typed
)

// tier ranks name (with more, its description) against the typed text: every typed word must be found.
func tier(name, more, typed string) int {
	typed = strings.ToLower(strings.TrimSpace(typed))
	if typed == "" {
		return tierStart
	}
	lname, lmore := strings.ToLower(name), strings.ToLower(more)
	if strings.HasPrefix(lname, typed) {
		return tierStart
	}
	t := tierName
	for _, w := range strings.Fields(typed) {
		switch {
		case strings.Contains(lname, w):
		case fuzzy([]rune(lname), []rune(w)) != nil:
			t = min(t, tierFuzzy)
		case strings.Contains(lmore, w):
			t = tierMore
		default:
			return tierNone
		}
	}
	return t
}

// marks are the letters of label that the typed words matched, for showing them.
func marks(label, typed string) map[int]bool {
	out := map[int]bool{}
	l := []rune(strings.ToLower(label))
	for _, w := range strings.Fields(strings.ToLower(typed)) {
		rw := []rune(w)
		if i := runeIndex(l, rw); i >= 0 {
			for j := range rw {
				out[i+j] = true
			}
			continue
		}
		for _, i := range fuzzy(l, rw) {
			out[i] = true
		}
	}
	return out
}

func runeIndex(s, sub []rune) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if string(s[i:i+len(sub)]) == string(sub) {
			return i
		}
	}
	return -1
}

// fuzzy finds the letters of w in s in order, starting at the start of a word and preferring starts of words, so
// initials match (sn: Space New) and so does a name typed without its spaces (spnew); nil when they aren't there.
func fuzzy(s, w []rune) []int {
	start := func(i int) bool { return i == 0 || !unicode.IsLetter(s[i-1]) && !unicode.IsDigit(s[i-1]) }
	var try func(si, wi int) []int
	try = func(si, wi int) []int {
		if wi == len(w) {
			return []int{}
		}
		// the next letter at the start of a later word first, else the very next letter of this one
		for i := si; i < len(s); i++ {
			if s[i] == w[wi] && start(i) {
				if rest := try(i+1, wi+1); rest != nil {
					return append([]int{i}, rest...)
				}
			}
		}
		if wi > 0 && si < len(s) && s[si] == w[wi] {
			if rest := try(si+1, wi+1); rest != nil {
				return append([]int{si}, rest...)
			}
		}
		return nil
	}
	if len(w) == 0 || len(w) > len(s) {
		return nil
	}
	return try(0, 0)
}

// cutMiddle shortens s to n letters by taking out its middle: names that differ at the end stay apart.
func cutMiddle(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 3 {
		return cut(s, n)
	}
	head := (n - 1) / 2
	return string(r[:head]) + "…" + string(r[len(r)-(n-1-head):])
}
