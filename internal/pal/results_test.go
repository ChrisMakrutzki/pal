package pal

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/space"
)

// Results say what happened to a person through Text, and keep their JSON shape: lists stay arrays.
func TestResultText(t *testing.T) {
	for name, tc := range map[string]struct {
		res        any
		text, json string
	}{
		"ports":                     {PortList{}, "no dev servers running", `[]`},
		"cleanup":                   {CleanupList{{Branch: "feat", Verdict: "removable", Reason: "PR #1 merged"}}, "removable  feat  PR #1 merged", `[{"path":""`},
		"branch":                    {BranchResult{Branch: "feat", Onto: "origin/main", Result: "rebased"}, "feat rebased onto origin/main", `{"branch":"feat"`},
		"logs":                      {LogsResult{Name: "x"}, "(no output yet)", `{"name":"x","text":""}`},
		"run":                       {RunResult{Name: "Staging", Tab: "run: Staging", Ready: true, Port: 4200}, `started Staging in tab "run: Staging", ready, port 4200`, `{"name":"Staging"`},
		"stopped":                   {RunResult{Name: "Staging"}, "", `{"name":"Staging"}`},
		"space":                     {space.Result{Path: "/p/x", Branch: "feat", SpaceID: "s", Created: true}, "created space for /p/x (feat)", `{"space_id":"s"`},
		"removed":                   {space.Result{Path: "/p/x", Removed: true, SpaceID: "s", Closed: true}, "removed /p/x and closed its space", `{"space_id":"s"`},
		"removed, space not closed": {space.Result{Path: "/p/x", Removed: true, SpaceID: "s"}, "removed /p/x; its space was not closed", `{"space_id":"s"`},
		"removed, no space":         {space.Result{Path: "/p/x", Removed: true}, "removed /p/x", `{"path":"/p/x"`},
	} {
		if got := textOf(tc.res); got != tc.text {
			t.Errorf("%s: text %q, want %q", name, got, tc.text)
		}
		if b, _ := json.Marshal(tc.res); !strings.HasPrefix(string(b), tc.json) {
			t.Errorf("%s: json %s, want %s…", name, b, tc.json)
		}
	}
	if textOf(nil) != "" || textOf(map[string]int{"stopped": 1}) != "" {
		t.Error("a result without Text says something")
	}
}

// A report carries its step's text and whether it is something to read; --dry-run asks a step for its preview.
func TestRunReportAndDryRun(t *testing.T) {
	c := NewCtx(nil, t.TempDir())
	primitives["test.list"] = Primitive{Name: "test.list", Shows: true,
		Run:     func(*Ctx, *Step) (any, error) { return PortList{}, nil },
		Preview: func(*Ctx, *Step) (any, error) { return CleanupList{}, nil }}
	defer delete(primitives, "test.list")
	cmd := &Command{Name: "x", Steps: []string{"test.list", "sh echo x"}}
	rs, err := DryRun(c, cmd, Values{})
	if err != nil || len(rs) != 2 || rs[0].Text != "no worktrees" || rs[1].Step != "sh echo x" || rs[1].Result != nil {
		t.Errorf("dry run: %+v, %v", rs, err)
	}
	cmd.Steps = cmd.Steps[:1]
	rs, err = Run(c, cmd, Values{}, nopReporter{})
	if err != nil || len(rs) != 1 || rs[0].Text != "no dev servers running" || !rs[0].Shows {
		t.Errorf("run: %+v, %v", rs, err)
	}
}

type nopReporter struct{}

func (nopReporter) Start(string)    {}
func (nopReporter) Done(StepReport) {}

// Reserved words and options a step doesn't have are caught when the file is read.
func TestCheckReservedAndStepOptions(t *testing.T) {
	if err := check(Command{Name: "list things", Steps: []string{"sh true"}}); err == nil {
		t.Error("a command named list passed")
	}
	if err := check(Command{Name: "x", Steps: []string{"space.cleanup --list"}}); err == nil || !strings.Contains(err.Error(), "no option --list") {
		t.Errorf("unknown step option: %v", err)
	}
	if err := check(Command{Name: "x", Steps: []string{"space.open pr:$1 --agent claude --no-focus"}}); err != nil {
		t.Error(err)
	}
	g, rest, err := SplitGlobals([]string{"-C", "/x", "space", "new", "--help", "--json", "--", "--dry-run"})
	if err != nil || g.Dir != "/x" || !g.Help || !g.JSON || g.DryRun || !slices.Equal(rest, []string{"space", "new", "--", "--dry-run"}) {
		t.Errorf("%+v %q %v", g, rest, err)
	}
	if _, _, err := SplitGlobals([]string{"--prefill"}); err == nil {
		t.Error("--prefill without a value passed")
	}
	if o := (Globals{Dir: "/a", JSON: true}).Over(Globals{Dir: "/b", DryRun: true}); o.Dir != "/b" || !o.JSON || !o.DryRun {
		t.Errorf("over: %+v", o)
	}
}

// Outside Rex a step that acts in Rex fails with needs Rex instead of running, and --dry-run says so.
func TestRexStepOutsideRex(t *testing.T) {
	c := NewCtx(nil, t.TempDir())
	ran := false
	primitives["test.rex"] = Primitive{Name: "test.rex", Rex: true,
		Run:     func(*Ctx, *Step) (any, error) { ran = true; return nil, nil },
		Preview: func(*Ctx, *Step) (any, error) { ran = true; return nil, nil }}
	defer delete(primitives, "test.rex")
	cmd := &Command{Name: "x", Steps: []string{"test.rex"}}
	if _, err := Run(c, cmd, Values{}, nopReporter{}); err != errNotRex || ran {
		t.Errorf("run: %v, ran %v", err, ran)
	}
	if rs, err := DryRun(c, cmd, Values{}); err != nil || len(rs) != 1 || rs[0].Text != errNotRex.Error() || ran {
		t.Errorf("dry run: %+v, %v, ran %v", rs, err, ran)
	}
}
