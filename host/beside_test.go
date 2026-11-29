package host

import (
	"strings"
	"testing"
)

// tabsOnly is an app with run tabs and nothing beside them.
type tabsOnly struct{ None }

func (tabsOnly) Name() string { return "tabs" }

func (tabsOnly) Terminals() Terminals { return &recorder{} }

// bare is an app with neither tabs nor a place beside.
type bare struct{ None }

func (bare) Name() string { return "bare" }

// recorder is terminals that remember what they were asked to run.
type recorder struct {
	NoneTerminals
	label, dir, command string
	closeOnExit         bool
}

func (r *recorder) RunInTab(label, dir, command string, closeOnExit bool) error {
	r.label, r.dir, r.command, r.closeOnExit = label, dir, command, closeOnExit
	return nil
}

func TestTabBeside(t *testing.T) {
	b, err := BesideFor(tabsOnly{})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Beside("doc: a b.md", "/w", []string{"/bin/pal", "-C", "/my dir", "doc", "show", "it's.md"}); err != nil {
		t.Fatal(err)
	}
	r := b.(tabBeside).t.(*recorder)
	if r.label != "doc: a b.md" || r.dir != "/w" || !r.closeOnExit || r.command != `/bin/pal -C '/my dir' doc show 'it'\''s.md'` {
		t.Errorf("ran %+v", r)
	}
}

func TestBesideNeedsTerminals(t *testing.T) {
	if _, err := BesideFor(bare{}); err == nil || !strings.Contains(err.Error(), "bare") {
		t.Errorf("an app without tabs: %v", err)
	}
}
