// pal is a command prompt for spaces, worktrees, run configurations and project commands, in whatever terminal app
// it runs in or a plain terminal. This is its CLI; the same commands back the prompt. The apps it ships with are the
// adapter packages imported below.
//
//	pal <command…> [args] [flags]   run a command, e.g. pal space new pr:123, pal run start Staging
//	pal list [--steps] [--json]     the commands (or the built-in steps) for this directory
//	pal complete <command…> [args]  the values the next argument can take
//	pal help <command…>             a command's usage, arguments and steps
//	pal                             the prompt (at a terminal)
//
// Flags (anywhere): -C dir, --host app|none|auto[,…], --on machine, --session id, --json, --dry-run, --detach, --help.
// Exit status: 0 done, 1 a step failed, 2 a usage error (unknown command, missing or bad argument).
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	_ "github.com/ChrisMakrutzki/pal/host/herdrapp"
	_ "github.com/ChrisMakrutzki/pal/host/rex"
	"github.com/ChrisMakrutzki/pal/internal/pal"
	"github.com/ChrisMakrutzki/pal/internal/prompt"
	"github.com/ChrisMakrutzki/pal/mascot"
)

// usage is the CLI's help; the hosts --host takes are the registered apps.
func usage() string {
	return strings.ReplaceAll(usageText, "{hosts}", strings.Join(host.Names(), ", "))
}

const usageText = `usage:
  pal <command…> [args] [flags]     run a command (pal list shows them)
  pal list [--steps] [--json]       the commands here, or the built-in steps commands are made of
  pal complete <command…> [args]    the values the next argument can take
  pal help <command…>               a command's usage, arguments and steps (also: <command…> --help)
  pal --version                     pal's version

flags:
  -C dir        the directory to work in (default: the current one)
  --host h      {hosts}, or auto (detected; the default, none in a plain terminal); several,
                comma-separated, are tried in order: auto,<app> is the detected app, else that one
  -h, --help    this, or with a command its usage
  --on m        run the command on machine m (Rex: a rex hosts label; herdr app: an hc machine) with the pal
                there, and print what it prints
  --session id  the app's session whose tabs run configurations use (default: the one pal runs in); an app
                without sessions refuses it
  --json        print the result as JSON; never prompts, captures step output
  --dry-run     print the steps the command would run and, where it can tell, what they would do; change nothing
  --detach      without an app, start run configurations in the background (default when not at a terminal)
  --popup       for a key binding's popup, which closes when pal exits: keep errors and listings on screen
  --prefill s   open the prompt with s already typed, e.g. "space new " or "go "

With no command at a terminal, pal opens the prompt.`

