// Package claude finds the Claude Code instances running in a terminal app and restarts them on a new version,
// resuming their conversations. Claude keeps a record of each running instance in ~/.claude/sessions/<pid>.json (or
// $CLAUDE_CONFIG_DIR/sessions); the terminal apps say which of their terminals runs which pid, and type into it. A
// claude in one of pal's sandboxes runs behind container exec and keeps its record in the sandbox's Claude config dir
// (see sandbox.ExecOf).
package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// Terminals is one terminal app: what runs in the foreground of its terminals, and typing a line into one.
type Terminals = host.Programs

// Foreground is a program in the foreground of a terminal.
type Foreground = host.Foreground

// Instance is a running claude in a terminal.
type Instance struct {
	App       Terminals `json:"-"`
	Terminal  string    `json:"-"`
	PID       int       `json:"pid"`
	SessionID string    `json:"sessionId"`
	Status    string    `json:"status"` // "idle" when it waits for input
	Version   string    `json:"version"`
	Cwd       string    `json:"cwd"`
	Name      string    `json:"name"`
	Container string    `json:"container,omitempty"` // the sandbox it runs in, "" on the host; PID is then the VM's
}

// Label names the instance in reports.
func (in Instance) Label() string {
	if in.Name != "" {
		return in.App.Name() + ": " + in.Name
	}
	return in.App.Name() + ": " + in.Cwd
}

// InstalledVersion is the version `claude` starts now, such as 2.1.323.
func InstalledVersion() (string, error) {
	out, err := exec.Command("claude", "--version").Output()
	if err != nil {
		return "", fmt.Errorf("claude --version: %v", err)
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return "", fmt.Errorf("claude --version: no output")
	}
	return f[0], nil
}

// Find lists the claude instances in the foreground of the app's terminals.
func Find(app Terminals) ([]Instance, error) {
	fgs, err := app.Foregrounds()
	if err != nil {
		return nil, fmt.Errorf("%s: %v", app.Name(), err)
	}
	var out []Instance
	for _, fg := range fgs {
		in := Instance{App: app, Terminal: fg.Terminal}
		container := ""
		b, err := os.ReadFile(filepath.Join(core.ClaudeDir(), "sessions", fmt.Sprintf("%d.json", fg.PID)))
		if err != nil { // not claude on the host, or one too old to keep a record; maybe one in a sandbox
			e, ok := sandbox.ExecOf(fg.PID)
			if !ok || e.Record == "" {
				continue
			}
			if b, err = sandbox.ReadRecord(e.Record); err != nil {
				continue
			}
			container = e.Container
		}
		if json.Unmarshal(b, &in) != nil || !validSessionID(in.SessionID) || container == "" && in.PID != fg.PID {
			continue
		}
		in.Container = container // after decoding: a sandbox's record is written in its container, and may name one
		out = append(out, in)
	}
	return out, nil
}

