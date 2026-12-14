package pal

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/host"
)

// fakeAgents puts programs named names, and nothing else, on PATH for the test: the agents it has installed.
func fakeAgents(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

func TestInstalledAgentsOnly(t *testing.T) {
	fakeAgents(t, "codex")
	open := find(t, "space new")
	if _, err := open.Bind([]string{"pr:1", "--agent", "codex"}, nil); err != nil {
		t.Errorf("installed codex: %v", err)
	}
	if _, err := open.Bind([]string{"pr:1", "--agent", "claude"}, nil); err == nil {
		t.Error("accepted claude, which is not installed")
	}
	a, _ := NextArg(open, []string{"--agent"})
	cands, err := Complete(&Ctx{}, *a)
	if err != nil || len(cands) != 1 || cands[0].Value != "codex" {
		t.Errorf("--agent candidates = %v, %v; want only codex", cands, err)
	}
	dir := t.TempDir()
	if got, err := defaultAgent(dir, dir); got != "codex" || err != nil {
		t.Errorf("defaultAgent() = %q, %v; want codex", got, err)
	}
	fakeAgents(t)
	if _, err := defaultAgent(dir, dir); err == nil {
		t.Error("defaultAgent: no error with no agent installed")
	}
}

func TestSplit(t *testing.T) {
	for in, want := range map[string][]string{
		`a b  c`:                {"a", "b", "c"},
		`"IntelliJ IDEA" $wt`:   {"IntelliJ IDEA", "$wt"},
		`'$x stays' "$y goes"`:  {"$x stays", "$y goes"},
		`a\ b "q\"x" \$z`:       {"a b", `q"x`, "$z"},
		"tab\tand\nnewline":     {"tab", "and", "newline"},
		`--agent= --task=$task`: {"--agent=", "--task=$task"},
		`""`:                    {""},
		``:                      nil,
	} {
		got, err := Split(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Split(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Split(`"open`); err == nil {
		t.Error("unterminated quote: no error")
	}
	// steps keep quoted $ literal through expansion
	got, _ := splitStep(`'$x' "$y" \$z`)
	if want := []string{"$$x", "$y", "$$z"}; !reflect.DeepEqual(got, want) {
		t.Errorf("splitStep = %q, want %q", got, want)
	}
}

func TestExpand(t *testing.T) {
	vars := map[string]string{"a": "x y", "1": "one", "10": "ten", "a_1": "u"}
	for in, want := range map[string]string{"$a": "x y", "${a}!": "x y!", "$1": "one", "$10": "ten", "$$a": "$a",
		"$nope": "", "$a_1/": "u/", "cost $": "cost $", "$-x": "$-x", "${open": "${open"} {
		if got := expand(in, vars); got != want {
			t.Errorf("expand(%q) = %q, want %q", in, got, want)
		}
	}
}

func registry() *Registry {
	r := &Registry{}
	r.Add(Builtins()...)
	return r
}

func TestMatch(t *testing.T) {
	r := registry()
	c, rest, err := r.Match([]string{"space", "new", "pr:1", "--no-focus"})
	if err != nil || c.Name != "space new" || !reflect.DeepEqual(rest, []string{"pr:1", "--no-focus"}) {
		t.Fatalf("space new: %v %q %v", c, rest, err)
	}
	if c, _, _ := r.Match([]string{"run", "start", "Staging"}); c == nil || c.Name != "run start" {
		t.Errorf("run: %v", c)
	}
	var ue *UsageError
	if _, _, err := r.Match([]string{"space"}); !errors.As(err, &ue) || !strings.Contains(err.Error(), "cleanup, close, list, new, open, remove") {
		t.Errorf("partial: %v", err)
	}
	if _, _, err := r.Match([]string{"bogus"}); !errors.As(err, &ue) {
		t.Errorf("unknown: %v", err)
	}
	if got := r.Next([]string{"open"}); !reflect.DeepEqual(got, []string{"finder", "github", "issue", "pr"}) {
		t.Errorf("Next(open) = %q", got)
	}
}

func TestAddReplaces(t *testing.T) {
	r := registry()
	n := len(r.All())
	r.Add(Command{Name: "run start", Source: "project", Steps: []string{"sh true"}})
	if len(r.All()) != n {
		t.Errorf("duplicate added")
	}
	if c, _, _ := r.Match([]string{"run", "start"}); c.Source != "project" {
		t.Errorf("not replaced: %v", c.Source)
	}
}

func find(t *testing.T, name string) *Command {
	t.Helper()
	c, _, err := registry().Match(strings.Fields(name))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBind(t *testing.T) {
	fakeAgents(t, "claude")
	vars := map[string]string{"WORKTREE": "/w", "URL": "u"} // URL: what open github sets
	open := find(t, "space new")
	v, err := open.Bind([]string{"--agent", "claude", "pr:1", "--no-focus"}, vars)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"target": "pr:1", "agent": "claude", "task": "", "model": "", "allow_dir": "", "no_focus": "true", "base": ""}
	if !reflect.DeepEqual(v.Named, want) || !reflect.DeepEqual(v.Positional, []string{"pr:1"}) {
		t.Errorf("Bind = %v %q", v.Named, v.Positional)
	}

	var ue *UsageError
	_, err = open.Bind(nil, vars)
	if !errors.As(err, &ue) || ue.Missing == nil || ue.Missing.Name != "target" {
		t.Errorf("missing target: %v", err)
	}
	for _, bad := range [][]string{{"pr:1", "pr:2"}, {"pr:1", "--bogus"}, {"pr:1", "--agent"}, {"pr:1", "--no-focus=maybe"}} {
		if _, err := open.Bind(bad, vars); !errors.As(err, &ue) {
			t.Errorf("Bind(%q): %v", bad, err)
		}
	}

	rm := find(t, "space remove")
	v, err = rm.Bind(nil, vars)
	if err != nil || v.Named["worktree"] != "/w" || v.Named["force"] != "false" ||
		v.Named["delete_branch"] != "false" || v.Named["keep_branch"] != "false" {
		t.Errorf("defaults: %v %v", v.Named, err)
	}
	if v, err := rm.Bind([]string{"--delete-branch", "--keep-branch"}, vars); err != nil ||
		v.Named["delete_branch"] != "true" || v.Named["keep_branch"] != "true" {
		t.Errorf("branch flags: %v %v", v.Named, err)
	}
	if v, _ := rm.Bind([]string{"--", "--odd-branch"}, vars); v.Named["worktree"] != "--odd-branch" {
		t.Errorf("after --: %v", v.Named)
	}
}

func TestEnum(t *testing.T) {
	c := Command{Name: "x", Args: []Arg{{Name: "env", Complete: "enum", Options: []string{"staging", "prod"}}}}
	if _, err := c.Bind([]string{"dev"}, nil); err == nil {
		t.Error("enum: accepted dev")
	}
	if v, err := c.Bind([]string{"prod"}, nil); err != nil || v.Named["env"] != "prod" {
		t.Errorf("enum: %v %v", v, err)
	}
	if _, err := c.Bind([]string{"prod whatever"}, nil); err == nil {
		t.Error("enum: accepted words after a value")
	}
	fakeAgents(t, "claude")
	agent := find(t, "space new")
	if _, err := agent.Bind([]string{"pr:1", "--agent", "claude\t--model opus --add-dir /x"}, nil); err != nil {
		t.Errorf("agent with flags: %v", err)
	}
	if _, err := agent.Bind([]string{"pr:1", "--agent", "echo claude"}, nil); err == nil {
		t.Error("agent: accepted echo")
	}
}

func TestUsage(t *testing.T) {
	if got := find(t, "space new").Usage(); got != "space new <target> [--agent <agent>] [--task <task>] [--model <model>] [--allow-dir <allow-dir>…] [--no-focus] [--base <base>]" {
		t.Errorf("Usage = %s", got)
	}
	if got := find(t, "agent start").Usage(); got != "agent start [<agent>] [--task <task>] [--model <model>] [--allow-dir <allow-dir>…] [--label <label>]" {
		t.Errorf("Usage = %s", got)
	}
}

// A repeatable flag keeps every value, in order, through the command's step.
func TestRepeatBind(t *testing.T) {
	cmd := find(t, "space new")
	v, err := cmd.Bind([]string{"pr:1", "--allow-dir", "/a", "--allow-dir=/b", "--model", "x", "--model", "y"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.Named["allow_dir"] != "/a\n/b" || v.Named["model"] != "y" {
		t.Errorf("Bind = %q", v.Named)
	}
	_, s, _, err := prepare(cmd.Steps[0], v.Named)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.List("allow_dir"); !reflect.DeepEqual(got, []string{"/a", "/b"}) {
		t.Errorf("List(allow_dir) = %q", got)
	}
	if got := s.List("task"); got != nil {
		t.Errorf("List of an empty value = %q", got)
	}
}

// agentCommand is --agent (or the default agent) with --model and --allow-dir in the agent's spelling.
func TestAgentCommand(t *testing.T) {
	fakeAgents(t, "claude", "codex", "pi")
	c := ctx(t)
	tmp := t.TempDir()
	os.Mkdir(filepath.Join(c.Dir, "sub"), 0o755)
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.Mkdir(filepath.Join(home, "notes"), 0o755)
	cmd := func(step string) ([]string, error) {
		t.Helper()
		_, s, _, err := prepare(step, nil)
		if err != nil {
			t.Fatal(err)
		}
		words, _, err := c.agentCommand(s.Str("agent"), c.Worktree, s)
		return words, err
	}
	for _, tc := range []struct {
		step string
		want []string
	}{
		{"agent.start claude --model sonnet --allow-dir " + tmp, []string{"claude", "--model", "sonnet", "--add-dir", tmp}},
		{"agent.start codex --allow-dir sub", []string{"codex", "--add-dir", filepath.Join(c.Dir, "sub")}},
		{"agent.start claude --allow-dir ~/notes", []string{"claude", "--add-dir", filepath.Join(home, "notes")}},
		{"agent.start --model m", []string{"claude", "--model", "m"}},
		{"agent.start 'claude --verbose' --model opus", []string{"claude", "--verbose", "--model", "opus"}},
		{"agent.start pi --model x", []string{"pi", "--model", "x"}},
		{"agent.start claude", []string{"claude"}},
	} {
		if got, err := cmd(tc.step); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q, %v; want %q", tc.step, got, err, tc.want)
		}
	}
	if _, err := cmd("agent.start claude --allow-dir nope"); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("missing directory: %v", err)
	}
	if _, err := cmd("agent.start pi --allow-dir " + tmp); err == nil || !strings.Contains(err.Error(), "pi has no option for --allow-dir") {
		t.Errorf("pi --allow-dir: %v", err)
	}
	fakeAgents(t, "codex")
	if got, err := cmd("agent.start --allow-dir " + tmp); err != nil || !reflect.DeepEqual(got, []string{"codex", "--add-dir", tmp}) {
		t.Errorf("default codex: %q, %v", got, err)
	}
}

// space.open refuses --model or --allow-dir that no agent would get, before making anything.
func TestSpaceOpenAgentOptionsNeedAgent(t *testing.T) {
	fakeAgents(t, "pi")
	c := ctx(t)
	for step, want := range map[string]string{
		"space.open new:x --model x":                "--model and --allow-dir need --agent or --task",
		"space.open new:x --allow-dir /":            "--model and --allow-dir need --agent or --task",
		"space.open new:x --agent pi --allow-dir /": "pi has no option for --allow-dir",
	} {
		_, s, _, err := prepare(step, map[string]string{})
		if err != nil {
			t.Fatal(err)
		}
		// c is no repository, so an error other than want would come from making the worktree
		if _, err := spaceOpen(c, s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v; want %q", step, err, want)
		}
	}
}

func TestSpaceNewBase(t *testing.T) {
	c := find(t, "space new")
	i := slices.IndexFunc(c.Args, func(a Arg) bool { return a.Name == "base" })
	if i < 0 || !c.Args[i].Flag || c.Args[i].Bool {
		t.Fatalf("space new: no base flag in %v", c.Args)
	}
	x := ctx(t)
	s := &Step{vals: Values{Named: map[string]string{"target": x.Dir, "dir": "true", "base": "origin/main"}}, Vars: map[string]string{}}
	if _, err := spaceOpen(x, s); err == nil || !strings.Contains(err.Error(), "only for a new branch") {
		t.Errorf("space.open --dir --base: %v", err)
	}
}

func TestNextArg(t *testing.T) {
	c := find(t, "space new")
	if a, fv := NextArg(c, []string{"--agent", "claude"}); a == nil || a.Name != "target" || fv {
		t.Errorf("after a flag value: %v %v", a, fv)
	}
	if a, fv := NextArg(c, []string{"--agent"}); a == nil || a.Name != "agent" || !fv {
		t.Errorf("waiting for a flag value: %v %v", a, fv)
	}
	if a, _ := NextArg(c, []string{"--no-focus"}); a == nil || a.Name != "target" {
		t.Errorf("after a switch: %v", a)
	}
	if a, _ := NextArg(c, []string{"--"}); a == nil || a.Name != "target" {
		t.Errorf("after --: %v", a)
	}
	if a, _ := NextArg(c, []string{"pr:1"}); a != nil {
		t.Errorf("complete: %v", a)
	}
}

func TestWorktreePath(t *testing.T) {
	c := ctx(t)
	if p, err := c.worktreePath(""); err != nil || p != c.Worktree {
		t.Errorf("default: %q %v", p, err)
	}
	sub := filepath.Join(c.Dir, "sub")
	os.Mkdir(sub, 0o755)
	if p, err := c.worktreePath("sub"); err != nil || p != sub {
		t.Errorf("relative dir: %q %v", p, err)
	}
}

func TestHasCandidates(t *testing.T) {
	for _, tc := range []struct {
		a    Arg
		want bool
	}{{Arg{Complete: "pr"}, true}, {Arg{OptionsCommand: "echo a"}, true}, {Arg{Complete: "enum"}, false},
		{Arg{Complete: "enum", Options: []string{"a"}}, true}, {Arg{}, false}} {
		if tc.a.HasCandidates() != tc.want {
			t.Errorf("%+v: got %v", tc.a, !tc.want)
		}
	}
}

func ctx(t *testing.T) *Ctx {
	t.Helper()
	dir := t.TempDir()
	c := NewCtx(host.None{}, dir)
	c.Capture = true
	return c
}

type record struct{ started []string }

func (r *record) Start(s string)  { r.started = append(r.started, s) }
func (r *record) Done(StepReport) {}

func TestPlan(t *testing.T) {
	c := ctx(t)
	cmd := find(t, "open finder")
	v, _ := cmd.Bind(nil, c.Vars)
	steps, err := Plan(c, cmd, v)
	if err != nil || len(steps) != 1 || steps[0] != "open.app Finder "+c.Worktree {
		t.Errorf("Plan = %q, %v", steps, err)
	}
	if _, err := Plan(c, &Command{Name: "x", Steps: []string{"nope.step"}}, Values{}); err == nil {
		t.Error("unknown step: no error")
	}
}

func TestRunShellSteps(t *testing.T) {
	c := ctx(t)
	cmd := &Command{Name: "greet", Args: []Arg{{Name: "who"}}, Steps: []string{
		`set GREETING printf 'hi %s' "$who"`,
		`sh echo "$GREETING / $1 / $WORKTREE" > out.txt`,
	}}
	v, err := cmd.Bind([]string{"you all"}, c.Vars)
	if err != nil {
		t.Fatal(err)
	}
	rep := &record{}
	reports, err := Run(c, cmd, v, rep)
	if err != nil {
		t.Fatalf("Run: %v %+v", err, reports)
	}
	b, _ := os.ReadFile(filepath.Join(c.Worktree, "out.txt"))
	if got, want := strings.TrimSpace(string(b)), "hi you all / you all / "+c.Worktree; got != want {
		t.Errorf("out.txt = %q, want %q", got, want)
	}
	if len(rep.started) != 2 || len(reports) != 2 || !reports[1].OK {
		t.Errorf("reports: %+v", reports)
	}
}

func TestRunStopsAtFailure(t *testing.T) {
	c := ctx(t)
	cmd := &Command{Name: "x", Steps: []string{"sh echo one", "sh exit 3", "sh echo never"}}
	reports, err := Run(c, cmd, Values{}, &record{})
	if err == nil || len(reports) != 2 || reports[1].OK || reports[0].Output != "one\n" {
		t.Errorf("reports: %+v, err %v", reports, err)
	}
}

func TestNoneTerminalsDetached(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	nt := &host.NoneTerminals{}
	if err := nt.RunInTab("run: hello", dir, "echo started", true); err != nil {
		t.Fatal(err)
	}
	if nt.PID == 0 || !strings.HasSuffix(nt.Log, filepath.Base(dir)+"-hello.log") {
		t.Errorf("pid %d log %s", nt.PID, nt.Log)
	}
}

func TestExpandOperators(t *testing.T) {
	vars := map[string]string{"set": "yes", "empty": "", "port": "4200"}
	for in, want := range map[string]string{
		"${set:-no}":                "yes",
		"${empty:-no}":              "no",
		"${unset:-$port}":           "4200",
		"${set:+on}":                "on",
		"${empty:+on}":              "",
		"${set:?gone}":              "yes",
		"x${unset:-${set:-z}}y":     "xyesy",
		"https://h:${port:?nope}/x": "https://h:4200/x",
	} {
		if got, err := expandErr(in, vars); err != nil || got != want {
			t.Errorf("expandErr(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := expandErr("${empty:?no dev server port yet}", vars); err == nil || err.Error() != "no dev server port yet" {
		t.Errorf(":? message: %v", err)
	}
	if w, err := splitStep(`open.url "x" ${PORT:?kein Port: grün} tail`); err != nil || len(w) != 4 || w[2] != "${PORT:?kein Port: grün}" {
		t.Errorf("splitStep keeps ${…} one word: %q %v", w, err)
	}
	if _, err := expandErr("${unset:?}", vars); err == nil || err.Error() != "unset is empty" {
		t.Errorf(":? default message: %v", err)
	}
}

func TestContextVars(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".pal", "config.toml"), "[[run]]\nname = \"dev\"\ncommand = \"x\"\nport = 4321\n")
	c := NewCtx(host.None{}, dir)
	if c.Vars["PORT"] != "4321" {
		t.Errorf("PORT = %q", c.Vars["PORT"])
	}
	cmd := &Command{Name: "x", Steps: []string{"open.url http://localhost:${PORT:?no port}/"}}
	steps, err := Plan(c, cmd, Values{})
	if err != nil || steps[0] != "open.url http://localhost:4321/" {
		t.Errorf("Plan = %q, %v", steps, err)
	}
	delete(c.Vars, "PORT")
	if _, err := Plan(c, cmd, Values{}); err == nil || !strings.Contains(err.Error(), "no port") {
		t.Errorf("missing PORT: %v", err)
	}
}

func TestURLTarget(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"https://github.com/acme/app/pull/12", "pr:12"},
		{"https://github.com/acme/app/pull/12/files#diff-1\n", "pr:12"},
		{"https://github.com/ACME/app/issues/7", "issue:7"},
		{"https://github.com/acme/tracker/issues/9", "issue:9"},
		{"https://github.com/acme/tracker/pull/9", ""}, // a PR of the issues repo isn't this project's
		{"https://github.com/other/app/pull/12", ""},
		{"see https://github.com/acme/app/pull/12", ""}, // only a URL alone
		{"pr:12", ""},
	} {
		got := ""
		if c := urlTarget(tc.text, "acme/app", "acme/tracker"); c != nil {
			got = c.Value
		}
		if got != tc.want {
			t.Errorf("urlTarget(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

// A value that looks like an option stays the argument the step wrote it as.
func TestStepValueStartingWithDashes(t *testing.T) {
	_, s, _, err := prepare("agent.send $agent $text --wait=$wait", map[string]string{"agent": "a1", "text": "--force it", "wait": "true"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Str("text") != "--force it" || !s.Bool("wait") || s.Str("agent") != "a1" {
		t.Errorf("read %v", s.vals.Named)
	}
	// and an option the step wrote stays one; an empty value is a missing argument
	if _, _, _, err := prepare("agent.send $agent $text", map[string]string{"agent": "a1"}); err == nil || !strings.Contains(err.Error(), "missing <text>") {
		t.Errorf("empty text: %v", err)
	}
	if _, _, _, err := prepare("agent.send a b --nope", nil); err == nil || !strings.Contains(err.Error(), "unknown option") {
		t.Errorf("unknown option: %v", err)
	}
	if _, s, _, err := prepare("agent.wait a1 --after-start", nil); err != nil || !s.Bool("after_start") {
		t.Errorf("--after-start: %v", err)
	}
	if _, s, _, err := prepare("agent.wait a1 --through-prompts", nil); err != nil || !s.Bool("through_prompts") {
		t.Errorf("--through-prompts: %v", err)
	}
}

// Every built-in command's steps read against their step's arguments, with defaults only.
func TestBuiltinsPrepare(t *testing.T) {
	for _, cmd := range Builtins() {
		vars := map[string]string{"WORKTREE": "/w", "URL": "u"} // URL: what open github sets
		for _, a := range cmd.Args {
			switch {
			case a.Bool:
				vars[a.Name] = "false"
			case a.Default != "":
				vars[a.Name] = expand(a.Default, vars)
			case !a.Flag && !a.Optional:
				vars[a.Name] = "x"
			}
		}
		for _, st := range cmd.Steps {
			if _, _, _, err := prepare(st, vars); err != nil {
				t.Errorf("%s: %s: %v", cmd.Name, st, err)
			}
		}
	}
}

func TestOf(t *testing.T) {
	c := of("run.logs", Command{})
	if c.Name != "run logs" || c.Steps[0] != "run.logs $config --lines=$lines" || c.Usage() != "run logs <config> [--lines <lines>]" {
		t.Errorf("%q %q %q", c.Name, c.Steps[0], c.Usage())
	}
}
