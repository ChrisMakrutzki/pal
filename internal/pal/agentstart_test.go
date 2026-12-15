package pal

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// appFake is an app whose tabs record what is typed into them and whose agent in tab "claude" (terminal b7) reports
// the statuses in turn, then the last one.
type appFake struct {
	host.None
	typed []string
	agent agentFake
}

type agentFake struct {
	statuses []string
	sent     map[string]string
}

func (f *appFake) Terminals() host.Terminals { return f }
func (f *appFake) Agents() host.Agents       { return &f.agent }

func (f *appFake) RunInTab(label, dir, command string, closeOnExit bool) error {
	f.typed = append(f.typed, command)
	return nil
}
func (f *appFake) Roots() (map[int]string, error)                    { return nil, nil }
func (f *appFake) Interrupt(terminal string) error                   { return nil }
func (f *appFake) Read(label, dir string, lines int) (string, error) { return "", nil }
func (f *appFake) TabTerminal(label string) (string, error) {
	if label == "claude" {
		return "b7", nil
	}
	return "", nil
}

func (f *agentFake) Send(id, text string) error {
	f.sent[id] = text
	return nil
}
func (f *agentFake) Read(id string, lines int) (string, error) { return "", nil }
func (f *agentFake) Status(id string) (string, error) {
	st := f.statuses[0]
	if len(f.statuses) > 1 {
		f.statuses = f.statuses[1:]
	}
	return st, nil
}

func TestAgentStartSendsTheTaskOnceUp(t *testing.T) {
	defer func(p, s time.Duration) { host.StatusPoll, host.ReadySettle = p, s }(host.StatusPoll, host.ReadySettle)
	host.StatusPoll, host.ReadySettle = time.Millisecond, time.Millisecond
	f := &appFake{agent: agentFake{statuses: []string{"", "idle", "working"}, sent: map[string]string{}}}
	c := ctx(t)
	c.Host = f
	step := func(named map[string]string) *Step { return &Step{vals: Values{Named: named}} }

	res, err := agentStart(c, step(map[string]string{"agent": "claude --add-dir /tmp", "task": "say hi"}))
	if err != nil {
		t.Fatal(err)
	}
	r := res.(TabResult)
	if len(f.typed) != 1 || f.typed[0] != `'claude' '--add-dir' '/tmp'` || f.agent.sent["b7"] != "say hi" ||
		r.Tab != "claude" || r.ID != "b7" || r.Status != "working" || r.Text() != `running in tab "claude", agent b7 working` {
		t.Errorf("typed %q, sent %q, result %+v", f.typed, f.agent.sent, r)
	}

	// without a task: the command alone, nothing sent, nothing waited for
	f.typed, f.agent.sent = nil, map[string]string{}
	res, err = agentStart(c, step(map[string]string{"agent": "claude", "task": ""}))
	if r := res.(TabResult); err != nil || len(f.typed) != 1 || f.typed[0] != `'claude'` || len(f.agent.sent) != 0 || r.ID != "" || r.Status != "" {
		t.Errorf("no task: typed %q, sent %q, %+v %v", f.typed, f.agent.sent, res, err)
	}

	// a tab whose terminal isn't found: an error, the tab left as it is
	if _, err := agentStart(c, step(map[string]string{"agent": "claude", "task": "x", "label": "other"})); err == nil ||
		err.Error() != `agent start: no terminal for tab "other"` {
		t.Errorf("no terminal: %v", err)
	}
}

// In a sandboxed worktree the agent runs through container exec; the tab and the agent waited for stay claude.
func TestAgentStartInSandbox(t *testing.T) {
	defer func(p, s time.Duration) { host.StatusPoll, host.ReadySettle = p, s }(host.StatusPoll, host.ReadySettle)
	host.StatusPoll, host.ReadySettle = time.Millisecond, time.Millisecond
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, config := range []string{withSandbox, ""} {
		f := &appFake{agent: agentFake{statuses: []string{"", "idle", "working"}, sent: map[string]string{}}}
		c := repoCtx(t, f, config)
		res, err := agentStart(c, &Step{vals: Values{Named: map[string]string{"agent": "claude", "model": "X", "task": "hi"}}})
		if err != nil {
			t.Fatal(err)
		}
		want, wantDir := "'claude' '--model' 'X'", ""
		if config != "" {
			want, wantDir = inBox(c)+want, sandbox.ClaudeDir(core.SandboxName(c.Main, c.Worktree))
		}
		r := res.(TabResult)
		if len(f.typed) != 1 || f.typed[0] != want || r.Tab != "claude" || f.agent.sent["b7"] != "hi" {
			t.Errorf("%q: typed %q, sent %q, result %+v; want %q", config, f.typed, f.agent.sent, r, want)
		}
		if r.ClaudeDir != wantDir {
			t.Errorf("%q: claude dir %q, want %q", config, r.ClaudeDir, wantDir)
		}
		if b, _ := json.Marshal(r); strings.Contains(string(b), `"claude_dir"`) != (config != "") {
			t.Errorf("%q: JSON %s", config, b)
		}
	}
}

// idFake is an app whose RunInTabID says the terminal the command went to.
type idFake struct{ appFake }

func (f *idFake) Terminals() host.Terminals { return f }
func (f *idFake) RunInTabID(label, dir, command string) (string, error) {
	f.typed = append(f.typed, command)
	return "t9", nil
}

func TestAgentStartSendsToTheTerminalItStartedIn(t *testing.T) {
	defer func(p, s time.Duration) { host.StatusPoll, host.ReadySettle = p, s }(host.StatusPoll, host.ReadySettle)
	host.StatusPoll, host.ReadySettle = time.Millisecond, time.Millisecond
	f := &idFake{appFake{agent: agentFake{statuses: []string{"idle", "working"}, sent: map[string]string{}}}}
	c := ctx(t)
	c.Host = f
	res, err := agentStart(c, &Step{vals: Values{Named: map[string]string{"agent": "codex", "task": "say hi", "label": "x"}}})
	if r, _ := res.(TabResult); err != nil || f.agent.sent["t9"] != "say hi" || r.ID != "t9" || r.Status != "working" {
		t.Errorf("sent %q, %+v %v", f.agent.sent, res, err)
	}
}
