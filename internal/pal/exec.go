package pal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/run"
	"golang.org/x/sys/unix"
)

// Ctx is where a command runs: Rex (nil outside it), the directory it was started from and its worktree.
type Ctx struct {
	Host     host.App
	Dir      string // where pal was started (-C)
	Worktree string // the top of Dir's worktree, or Dir outside a repository
	Main     string // the main checkout of Dir's repository, or Dir
	Repo     bool   // Dir is in a git repository
	// ConfigFile is the project's .pal/config.toml (the worktree's own when git does not track it, else the main
	// checkout's); "" without one.
	ConfigFile string
	// Interactive: a person at this terminal, so shell steps attach to it. Otherwise (an agent, --json) nothing
	// reads stdin.
	Interactive bool
	// Capture keeps each step's stdout in its report instead of printing it (--json).
	Capture  bool
	Out, Err io.Writer
	// Vars are the context variables: DIR, WORKTREE, MAIN, BRANCH, PORT, ISSUES_REPO; PR is added when a
	// command's steps use it (it asks GitHub).
	Vars map[string]string
	// Progress reports what a running step is doing; may be nil.
	Progress func(string)

	config    core.Config // ConfigFile, read once
	configErr error
	has       map[string]bool // requirements checked so far (see unmet)
	warned    bool            // warnIgnored wrote its warnings
	command   *Command        // the command Run runs, for a step's usage error
}

// NewCtx is the context for dir in Rex h (nil outside Rex). It asks git where dir is and reads the project's config once; the rest
// of pal takes both from here.
func NewCtx(h host.App, dir string) *Ctx {
	c := &Ctx{Host: h, Dir: dir, Out: os.Stdout, Err: os.Stderr}
	c.Worktree, c.Main, c.Repo = core.Locate(dir)
	c.Vars = map[string]string{"DIR": c.Dir, "WORKTREE": c.Worktree, "MAIN": c.Main}
	c.ConfigFile = core.ConfigFile(c.Worktree, c.Main)
	c.config, c.configErr = core.ReadConfig(c.ConfigFile)
	if c.config.IssuesRepo != "" {
		c.Vars["ISSUES_REPO"] = c.config.IssuesRepo
	}
	if c.Repo {
		c.Vars["BRANCH"], _ = core.Run(c.Worktree, "git", "branch", "--show-current")
	}
	for _, cfg := range run.From(c.config) {
		if p := run.PortIn(cfg, c.Worktree); p > 0 {
			c.Vars["PORT"] = strconv.Itoa(p) // the worktree's dev server port: its first run configuration's
			break
		}
	}
	return c
}

// runs are the worktree's run configurations.
func (c *Ctx) runs() ([]run.Config, error) { return run.From(c.config), c.configErr }

// warnIgnored writes the warnings about tables of the project's config that pal no longer reads (see
// core.IgnoredTables) to Err, once per pal run: for a step that would have used them.
func (c *Ctx) warnIgnored() {
	if c.warned {
		return
	}
	c.warned = true
	for _, w := range core.IgnoredTables(c.ConfigFile) {
		fmt.Fprintln(c.Err, "warning: "+w)
	}
}

func (c *Ctx) progress(msg string) {
	if c.Progress != nil {
		c.Progress(msg)
	}
}

// Primitive is a built-in step. Its Args are read like a command's (see bindArgs); Raw ones (sh, set) get the rest
// of the step unsplit and unexpanded instead: the shell expands it, with the variables in its environment.
type Primitive struct {
	Name        string
	Description string
	Args        []Arg
	Raw         bool
	// Shows: its result or output is something to read (a listing, a report, logs), so a popup stays open on it.
	Shows bool
	// Reads: it only finds out and reports, changing nothing, so the prompt can run it and stay open.
	Reads bool
	// Rex: it acts in Rex (spaces, tabs, terminals) and fails outside it.
	Rex bool
	Run func(c *Ctx, s *Step) (any, error)
	// Preview is what Run would do, found out without doing it (--dry-run); nil when the step's line says it all.
	Preview func(c *Ctx, s *Step) (any, error)
}

// Usage is the step's synopsis: space.remove [<worktree>] [--force].
func (p Primitive) Usage() string { return usageOf(p.Name, p.Args) }

func (p Primitive) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Name        string `json:"name"`
		Usage       string `json:"usage"`
		Description string `json:"description"`
		Args        []Arg  `json:"args,omitempty"`
	}{p.Name, p.Usage(), p.Description, p.Args})
}

// Step is one step being run: its arguments by name, or for a raw primitive the text after its name.
type Step struct {
	Raw        string
	Vars       map[string]string // set may add to them for the steps after it
	Positional []string          // the command's positional arguments, an sh step's $1, $2…
	vals       Values
}

// Str is the step's argument name, "" when it has none.
func (s *Step) Str(name string) string { return s.vals.Named[name] }

