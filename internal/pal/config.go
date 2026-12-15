package pal

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/ChrisMakrutzki/pal/core"
)

// Commands come from three places, later ones replacing earlier ones of the same name:
//
//	built-in                              Builtins
//	user     ~/.config/pal/commands/*.toml
//	project  .pal/config.toml of the main checkout (or the worktree's own, see core.ConfigFile)
//
// Both files hold [[commands]] tables:
//
//	[[commands]]
//	name = "pr review"                     # one or more words
//	description = "open a PR with claude reviewing it"
//	requires = ["github"]                  # hidden elsewhere: repo, github, run, app
//	confirm = true                         # the prompt asks for a second enter (what it removes or stops)
//	steps = [
//	  "space.open pr:$pr --agent claude --task 'Review PR $pr'",
//	  "sh gh pr view \"$pr\" --web",
//	]
//	[[commands.args]]
//	name = "pr"
//	complete = "pr"                        # see Arg.Complete
//
// and [[keys]] tables, the prompt's keys on a suggested value of one kind (see Action):
//
//	[[keys]]
//	kind = "pr"                            # the rows it is for: an Arg.Complete kind
//	key = "ctrl+g"
//	name = "review"                        # in the footer
//	command = "pr review $id"              # $value is the row's value (pr:12), $id that without its prefix (12)
//
// A step is a built-in step (pal list --steps) whose words may use $arg, ${arg}, $1… and the context variables
// $DIR, $WORKTREE, $MAIN and $HOST; sh and set steps get them in their environment instead.

// globalFlags are pal's own options, taken from anywhere on the command line before --, so no command can use them.
var globalFlags = []string{"--host", "--on", "--session", "--json", "--dry-run", "--detach", "--popup", "--prefill", "--help"}

// Reserved are the first words no command can have: pal's own subcommands.
var Reserved = []string{"list", "complete", "help"}

// Globals are pal's own options, which go anywhere on a command line up to a "--": the CLI's, and the prompt's.
type Globals struct {
	Dir, Host, Session   string
	On                   string // the machine to run the command on, through the terminal app
	JSON, DryRun, Detach bool
	Popup, Help          bool
	Prefill              string // the prompt's line to start with
}

// SplitGlobals takes pal's own options out of args, wherever they are up to a "--", and returns the rest (with
// the "--": it also ends a command's options).
func SplitGlobals(args []string) (Globals, []string, error) {
	g, _, rest, err := GlobalWords(args)
	return g, rest, err
}

// GlobalWords is SplitGlobals that also returns the words it took out (own), as they were written.
func GlobalWords(args []string) (g Globals, own, rest []string, err error) {
	value := func(i *int, name string) (string, error) {
		if v, ok := strings.CutPrefix(args[*i], name+"="); ok {
			return v, nil
		}
		if *i+1 >= len(args) {
			return "", &UsageError{Msg: name + " needs a value"}
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name, _, _ := strings.Cut(a, "=")
		from := i
		switch name {
		case "-C":
			g.Dir, err = value(&i, name)
		case "--host":
			g.Host, err = value(&i, name)
		case "--on":
			g.On, err = value(&i, name)
		case "--session":
			g.Session, err = value(&i, name)
		case "--json":
			g.JSON = true
		case "--dry-run":
			g.DryRun = true
		case "--detach":
			g.Detach = true
		case "--popup":
			g.Popup = true
		case "-h", "--help":
			g.Help = true
		case "--prefill":
			g.Prefill, err = value(&i, name)
		default:
			rest = append(rest, a)
			continue
		}
		if err != nil {
			return g, nil, nil, err
		}
		own = append(own, args[from:i+1]...)
	}
	return g, own, rest, nil
}

// Over is g with the options o sets laid over it: a line typed at the prompt over the command line that opened it.
func (g Globals) Over(o Globals) Globals {
	if o.Dir != "" {
		g.Dir = o.Dir
	}
	if o.Host != "" {
		g.Host = o.Host
	}
	if o.On != "" {
		g.On = o.On
	}
	if o.Session != "" {
		g.Session = o.Session
	}
	g.JSON, g.DryRun, g.Detach, g.Help = g.JSON || o.JSON, g.DryRun || o.DryRun, g.Detach || o.Detach, g.Help || o.Help
	return g
}

// Forward is args for pal on the machine --on names: without --on, which would send them on again, and --popup,
// whose wait for enter is for the popup here.
func Forward(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			return append(out, args[i:]...)
		case a == "--on":
			i++
		case strings.HasPrefix(a, "--on=") || a == "--popup":
		default:
			out = append(out, a)
		}
	}
	return out
}

// UserDir is where the user's command files live.
func UserDir() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "pal", "commands")
}