// validSessionID reports whether id is non-empty and only ASCII letters, digits and '-' (a UUID's character set).
// The id is typed into the terminal as keystrokes by restartLine/TypeLine, where a line editor acts on control bytes
// even inside quotes, and is used in hasTranscript's glob and path.
func validSessionID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Restart ends the instance and starts claude again in its terminal on the same conversation. It waits up to ten
// seconds for the old process to exit. A claude in a sandbox is signalled through container exec, never on the host,
// and started again through it.
func Restart(in Instance) error {
	line, err := restartLine(in) // first: one that can't be restarted isn't stopped
	if err != nil {
		return err
	}
	if err := signal(in, "TERM"); err != nil {
		return fmt.Errorf("stop claude %d: %v", in.PID, err)
	}
	for i := 0; ; i++ {
		if signal(in, "0") != nil {
			break
		}
		if i == 40 {
			return fmt.Errorf("claude %d did not exit", in.PID)
		}
		time.Sleep(250 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond) // let the shell print its prompt
	return in.App.TypeLine(in.Terminal, line)
}

// signal sends sig (TERM or 0) to the instance: in its container when it runs in one, else on the host.
func signal(in Instance, sig string) error {
	if in.Container != "" {
		return sandbox.Signal(in.Container, in.PID, sig)
	}
	if sig == "TERM" {
		return syscall.Kill(in.PID, syscall.SIGTERM)
	}
	return syscall.Kill(in.PID, 0)
}

// restartLine is the line that starts the instance again: claude, resuming the conversation when it was saved, and for
// one in a sandbox, wrapped in container exec for the worktree of its sandbox's record (see core.GitRecord), or for a
// space on a main checkout the checkout of its record (core.CheckoutRecordPath), which its cwd must lie in. The cwd
// comes from the container's session record, so no git runs there to find the worktree; a sandbox without a record
// (one opened before records) is refused.
func restartLine(in Instance) (string, error) {
	argv := []string{"claude"}
	if hasTranscript(in) { // a conversation without messages has nothing to resume
		argv = append(argv, "--resume", in.SessionID)
	}
	if in.Container == "" {
		if len(argv) == 1 {
			return argv[0], nil
		}
		return argv[0] + " " + core.ShellJoin(argv[1:]), nil // claude bare, so the user's alias for it still applies
	}
	rec, err := core.ReadGitRecord(in.Container)
	if err != nil {
		return "", fmt.Errorf("claude %d in %s: %w", in.PID, in.Container, err)
	}
	var main, worktree string
	if rec != nil {
		main, worktree = rec.Main, rec.Worktree
	} else {
		if main, err = core.ReadCheckoutRecord(in.Container); err != nil {
			return "", fmt.Errorf("claude %d in %s: %w", in.PID, in.Container, err)
		}
		if main == "" {
			return "", fmt.Errorf("claude %d in %s: its sandbox has no record of its worktree (%s or %s): reopen the space",
				in.PID, in.Container, core.GitRecordPath(in.Container), core.CheckoutRecordPath(in.Container))
		}
		worktree = main
	}
	if !core.Within(in.Cwd, worktree) {
		return "", fmt.Errorf("claude %d in %s: %s is no worktree of that sandbox", in.PID, in.Container, in.Cwd)
	}
	words, err := core.SandboxExec(main, worktree, argv, true)
	if err != nil {
		return "", err
	}
	if len(words) == len(argv) {
		return "", fmt.Errorf("claude %d in %s: %s has no [sandbox]", in.PID, in.Container, worktree)
	}
	return core.ShellJoin(words), nil
}

// hasTranscript reports whether the instance's conversation was saved: <config dir>/projects/<project>/<id>.jsonl,
// in the host's Claude config dir or its sandbox's.
func hasTranscript(in Instance) bool {
	dir := core.ClaudeDir()
	if in.Container != "" {
		dir = sandbox.ClaudeDir(in.Container)
	}
	m, _ := filepath.Glob(filepath.Join(dir, "projects", "*", in.SessionID+".jsonl"))
	return len(m) > 0
}

// Targets are the versions instances should run: the host's installed claude, and for one in a sandbox the claude
// installed in its container, asked once per container.
type Targets struct {
	Host  string
	boxes map[string]target
}

type target struct {
	version string
	err     error
}

// installed is InstalledVersion; a variable so tests needn't have claude.
var installed = InstalledVersion

// NewTargets asks the host's installed version.
func NewTargets() (*Targets, error) {
	v, err := installed()
	if err != nil {
		return nil, err
	}
	return &Targets{Host: v, boxes: map[string]target{}}, nil
}

// For is the version in should run; an error when its container's claude can't be asked.
func (t *Targets) For(in Instance) (string, error) {
	if in.Container == "" {
		return t.Host, nil
	}
	tg, ok := t.boxes[in.Container]
	if !ok {
		tg.version, tg.err = sandbox.ClaudeVersion(in.Container)
		t.boxes[in.Container] = tg
	}
	return tg.version, tg.err
}

// Report is what RestartOutdated did.
type Report struct {
	Version   string
	Restarted []string
	Skipped   []string // busy, with why
	Failed    []string
}

func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "claude %s installed", r.Version)
	if len(r.Restarted)+len(r.Skipped)+len(r.Failed) == 0 {
		b.WriteString("; every claude running here is on it")
	}
	for _, s := range r.Restarted {
		b.WriteString("\n  restarted " + s)
	}
	for _, s := range r.Skipped {
		b.WriteString("\n  skipped " + s)
	}
	for _, s := range r.Failed {
		b.WriteString("\n  failed " + s)
	}
	return b.String()
}

// RestartOutdated restarts the app's idle instances that run another version than the installed one (for one in a
// sandbox, its container's). Busy ones are left alone, so no running work is cut off.
func RestartOutdated(app Terminals) (Report, error) {
	targets, err := NewTargets()
	if err != nil {
		return Report{}, err
	}
	ins, err := Find(app)
	if err != nil {
		return Report{}, err
	}
	r := Report{Version: targets.Host}
	for _, in := range ins {
		version, err := targets.For(in)
		switch {
		case err != nil:
			r.Failed = append(r.Failed, in.Label()+": "+err.Error())
		case in.Version == version:
		case in.Status != "idle":
			r.Skipped = append(r.Skipped, in.Label()+" ("+in.Status+")")
		default:
			if err := Restart(in); err != nil {
				r.Failed = append(r.Failed, in.Label()+": "+err.Error())
			} else {
				r.Restarted = append(r.Restarted, in.Label())
			}
		}
	}
	return r, nil
}
