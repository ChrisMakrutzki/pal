// Package claude finds the Claude Code instances running in Rex and restarts them on a new version,
// resuming their conversations. Claude keeps a record of each running instance in ~/.claude/sessions/<pid>.json (or
// $CLAUDE_CONFIG_DIR/sessions); Rex says which of its terminals runs which pid, and types into it.
package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
)

// Terminals is Rex: what runs in the foreground of its terminals, and typing a line into one.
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
	Role      string    `json:"-"` // the role it was started with, from its command line, or ""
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
		b, err := os.ReadFile(filepath.Join(core.ClaudeDir(), "sessions", fmt.Sprintf("%d.json", fg.PID)))
		if err != nil {
			continue // not claude, or one too old to keep a record
		}
		in := Instance{App: app, Terminal: fg.Terminal}
		if json.Unmarshal(b, &in) != nil || !validSessionID(in.SessionID) || in.PID != fg.PID {
			continue
		}
		in.Role = roleOf(commandLine(in.PID))
		out = append(out, in)
	}
	return out, nil
}

// commandLine is the process's command line as ps prints it (arguments unquoted, joined by spaces), or "" when it
// can't be read; tests replace it.
var commandLine = func(pid int) string {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// rolePromptFile is the end of a role's prompt file name that pal writes: -<8 hex of the body's hash>.md, ending the
// argument.
var rolePromptFile = regexp.MustCompile(`^([^/]+?)-[0-9a-f]{8}\.md(?:\s|$)`)

// roleOf is the role a claude command line was started with: the name of the prompt file pal wrote for it
// (<state>/wtspace/roles/<name>-<hash>.md) given to --append-system-prompt-file, or "" for none or another file. ps
// joins the arguments with spaces unquoted, so the path is matched by its known folder and end, not split on spaces.
func roleOf(cmd string) string {
	prefix := "--append-system-prompt-file " + core.StatePath("wtspace", "roles") + string(filepath.Separator)
	for rest := cmd; ; {
		i := strings.Index(rest, prefix)
		if i < 0 {
			return ""
		}
		rest = rest[i+len(prefix):]
		if m := rolePromptFile.FindStringSubmatch(rest); m != nil {
			return m[1]
		}
	}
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

// hasControlByte reports whether s has a byte below 0x20 or 0x7f, which a line editor acts on when typed, even inside
// quotes.
func hasControlByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// Restart ends the instance and starts claude again in its terminal on the same conversation, with the role prompt
// file roleFile unless it is "". It waits up to ten seconds for the old process to exit.
func Restart(in Instance, roleFile string) error {
	line := restartLine(in, roleFile)
	if err := syscall.Kill(in.PID, syscall.SIGTERM); err != nil {
		return fmt.Errorf("stop claude %d: %v", in.PID, err)
	}
	for i := 0; ; i++ {
		if syscall.Kill(in.PID, 0) != nil {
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

// restartLine is the line that starts the instance again: claude, resuming the conversation when it was saved, and
// given the role prompt file roleFile unless it is "".
func restartLine(in Instance, roleFile string) string {
	var args []string
	if hasTranscript(in.SessionID) { // a conversation without messages has nothing to resume
		args = []string{"--resume", in.SessionID}
	}
	flags, _ := host.AgentFlags("claude", "", nil, roleFile) // claude takes a role file
	args = append(args, flags...)
	if len(args) == 0 {
		return "claude"
	}
	return "claude " + core.ShellJoin(args) // claude bare, so the user's alias for it still applies
}

// hasTranscript reports whether the conversation was saved: <config dir>/projects/<project>/<id>.jsonl.
func hasTranscript(id string) bool {
	m, _ := filepath.Glob(filepath.Join(core.ClaudeDir(), "projects", "*", id+".jsonl"))
	return len(m) > 0
}

// Decide is what a restart does to the instance, given the installed version: action "restart", with reason
// "outdated" (another version) or "forced" (the installed version, restarted only when force is set); "skip", with
// its status as reason, for a busy one that would otherwise be restarted; or "" to leave it alone and not list it.
// Busy instances are never restarted, so no running work is cut off.
func Decide(in Instance, version string, force bool) (action, reason string) {
	switch {
	case in.Version == version && !force:
		return "", ""
	case in.Status != "idle":
		return "skip", in.Status
	case in.Version != version:
		return "restart", "outdated"
	default:
		return "restart", "forced"
	}
}

// Report is what RestartIdle did. Each restarted entry ends in why: "(outdated)" or "(forced)", and for one started
// with a role "; role <name>" or "; role <name> dropped: <why>" inside the parentheses.
type Report struct {
	Version   string
	Forced    bool // run with force: every idle instance was restarted
	Restarted []string
	Skipped   []string // busy, with why
	Failed    []string
}

func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "claude %s installed", r.Version)
	if len(r.Restarted)+len(r.Skipped)+len(r.Failed) == 0 {
		if r.Forced {
			b.WriteString("; no claude running here")
		} else {
			b.WriteString("; every claude running here is on it")
		}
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

// Seams for tests: the installed version and restarting an instance.
var (
	installedVersion = InstalledVersion
	restart          = Restart
)

// RestartIdle restarts the app's idle instances that run another version than the installed one, and with force
// every idle one, as Decide says. Busy ones are left alone, so no running work is cut off. An instance started with a
// role is restarted with the prompt file roleFile gives for the role's name and its cwd, read again as the role is
// now; when that fails it is restarted without its role, and its entry says why.
func RestartIdle(app Terminals, force bool, roleFile func(name, cwd string) (string, error)) (Report, error) {
	version, err := installedVersion()
	if err != nil {
		return Report{}, err
	}
	ins, err := Find(app)
	if err != nil {
		return Report{}, err
	}
	r := Report{Version: version, Forced: force}
	for _, in := range ins {
		switch action, reason := Decide(in, version, force); action {
		case "skip":
			r.Skipped = append(r.Skipped, in.Label()+" ("+reason+")")
		case "restart":
			file, note := "", ""
			if in.Role != "" {
				var err error
				if file, err = roleFile(in.Role, in.Cwd); err == nil && hasControlByte(file) {
					err = fmt.Errorf("its prompt file's path %q has a control byte", file)
				}
				if err != nil {
					file, note = "", "; role "+in.Role+" dropped: "+err.Error()
				} else {
					note = "; role " + in.Role
				}
			}
			if err := restart(in, file); err != nil {
				r.Failed = append(r.Failed, in.Label()+": "+err.Error())
			} else {
				r.Restarted = append(r.Restarted, in.Label()+" ("+reason+note+")")
			}
		}
	}
	return r, nil
}