// readCommands reads the [[commands]] of a TOML file, marking them with source and checking them.
func readCommands(file, source string) ([]Command, []Action, []string) {
	var f struct {
		Commands []Command
		Keys     []Action
	}
	md, err := toml.DecodeFile(file, &f)
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("%s: %v", core.ShortPath(file), err)}
	}
	var out []Command
	var keys []Action
	var warns []string
	for i, k := range f.Keys {
		if err := checkAction(k); err != nil {
			warns = append(warns, fmt.Sprintf("%s: key %d: %v", core.ShortPath(file), i+1, err))
			continue
		}
		keys = append(keys, k)
	}
	if md.IsDefined("actions") {
		warns = append(warns, core.ShortPath(file)+": [[actions]] are no longer read: write each as a [[commands]] table")
	}
	for i, c := range f.Commands {
		c.Source = source
		if err := check(c); err != nil {
			warns = append(warns, fmt.Sprintf("%s: command %d (%s): %v", core.ShortPath(file), i+1, c.Name, err))
			continue
		}
		out = append(out, c)
	}
	return out, keys, warns
}

// check finds what would make c fail before it runs: no name or steps, unknown steps, bad arguments.
func check(c Command) error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("no name")
	}
	if w := strings.Fields(c.Name)[0]; slices.Contains(Reserved, w) {
		return fmt.Errorf("%q is pal's own (pal %s): name it differently", w, w)
	}
	if len(c.Steps) == 0 {
		return fmt.Errorf("no steps")
	}
	for _, st := range c.Steps {
		name, rest := firstWord(st)
		p, ok := primitives[name]
		if !ok {
			return fmt.Errorf("unknown step %q (see: pal list --steps)", name)
		}
		if p.Raw {
			continue
		}
		words, err := splitStep(rest)
		if err != nil {
			return fmt.Errorf("step %q: %v", firstLine(st), err)
		}
		for _, w := range words { // an option the step doesn't have would only fail when it runs
			name, _, _ := strings.Cut(w, "=")
			if strings.HasPrefix(name, "--") && name != "--" && !slices.ContainsFunc(p.Args, func(a Arg) bool { return a.Flag && a.FlagName() == name }) {
				return fmt.Errorf("step %q: %s has no option %s (usage: %s)", firstLine(st), p.Name, name, p.Usage())
			}
		}
	}
	for _, r := range c.Requires {
		if _, ok := requirements[r]; !ok {
			return fmt.Errorf("unknown requirement %q (repo, github, run, app)", r)
		}
	}
	seen := map[string]bool{}
	optional := false
	for i, a := range c.Args {
		switch {
		case !identifier.MatchString(a.Name):
			return fmt.Errorf("argument name %q: use letters, digits and _", a.Name)
		case a.Flag && slices.Contains(globalFlags, a.FlagName()):
			return fmt.Errorf("option %s is pal's own; name it differently", a.FlagName())
		case seen[a.Name]:
			return fmt.Errorf("argument %q twice", a.Name)
		case a.Complete != "" && !slices.Contains(kindNames(), a.Complete):
			return fmt.Errorf("argument %q: unknown complete %q (%s)", a.Name, a.Complete, strings.Join(kindNames(), ", "))
		case a.Complete == "enum" && len(a.Options) == 0 && a.OptionsCommand == "":
			return fmt.Errorf("argument %q: complete = \"enum\" needs options", a.Name)
		case a.Rest && (a.Flag || i != lastPositional(c.Args)):
			return fmt.Errorf("argument %q: rest is for the last positional argument", a.Name)
		case a.Bool && !a.Flag:
			return fmt.Errorf("argument %q: bool needs flag = true", a.Name)
		case a.Repeat && (!a.Flag || a.Bool):
			return fmt.Errorf("argument %q: repeat is for a flag that takes a value", a.Name)
		case !a.Flag && optional && !a.Optional && a.Default == "":
			return fmt.Errorf("argument %q: a required argument after an optional one", a.Name)
		}
		seen[a.Name] = true
		if !a.Flag && (a.Optional || a.Default != "") {
			optional = true
		}
	}
	return nil
}

// lastPositional is the index of the last argument that is not an option, -1 without one.
func lastPositional(args []Arg) int {
	last := -1
	for i, a := range args {
		if !a.Flag {
			last = i
		}
	}
	return last
}

// Load is the registry for c: the built-ins, then the user's commands, then the project's. Problems with the files
// are in the registry's Warnings; the commands that are fine still load.
func Load(c *Ctx) *Registry {
	r := &Registry{}
	r.Add(Builtins()...)
	files, _ := filepath.Glob(filepath.Join(UserDir(), "*.toml"))
	sort.Strings(files)
	for _, f := range files {
		cs, keys, warns := readCommands(f, "user")
		r.Add(cs...)
		r.AddKeys(keys...)
		r.Warnings = append(r.Warnings, warns...)
	}
	if f := c.ConfigFile; f != "" {
		cs, keys, warns := readCommands(f, "project")
		r.Add(cs...)
		r.AddKeys(keys...)
		r.Warnings = append(r.Warnings, warns...)
	} else if c.configErr != nil { // the config refused (a file that can't be read warns through readCommands)
		r.Warnings = append(r.Warnings, c.configErr.Error())
	}
	r.Hide(c)
	return r
}