// List is the values of a repeatable argument (Arg.Repeat), in the order given; nil when it has none.
func (s *Step) List(name string) []string {
	var out []string
	for _, v := range strings.Split(s.Str(name), "\n") {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// Bool reports whether the switch name is on.
func (s *Step) Bool(name string) bool { return s.vals.Named[name] == "true" }

// Int is the argument name as a whole number of at least min.
func (s *Step) Int(name string, min int) (int, error) {
	n, err := strconv.Atoi(s.Str(name))
	if err != nil || n < min {
		return 0, fmt.Errorf("--%s %q: a whole number, %d or more", strings.ReplaceAll(name, "_", "-"), s.Str(name), min)
	}
	return n, nil
}

// Seconds is the argument name, a number of seconds, as a duration.
func (s *Step) Seconds(name string) (time.Duration, error) {
	n, err := s.Int(name, 1)
	return time.Duration(n) * time.Second, err
}

// StepReport is how a step went, also in --json output.
type StepReport struct {
	Step   string `json:"step"`
	OK     bool   `json:"ok"`
	Ms     int64  `json:"ms"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
	Result any    `json:"result,omitempty"`
	Text   string `json:"-"` // the result for a person; "" when there is nothing to add
	Shows  bool   `json:"-"` // something to read (Primitive.Shows)
}

// Reporter follows a command's steps as they run.
type Reporter interface {
	Start(step string)
	Done(r StepReport)
}

// textOf is a result for a person: its Text, or as a fmt.Stringer; "" for a result that says nothing more than that
// the step is done.
func textOf(res any) string {
	switch r := res.(type) {
	case interface{ Text() string }:
		return r.Text()
	case fmt.Stringer:
		return r.String()
	}
	return ""
}

// prepare resolves one step: its primitive, arguments (expanded and read) and how it reads with values filled in.
func prepare(step string, vars map[string]string) (Primitive, *Step, string, error) {
	step = strings.TrimSpace(step)
	name, rest := firstWord(step)
	p, ok := primitives[name]
	if !ok {
		return p, nil, "", fmt.Errorf("unknown step %q (see: pal list --steps)", name)
	}
	s := &Step{Raw: rest, Vars: vars}
	if p.Raw {
		return p, s, step, nil
	}
	words, err := splitStep(rest)
	if err != nil {
		return p, nil, "", fmt.Errorf("%s: %v", step, err)
	}
	shown := []string{name}
	var args []string
	var value []bool // a word written without -- is a value whatever it expands to, e.g. a message "--force it"
	for _, w := range words {
		written := w
		w, err = expandErr(w, vars)
		if err != nil {
			return p, nil, "", err
		}
		args = append(args, w)
		value = append(value, !strings.HasPrefix(written, "--"))
		shown = append(shown, core.QuoteIfNeeded(w))
	}
	if s.vals, err = bindArgs(nil, p.Name, p.Args, args, value, vars); err != nil {
		return p, nil, "", errors.New(err.Error()) // a step's mistake is a failure, not a usage error of the command line
	}
	return p, s, strings.Join(shown, " "), nil
}

// firstWord cuts s at its first whitespace (a space, a tab, a newline of a multi-line step): the word and the rest.
func firstWord(s string) (string, string) {
	s = strings.TrimSpace(s)
	if i := strings.IndexFunc(s, unicode.IsSpace); i >= 0 {
		return s[:i], strings.TrimSpace(s[i:])
	}
	return s, ""
}

// prVar matches a step that uses $PR.
var prVar = regexp.MustCompile(`\$\{?PR\b`)

func stepVars(c *Ctx, cmd *Command, v Values) map[string]string {
	vars := map[string]string{}
	for k, x := range c.Vars {
		vars[k] = x
	}
	if _, ok := vars["PR"]; !ok && c.Repo && prVar.MatchString(strings.Join(cmd.Steps, "\n")) {
		vars["PR"], _ = core.Run(c.Worktree, "gh", "pr", "view", "--json", "number", "-q", ".number")
		c.Vars["PR"] = vars["PR"]
	}
	for k, x := range v.Named {
		vars[k] = x
	}
	for i, x := range v.Positional {
		vars[fmt.Sprint(i+1)] = x
	}
	return vars
}

// planned notes what a step sets for the steps after it, by name: the value is only known when it runs.
func planned(p Primitive, s *Step, vars map[string]string) {
	switch p.Name {
	case "set":
		name, _ := firstWord(s.Raw)
		vars[name] = "$" + name
	case "space.open":
		vars["SPACE"], vars["SPACE_BRANCH"] = "$SPACE", "$SPACE_BRANCH"
	}
}

// Reads reports whether cmd only reads and reports: every step does.
func Reads(cmd *Command) bool {
	for _, st := range cmd.Steps {
		name, _ := firstWord(st)
		if !primitives[name].Reads {
			return false
		}
	}
	return len(cmd.Steps) > 0
}

// Quiet is a copy of c for running a command out of sight: nothing reads the terminal or writes to it, each step's
// output is kept in its report.
func (c *Ctx) Quiet() *Ctx {
	q := *c
	q.Capture, q.Interactive, q.Progress = true, false, nil
	q.Out, q.Err = io.Discard, io.Discard
	q.Vars = map[string]string{}
	for k, v := range c.Vars {
		q.Vars[k] = v
	}
	q.has = nil
	return &q
}

// Plan is the command's steps with its values filled in, without running anything. Raw steps show as written,
// since the shell expands them.
func Plan(c *Ctx, cmd *Command, v Values) ([]string, error) {
	vars := stepVars(c, cmd, v)
	var out []string
	for _, st := range cmd.Steps {
		p, s, shown, err := prepare(st, vars)
		if err != nil {
			return nil, err
		}
		out = append(out, shown)
		planned(p, s, vars)
	}
	return out, nil
}

// DryRun is Plan with each step's preview: what it would do, for the steps that can tell without doing it (which
// worktrees a cleanup would remove). Nothing is changed.
func DryRun(c *Ctx, cmd *Command, v Values) ([]StepReport, error) {
	vars := stepVars(c, cmd, v)
	var out []StepReport
	for _, st := range cmd.Steps {
		p, s, shown, err := prepare(st, vars)
		if err != nil {
			return out, err
		}
		r := StepReport{Step: shown, OK: true}
		if p.Rex && c.Host == nil {
			r.Text = errNotRex.Error()
		} else if p.Preview != nil {
			res, err := p.Preview(c, s)
			r.Result, r.Text, r.Shows = res, textOf(res), true
			if err != nil {
				r.OK, r.Error = false, err.Error()
				return append(out, r), err
			}
		}
		out = append(out, r)
		planned(p, s, vars)
	}
	return out, nil
}

// Run runs the command's steps in order, stopping at the first that fails.
func Run(c *Ctx, cmd *Command, v Values, rep Reporter) ([]StepReport, error) {
	vars := stepVars(c, cmd, v)
	defer func(prev *Command) { c.command = prev }(c.command)
	c.command = cmd
	var reports []StepReport
	for _, st := range cmd.Steps {
		p, s, shown, err := prepare(st, vars)
		if err != nil {
			return reports, err
		}
		s.Positional = v.Positional
		rep.Start(shown)
		out := c.Out
		var buf bytes.Buffer
		if c.Capture {
			c.Out = &buf
		}
		t0 := time.Now()
		var res any
		if p.Rex && c.Host == nil {
			err = errNotRex
		} else {
			res, err = p.Run(c, s)
		}
		c.Out = out
		r := StepReport{Step: shown, OK: err == nil, Ms: time.Since(t0).Milliseconds(), Output: buf.String(), Result: res,
			Text: textOf(res), Shows: p.Shows}
		if err != nil {
			r.Error = err.Error()
		}
		reports = append(reports, r)
		rep.Done(r)
		if err != nil {
			return reports, err
		}
	}
	return reports, nil
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// shell runs script through sh in the worktree, with the step's variables in its environment and the command's
// positional arguments as $1, $2…; capture returns its stdout instead of printing it.
func (c *Ctx) shell(s *Step, script string, capture bool) (string, error) {
	cmd := exec.Command("/bin/sh", append([]string{"-c", script, "pal"}, s.Positional...)...)
	cmd.Dir = c.Worktree
	cmd.Env = append(os.Environ(), "PAL_MAIN="+c.Main)
	for k, v := range s.Vars {
		if identifier.MatchString(k) {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	if c.Interactive {
		cmd.Stdin = os.Stdin
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = c.Out, c.Err
	if capture {
		cmd.Stdout = &out
	}
	err := cmd.Run()
	if c.Interactive {
		reclaimTerminal()
	}
	if err != nil {
		err = fmt.Errorf("%s: %v", firstLine(script), err)
	}
	return strings.TrimRight(out.String(), "\n"), err
}

// reclaimTerminal makes pal the terminal's foreground again. An interactive shell in a step (zsh -ic, for the
// user's environment) hands the terminal to the programs it starts and leaves it with them when it exits; pal's
// reads would then fail, e.g. a popup's "press enter to close" would close at once.
func reclaimTerminal() {
	fd := int(os.Stdin.Fd())
	pgrp := unix.Getpgrp()
	if fg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err != nil || fg == pgrp {
		return
	}
	signal.Ignore(syscall.SIGTTOU) // a background process may only take the terminal while ignoring SIGTTOU
	defer signal.Reset(syscall.SIGTTOU)
	_ = unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, pgrp)
}

func firstLine(s string) string {
	l, _, more := strings.Cut(strings.TrimSpace(s), "\n")
	if more {
		l += " …"
	}
	return l
}