func main() {
	os.Exit(dispatch(os.Args[1:]))
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func dispatch(args []string) int {
	g, args, err := pal.SplitGlobals(args)
	if err != nil {
		return fail(g, err)
	}
	if g.On != "" {
		return pause(g, on(g, os.Args[1:]))
	}
	return pause(g, run(g, args, true))
}

// on runs pal with words (pal's options among them) on the machine --on names, through the terminal app, and
// passes on what it prints and its exit status.
func on(g pal.Globals, words []string) int {
	h, err := host.DetectOrNone(g.Host, host.Options{Session: g.Session})
	if err != nil {
		return fail(g, &pal.UsageError{Msg: err.Error()})
	}
	r, err := host.RunOn(h, g.On, append([]string{"pal"}, pal.Forward(words)...))
	if err != nil {
		return fail(g, err)
	}
	os.Stdout.Write(r.Stdout)
	os.Stderr.Write(r.Stderr)
	if r.Code == 127 && len(r.Stdout) == 0 {
		fmt.Fprintf(os.Stderr, "pal: is pal installed on %s, on its login shell's PATH?\n", g.On)
	}
	return r.Code
}

// run does what args say with the options g: pal's own subcommands, a command, or with none (and mayPrompt) the
// prompt, whose line is then run the same way, its own options laid over g.
func run(g pal.Globals, args []string, mayPrompt bool) int {
	if g.Help && len(args) == 0 {
		if fancy(g) {
			fmt.Println(mascot.Body(mascot.Idle) + "\n")
		}
		fmt.Println(usage())
		return 0
	}
	if len(args) == 1 && args[0] == "--version" {
		return printVersion(g)
	}
	h, err := host.DetectOrNone(g.Host, host.Options{Session: g.Session})
	if err != nil {
		return fail(g, &pal.UsageError{Msg: err.Error()})
	}
	if g.Dir == "" {
		g.Dir, _ = os.Getwd()
	}
	g.Dir = core.ExpandHome(g.Dir) // typed at the prompt, no shell has read it
	c := pal.NewCtx(h, g.Dir)
	c.Capture = g.JSON
	c.Interactive = !g.JSON && !g.Detach && isTerminal(os.Stdin) && isTerminal(os.Stdout)
	reg := pal.Load(c)

	if len(args) == 0 {
		if !mayPrompt || !c.Interactive {
			fmt.Fprintln(os.Stderr, usage())
			return 2
		}
		line, err := prompt.Run(c, reg, g.Prefill)
		if err != nil {
			return fail(g, err)
		}
		if line == "" {
			return 0
		}
		words, err := pal.Split(line)
		if err != nil {
			return fail(g, err)
		}
		fmt.Fprintln(os.Stderr, "› "+line)
		typed, rest, err := pal.SplitGlobals(words) // the line takes pal's options too: --dry-run, --json, -C …
		if err != nil {
			return fail(g, err)
		}
		if typed.On != "" {
			return on(g.Over(typed), words)
		}
		return run(g.Over(typed), rest, false)
	}
	if g.Help { // pal space new --help
		keep = true
		return help(g, reg, args)
	}
	switch args[0] { // pal's own, which no command can be named after (see pal.Reserved)
	case "list":
		keep = true // a listing
		return list(g, reg, args[1:])
	case "complete":
		keep = true
		return complete(g, c, reg, args[1:])
	case "help":
		keep = true
		return help(g, reg, args[1:])
	}
	return runCommand(g, c, reg, args)
}

// keep is set when a step showed something to read (a listing, a report), so a popup waits before closing.
var keep bool

// pause waits for enter in a popup after a failure or something to read; it returns code.
func pause(g pal.Globals, code int) int {
	if g.Popup && (code != 0 || keep) {
		fmt.Fprint(os.Stderr, "\npress enter to close")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	return code
}

func runCommand(g pal.Globals, c *pal.Ctx, reg *pal.Registry, args []string) int {
	cmd, rest, err := reg.Match(args)
	if err != nil {
		return fail(g, err)
	}
	v, err := cmd.Bind(rest, c.Vars)
	if err != nil {
		return failWithCandidates(g, c, err)
	}
	if g.DryRun {
		return dryRun(g, c, cmd, v)
	}
	var rep pal.Reporter = quiet{}
	if !g.JSON {
		rep = human{steps: len(cmd.Steps), fancy: c.Interactive}
		c.Progress = func(s string) { fmt.Fprintln(os.Stderr, "  ·", s) }
	}
	reports, err := pal.Run(c, cmd, v, rep)
	cd := c.CD
	if cd != "" {
		if f := os.Getenv("PAL_CD_FILE"); f != "" {
			_ = os.WriteFile(f, []byte(cd), 0o644)
		} else if !g.JSON {
			fmt.Fprintln(os.Stderr, "→ cd", core.ShellQuote(cd))
		}
	}
	if g.JSON {
		out := map[string]any{"ok": err == nil, "command": cmd.Name, "steps": reports}
		if n := len(reports); n > 0 && reports[n-1].Result != nil {
			out["result"] = reports[n-1].Result // the last step's, which is the command's
		}
		if cd != "" {
			out["cd"] = cd
		}
		if err != nil {
			out["error"] = err.Error()
		}
		emit(out)
	}
	if err != nil {
		if !g.JSON && len(reports) == 0 { // failed before any step ran, so no ✗ line said why
			fmt.Fprintln(os.Stderr, "pal:", err)
		}
		return 1
	}
	return 0
}

// dryRun prints the steps the command would run, and for those that can tell without doing it, what they would do
// (which worktrees a cleanup would remove). Nothing is changed.
func dryRun(g pal.Globals, c *pal.Ctx, cmd *pal.Command, v pal.Values) int {
	if !g.JSON {
		c.Progress = func(s string) { fmt.Fprintln(os.Stderr, "  ·", s) }
	}
	reports, err := pal.DryRun(c, cmd, v)
	if g.JSON {
		steps := []string{}
		out := map[string]any{"ok": err == nil, "command": cmd.Name, "dry_run": true}
		for _, r := range reports {
			steps = append(steps, r.Step)
			if r.Result != nil {
				out["result"] = r.Result
			}
		}
		out["steps"] = steps
		if err != nil {
			out["error"] = err.Error()
		}
		emit(out)
	} else {
		keep = true
		for _, r := range reports {
			fmt.Println("▸", r.Step)
			if r.Text != "" {
				fmt.Println(r.Text)
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "pal:", err)
		}
	}
	if err != nil {
		return 1
	}
	return 0
}

// fail reports err: 2 for a usage error, 1 otherwise.
func fail(g pal.Globals, err error) int {
	code := 1
	var ue *pal.UsageError
	if errors.As(err, &ue) {
		code = 2
	}
	if g.JSON {
		emit(map[string]any{"ok": false, "error": err.Error()})
	} else {
		fmt.Fprintln(os.Stderr, "pal:", err)
	}
	return code
}

// failWithCandidates is fail, listing the values a missing argument can take.
func failWithCandidates(g pal.Globals, c *pal.Ctx, err error) int {
	var ue *pal.UsageError
	if !errors.As(err, &ue) || ue.Missing == nil || !ue.Missing.HasCandidates() {
		return fail(g, err)
	}
	cands, cerr := pal.Complete(c, *ue.Missing)
	if g.JSON {
		out := map[string]any{"ok": false, "error": err.Error(), "missing": ue.Missing.Name, "candidates": cands}
		if cerr != nil {
			out["candidates_error"] = cerr.Error()
		}
		emit(out)
		return 2
	}
	fmt.Fprintln(os.Stderr, "pal:", err)
	if len(cands) > 0 {
		fmt.Fprintf(os.Stderr, "\n%s can be:\n", ue.Missing.Name)
		w := tabwriter.NewWriter(os.Stderr, 0, 4, 2, ' ', 0)
		for i, cd := range cands {
			if i == 30 {
				fmt.Fprintf(w, "  … %d more (pal complete %s)\n", len(cands)-30, ue.Command.Name)
				break
			}
			fmt.Fprintf(w, "  %s\t%s\t%s\n", cd.Value, shown(cd), cd.Detail)
		}
		w.Flush()
	}
	return 2
}

func emit(v any) int {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
	return 0
}

func list(g pal.Globals, reg *pal.Registry, args []string) int {
	for _, w := range reg.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if len(args) > 1 || len(args) == 1 && args[0] != "--steps" {
		return fail(g, &pal.UsageError{Msg: "usage: pal list [--steps] [--json] (a group's commands: pal help <word>)"})
	}
	if len(args) == 1 {
		ps := pal.Primitives()
		if g.JSON {
			return emit(map[string]any{"ok": true, "steps": ps})
		}
		var rows [][2]string
		for _, p := range ps {
			rows = append(rows, [2]string{p.Usage(), p.Description})
		}
		printRows(rows)
		return 0
	}
	printCommands(g, reg.All())
	return 0
}

// printCommands lists commands with what they do; as JSON each with its usage.
func printCommands(g pal.Globals, cmds []pal.Command) {
	if g.JSON {
		type entry struct {
			pal.Command
			Usage string `json:"usage"`
		}
		out := []entry{}
		for _, c := range cmds {
			out = append(out, entry{c, c.Usage()})
		}
		emit(map[string]any{"ok": true, "commands": out})
		return
	}
	var rows [][2]string
	for _, c := range cmds {
		rows = append(rows, [2]string{c.Usage(), c.Description})
	}
	printRows(rows)
}

// usageColumn is how wide the usage column of a listing gets: a longer usage has its description on the next line,
// so one long synopsis doesn't push every description off the screen.
const usageColumn = 44

func printRows(rows [][2]string) {
	width := 0
	for _, r := range rows {
		if n := len([]rune(r[0])); n <= usageColumn {
			width = max(width, n)
		}
	}
	for _, r := range rows {
		if len([]rune(r[0])) > usageColumn {
			fmt.Printf("%s\n%*s  %s\n", r[0], width, "", r[1])
			continue
		}
		fmt.Printf("%-*s  %s\n", width, r[0], r[1])
	}
}

func complete(g pal.Globals, c *pal.Ctx, reg *pal.Registry, args []string) int {
	if i := slices.Index(args, "--zsh"); i >= 0 {
		return completeZsh(c, reg, slices.Delete(slices.Clone(args), i, i+1))
	}
	cmd, rest, err := reg.Match(args)
	if err != nil {
		// not a whole command yet: offer the words that continue it
		var cands []pal.Candidate
		for _, w := range reg.Next(args) {
			cands = append(cands, pal.Candidate{Value: w})
		}
		if len(cands) == 0 {
			return fail(g, err)
		}
		return printCandidates(g, "command", cands)
	}
	a, _ := pal.NextArg(cmd, rest)
	if a == nil {
		return printCandidates(g, "", nil)
	}
	cands, err := pal.Complete(c, *a)
	if err != nil {
		return fail(g, err)
	}
	return printCandidates(g, a.Name, cands)
}

// completeZsh prints what can follow args as zsh's _describe takes it, "value:description" (a colon in the value
// escaped): the words that continue a command name, else the next argument's values and the command's options.
func completeZsh(c *pal.Ctx, reg *pal.Registry, args []string) int {
	line := func(value, desc string) {
		fmt.Printf("%s:%s\n", strings.ReplaceAll(value, ":", `\:`), strings.ReplaceAll(desc, "\n", " "))
	}
	cmd, rest, err := reg.Match(args)
	if err != nil {
		for _, w := range reg.Next(args) {
			desc := ""
			if m, _, err := reg.Match(append(slices.Clone(args), w)); err == nil {
				desc = m.Description
			}
			line(w, desc)
		}
		return 0
	}
	a, flagValue := pal.NextArg(cmd, rest)
	if a != nil && pal.Browses(*a, "/") {
		fmt.Println("@dirs") // _pal completes folders itself
	}
	if a != nil {
		if cands, err := pal.Complete(c, *a); err == nil {
			for _, cd := range cands {
				line(cd.Value, strings.TrimSpace(shown(cd)+"  "+cd.Detail))
			}
		}
	}
	if !flagValue {
		set := map[string]bool{}
		for _, w := range rest {
			n, _, _ := strings.Cut(w, "=")
			set[n] = true
		}
		for _, f := range cmd.Args {
			if f.Flag && (!set[f.FlagName()] || f.Repeat) {
				line(f.FlagName(), f.Description)
			}
		}
	}
	return 0
}

// shown is a candidate's name beside its value: its label (a place's "space / tab"), else its title.
func shown(c pal.Candidate) string {
	if c.Label != "" {
		return c.Label
	}
	return c.Title
}

func printCandidates(g pal.Globals, arg string, cands []pal.Candidate) int {
	if g.JSON {
		if cands == nil {
			cands = []pal.Candidate{}
		}
		return emit(map[string]any{"ok": true, "arg": arg, "candidates": cands})
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	for _, c := range cands {
		fmt.Fprintf(w, "%s\t%s\t%s\n", c.Value, shown(c), c.Detail)
	}
	w.Flush()
	return 0
}

// help is a command's usage, arguments and steps; for words that only start command names (pal help space), the
// commands they start.
func help(g pal.Globals, reg *pal.Registry, args []string) int {
	if len(args) == 0 {
		if fancy(g) {
			fmt.Println(mascot.Body(mascot.Idle) + "\n")
		}
		fmt.Println(usage())
		return 0
	}
	cmd, _, err := reg.Match(args)
	if err != nil {
		var group []pal.Command
		for _, c := range reg.All() {
			if w := strings.Fields(c.Name); len(w) > len(args) && slices.Equal(w[:len(args)], args) {
				group = append(group, c)
			}
		}
		if len(group) == 0 {
			return fail(g, err)
		}
		printCommands(g, group)
		return 0
	}
	if g.JSON {
		return emit(map[string]any{"ok": true, "command": cmd, "usage": cmd.Usage()})
	}
	fmt.Printf("%s\n\n%s\n", cmd.Usage(), cmd.Description)
	if len(cmd.Args) > 0 {
		fmt.Println("\narguments:")
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		for _, a := range cmd.Args {
			name, d := "<"+a.Name+">", a.Description
			if a.Flag {
				name = a.FlagName()
			}
			if a.Default != "" {
				d += " (default " + a.Default + ")"
			}
			fmt.Fprintf(w, "  %s\t%s\n", name, d)
		}
		w.Flush()
	}
	fmt.Println("\nsteps:")
	for _, s := range cmd.Steps {
		fmt.Println("  " + s)
	}
	return 0
}

type quiet struct{}

func (quiet) Start(string)        {}
func (quiet) Done(pal.StepReport) {}

// human reports steps on stderr and their results on stdout. fancy: a person at a terminal reads them, so a skill
// install ends with the mascot saying how it went.
type human struct {
	steps int
	fancy bool
}

func (h human) Start(step string) {
	if h.steps > 1 {
		fmt.Fprintln(os.Stderr, "▸", step)
	}
}

func (h human) Done(r pal.StepReport) {
	if !r.OK {
		fmt.Fprintf(os.Stderr, "✗ %s: %s\n", r.Step, r.Error)
		return
	}
	if r.Ms >= 500 {
		fmt.Fprintf(os.Stderr, "✓ %s (%.1fs)\n", r.Step, float64(r.Ms)/1000)
	}
	if si, ok := r.Result.(pal.SkillInstalled); ok && h.fancy && !si.DryRun && si.Linked == "" {
		fmt.Println(mascot.Say(mascot.Happy, r.Text))
	} else if r.Text != "" {
		fmt.Println(r.Text)
	}
	keep = keep || r.Shows // something to read, which a popup would close at once
}

// fancy reports whether a person at a terminal reads stdout, the only reader who sees the mascot.
func fancy(g pal.Globals) bool { return !g.JSON && isTerminal(os.Stdout) }

// pseudoVersion matches the version Go stamps on a build between tags (v0.0.0-20260101120000-abcdef123456): the
// commit says the same in fewer characters.
var pseudoVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+-(.*\.)?\d{14}-[0-9a-f]{12}`)

// version is set at release builds (-ldflags "-X main.version=…"); without it the build info says.
var version string

// palVersion is pal's version: the release's, else the module's (go install …@v1.2.3), else the commit it was built
// from, else dev.
func palVersion() string {
	if version != "" {
		return version
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" && !pseudoVersion.MatchString(v) {
		return v
	}
	rev, dirty := "", false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return "dev"
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += "-dirty"
	}
	return rev
}

// printVersion prints pal's version: beside the mascot for a person at a terminal, else as one line.
func printVersion(g pal.Globals) int {
	v := palVersion()
	switch {
	case g.JSON:
		return emit(map[string]any{"ok": true, "version": v})
	case fancy(g):
		lines := strings.Split(mascot.Body(mascot.Idle), "\n")
		lines[1] += "  pal " + v
		fmt.Println(strings.Join(lines, "\n"))
	default:
		fmt.Println("pal " + v)
	}
	return 0
}
