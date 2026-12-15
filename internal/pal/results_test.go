package pal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
	"github.com/ChrisMakrutzki/pal/space"
)

// Results say what happened to a person through Text, and keep their JSON shape: lists stay arrays.
func TestResultText(t *testing.T) {
	for name, tc := range map[string]struct {
		res        any
		text, json string
	}{
		"agents":                    {AgentList{{ID: "b1", Label: "web / claude", Agent: "claude", Status: "blocked", NeedsYou: true}}, "b1  web / claude  claude blocked  needs you", `[{"id":"b1"`},
		"no agents":                 {AgentList{}, "no agents", `[]`},
		"agent blocked":             {AgentResult{ID: "a1", Status: "blocked", NeedsYou: true}, "a1: blocked, needs you", `{"id":"a1","status":"blocked","needs_you":true}`},
		"agent idle":                {AgentResult{ID: "a1", Status: "idle"}, "a1: idle", `{"id":"a1","status":"idle"}`},
		"agent needed you":          {AgentResult{ID: "a1", Status: "done", NeededYou: true}, "a1: done, needed you", `{"id":"a1","status":"done","needed_you":true}`},
		"ports":                     {PortList{}, "no dev servers running", `[]`},
		"cleanup":                   {CleanupList{{Branch: "feat", Verdict: "removable", Reason: "PR #1 merged"}}, "removable  feat  PR #1 merged", `[{"path":""`},
		"branch":                    {BranchResult{Branch: "feat", Onto: "origin/main", Result: "rebased"}, "feat rebased onto origin/main", `{"branch":"feat"`},
		"logs":                      {LogsResult{Name: "x"}, "(no output yet)", `{"name":"x","text":""}`},
		"run":                       {RunResult{Name: "Staging", Tab: "run: Staging", Ready: true, Port: 4200}, `started Staging in tab "run: Staging", ready, port 4200`, `{"name":"Staging"`},
		"stopped":                   {RunResult{Name: "Staging"}, "", `{"name":"Staging"}`},
		"space":                     {space.Result{Host: "rex", Path: "/p/x", Branch: "feat", SpaceID: "s", Created: true}, "created rex space for /p/x (feat)", `{"host":"rex"`},
		"host":                      {HostResult{Host: "rex", Session: ptr("s1"), Sandbox: SandboxSupport{Available: true, Configured: true}}, "rex (session s1)", `{"host":"rex","session":"s1","sandbox":{"available":true,"configured":true}}`},
		"no host":                   {HostResult{Host: "none"}, "none", `{"host":"none","session":null,"sandbox":{"available":false,"configured":false}}`},
		"removed":                   {space.Result{Path: "/p/x", Removed: true, SpaceID: "s", Closed: true}, "removed /p/x and closed its space", `{"host":""`},
		"removed, space not closed": {space.Result{Path: "/p/x", Removed: true, SpaceID: "s"}, "removed /p/x; its space was not closed", `{"host":""`},
		"removed, no space":         {space.Result{Path: "/p/x", Removed: true}, "removed /p/x", `{"host":""`},
		"agent tab":                 {TabResult{Tab: "claude", ID: "b9"}, `running in tab "claude" (id b9)`, `{"tab":"claude","id":"b9"}`},
		"agent tab, no id":          {TabResult{Tab: "claude"}, `running in tab "claude"`, `{"tab":"claude"}`},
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
	c := NewCtx(host.None{}, t.TempDir())
	primitives["test.list"] = Primitive{Name: "test.list", Shows: true,
		Run:     func(*Ctx, *Step) (any, error) { return PortList{}, nil },
		Preview: func(*Ctx, *Step) (any, error) { return CleanupList{}, nil }}
	defer delete(primitives, "test.list")
	cmd := &Command{Name: "x", Steps: []string{"test.list", "open.url https://x"}}
	rs, err := DryRun(c, cmd, Values{})
	if err != nil || len(rs) != 2 || rs[0].Text != "no worktrees" || rs[1].Step != "open.url https://x" || rs[1].Result != nil {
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
	if _, _, err := SplitGlobals([]string{"--host"}); err == nil {
		t.Error("--host without a value passed")
	}
	if o := (Globals{Dir: "/a", JSON: true}).Over(Globals{Dir: "/b", DryRun: true}); o.Dir != "/b" || !o.JSON || !o.DryRun {
		t.Errorf("over: %+v", o)
	}
}

func ptr(s string) *string { return &s }

// runHost runs the host builtin in dir and returns its last report.
func runHost(t *testing.T, dir string) StepReport {
	t.Helper()
	i := slices.IndexFunc(Builtins(), func(c Command) bool { return c.Name == "host" })
	if i < 0 {
		t.Fatal("no host builtin")
	}
	cmd := Builtins()[i]
	rs, err := Run(NewCtx(host.None{}, dir), &cmd, Values{}, nopReporter{})
	if err != nil || len(rs) == 0 {
		t.Fatalf("run: %+v, %v", rs, err)
	}
	return rs[len(rs)-1]
}

// pal host reports the host it runs with; its session is null, not left out, when there is none, and sandbox is
// there when false. A missing container runtime is no error.
func TestHostCommand(t *testing.T) {
	calls, restore := sandbox.Fake(func([]string, string) (string, error) { return "", errors.New("container: not found") })
	defer restore()
	last := runHost(t, t.TempDir())
	if b, _ := json.Marshal(last.Result); string(b) != `{"host":"none","session":null,"sandbox":{"available":false,"configured":false}}` || last.Text != "none" || !last.Shows {
		t.Errorf("result %s, text %q, shows %v", b, last.Text, last.Shows)
	}
	if !slices.Equal(*calls, []string{"container system status"}) {
		t.Errorf("calls %q", *calls)
	}
}

// pal host says the project sets a sandbox when its config has a [sandbox] table, valid or not; a config that
// can't be read sets none.
func TestHostCommandSandbox(t *testing.T) {
	_, restore := sandbox.Fake(func([]string, string) (string, error) { return "", nil })
	defer restore()
	for config, want := range map[string]string{
		"[sandbox]\nruntime = \"apple\"\nimage = \"ubuntu:24.04\"\n": `{"available":true,"configured":true}`,
		"[sandbox]\n":             `{"available":true,"configured":true}`,
		"issues_repo = \"o/r\"\n": `{"available":true,"configured":false}`,
		"[sandbox]\nruntime = \n": `{"available":true,"configured":false}`,
	} {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".pal"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".pal", "config.toml"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
		last := runHost(t, dir)
		b, _ := json.Marshal(last.Result.(HostResult).Sandbox)
		if string(b) != want || last.Text != "none" {
			t.Errorf("%q: sandbox %s, text %q, want %s", config, b, last.Text, want)
		}
	}
}
