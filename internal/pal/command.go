// Package pal is the command model behind the pal prompt and CLI: commands are named lists of steps, each step a
// built-in primitive (space.open, run.start, sh, …) with arguments that may refer to the command's
// arguments and the context ($target, $1, $WORKTREE).
//
// The prompt (a TUI) and the CLI share one Registry, so everything a person can do, an agent can do too.
package pal

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/ChrisMakrutzki/pal/host"
)

// orNone is names joined with commas, or "none".
func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// Command is one entry of the prompt: Name is one or more words ("space new"). Project and user commands are
// [[commands]] tables in TOML with the same fields.
type Command struct {
	Name        string   `json:"name" toml:"name"`
	Description string   `json:"description" toml:"description"`
	Source      string   `json:"source" toml:"-"` // "builtin", "user" or "project"
	Args        []Arg    `json:"args,omitempty" toml:"args"`
	Steps       []string `json:"steps" toml:"steps"`
	// Requires: what it needs from where it runs (repo, github, run, rex); elsewhere it is hidden.
	Requires []string `json:"requires,omitempty" toml:"requires"`
	// Confirm: the prompt shows what it will do and asks for another enter before running it (removals and the
	// like). The CLI runs it at once.
	Confirm bool `json:"confirm,omitempty" toml:"confirm"`
}

// Arg is an argument of a command: positional, or with Flag a --name option (Bool: a switch whose value is "true"
// or "false"). Names use underscores; the flag spells them with dashes.
type Arg struct {
	Name        string `json:"name" toml:"name"`
	Description string `json:"description,omitempty" toml:"description"`
	// Complete is where its values come from: target (pr:N, issue:N or a branch), pr, issue, branch, worktree,
	// checkout (any project's), dir (folders, browsed as typed), project, run, port, agent (a running one), agentcli
	// (an agent program pal can start that is installed: claude, codex, pi; <agent>@<role> also sets the command's
	// role flag), role (a role file), place or enum
	// (Options). OptionsCommand, a shell command printing "value<TAB>detail" lines, works for any kind.
	Complete       string   `json:"complete,omitempty" toml:"complete"`
	Options        []string `json:"options,omitempty" toml:"options"`
	OptionsCommand string   `json:"options_command,omitempty" toml:"options_command"`
	Optional       bool     `json:"optional,omitempty" toml:"optional"`
	Flag           bool     `json:"flag,omitempty" toml:"flag"`
	Bool           bool     `json:"bool,omitempty" toml:"bool"`
	Default        string   `json:"default,omitempty" toml:"default"` // may refer to context variables, e.g. $WORKTREE
	// Command: the value is a command line, of which only the first word must be one of Options (claude --model opus).
	Command bool `json:"command,omitempty" toml:"command"`
	// Rest: the last positional argument, text that takes the words after it too, so a message needs no quotes
	// (run wait web compiled successfully).
	Rest bool `json:"rest,omitempty" toml:"rest"`
	// Repeat: a flag that may be given more than once, each time adding a value (--allow-dir /a --allow-dir /b). The
	// values are kept joined with newlines; a step reads them with Step.List.
	Repeat bool `json:"repeat,omitempty" toml:"repeat"`
	// OptionalWith: a required positional argument that may be left out when the flag of this name is given, which
	// then stands in for it (space new's target with --role, whose role says where).
	OptionalWith string `json:"optional_with,omitempty" toml:"optional_with"`
}

// FlagName is how the argument is written as an option: --no-focus for no_focus.
func (a Arg) FlagName() string { return "--" + strings.ReplaceAll(a.Name, "_", "-") }

// Usage is the command line synopsis: space new <target> [--agent <agent>] [--no-focus].
func (c Command) Usage() string { return usageOf(c.Name, c.Args) }

// usageOf is the synopsis of name with args, for a command and for a step alike.
func usageOf(name string, args []Arg) string {
	parts := []string{name}
	for _, a := range args {
		var p string
		switch {
		case a.Flag && a.Bool:
			p = a.FlagName()
		case a.Flag:
			p = a.FlagName() + " <" + strings.ReplaceAll(a.Name, "_", "-") + ">"
			if a.Repeat {
				p += "…"
			}
		case a.Rest:
			p = "<" + a.Name + "…>"
		default:
			p = "<" + a.Name + ">"
		}
		if a.Optional || a.Flag || a.Default != "" {
			p = "[" + p + "]"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " ")
}

func (c Command) words() []string { return strings.Fields(c.Name) }

func (c Command) positionals() []Arg {
	var out []Arg
	for _, a := range c.Args {
		if !a.Flag {
			out = append(out, a)
		}
	}
	return out
}

// UsageError is a command line pal cannot run: unknown command, bad or missing argument. Missing, if set, is the
// argument that has no value, so the caller can offer its candidates.
type UsageError struct {
	Msg     string
	Command *Command
	Missing *Arg
}

func (e *UsageError) Error() string { return e.Msg }

func usageErr(c *Command, format string, a ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, a...), Command: c}
}

// Registry is the commands available in one context, without duplicate names: a project or user command replaces a
// built-in one of the same name.
type Registry struct {
	cmds     []Command
	Warnings []string          // problems with the command files
	keys     []Action          // the prompt's keys from the command files, after the kinds' own
	hidden   map[string]string // command name → what it needs here (see Hide)
}

// Hide hides the commands whose requirements c doesn't meet: they leave All and Next, and Match refuses them.
func (r *Registry) Hide(c *Ctx) {
	r.hidden = map[string]string{}
	for _, cmd := range r.cmds {
		if what := c.unmet(cmd); what != "" {
			r.hidden[cmd.Name] = what
		}
	}
}

// AddKeys adds actions; one for a kind and key already taken (by the kind itself, or an earlier file) replaces it.
func (r *Registry) AddKeys(as ...Action) { r.keys = append(r.keys, as...) }

// Actions are the prompt's keys on a row of kind whose command is available here, the kind's own first.
func (r *Registry) Actions(kind string) []Action {
	var out []Action
	add := func(a Action) {
		if _, _, err := r.Match(strings.Fields(a.Command)); err != nil {
			return
		}
		for i := range out {
			if out[i].Key == a.Key {
				out[i] = a
				return
			}
		}
		out = append(out, a)
	}
	for _, a := range kinds[kind].Actions {
		add(a)
	}
	for _, a := range r.keys {
		if a.Kind == kind {
			add(a)
		}
	}
	return out
}

func (r *Registry) Add(cs ...Command) {
	for _, c := range cs {
		c.Name = strings.Join(c.words(), " ")
		replaced := false
		for i := range r.cmds {
			if r.cmds[i].Name == c.Name {
				r.cmds[i], replaced = c, true
			}
		}
		if !replaced {
			r.cmds = append(r.cmds, c)
		}
	}
}

// All is every command, sorted by name.
func (r *Registry) All() []Command {
	var out []Command
	for _, c := range r.cmds {
		if r.hidden[c.Name] == "" {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Match finds the command whose name is the longest word prefix of tokens and returns it with the remaining tokens.
// Tokens that only start a name (pal space) are a UsageError listing what can follow.
func (r *Registry) Match(tokens []string) (*Command, []string, error) {
	var best *Command
	for i := range r.cmds {
		w := r.cmds[i].words()
		if len(w) <= len(tokens) && slices.Equal(w, tokens[:len(w)]) && (best == nil || len(w) > len(best.words())) {
			best = &r.cmds[i]
		}
	}
	if best != nil {
		if what := r.hidden[best.Name]; what == "Rex" {
			return nil, nil, usageErr(best, "%s needs Rex: run it in a Rex terminal", best.Name)
		} else if what != "" {
			return nil, nil, usageErr(best, "%s needs %s, which this directory lacks", best.Name, what)
		}
		return best, tokens[len(best.words()):], nil
	}
	if next := r.Next(tokens); len(next) > 0 {
		return nil, nil, usageErr(nil, "%q needs one of: %s", strings.Join(tokens, " "), strings.Join(next, ", "))
	}
	return nil, nil, usageErr(nil, "unknown command %q (see: pal list)", strings.Join(tokens, " "))
}

// Next is the words that can follow tokens toward a command name.
func (r *Registry) Next(tokens []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range r.cmds {
		w := c.words()
		if r.hidden[c.Name] == "" && len(w) > len(tokens) && slices.Equal(w[:len(tokens)], tokens) && !seen[w[len(tokens)]] {
			seen[w[len(tokens)]] = true
			out = append(out, w[len(tokens)])
		}
	}
	sort.Strings(out)
	return out
}

// Values are a command's bound arguments: by name, and the positional ones in order (for sh steps' $1, $2…).
type Values struct {
	Named      map[string]string
	Positional []string
}

// Bind reads the tokens after the command name: positional arguments in order, --name value, --name=value and, for
// a switch, --name; after a "--" everything is positional. Missing optional arguments get their default, expanded
// against vars; a missing required one is a UsageError naming it.
func (c *Command) Bind(tokens []string, vars map[string]string) (Values, error) {
	return bindArgs(c, c.Name, c.Args, tokens, nil, vars)
}

// bindArgs reads tokens against args: the one reading of arguments, for a command line (cmd set) and for a step's
// words (cmd nil). A step's words are already expanded, so value marks those that are values whatever they look
// like (see Step.Value), an empty one counts as not given, and a switch given "" is off.
func bindArgs(cmd *Command, name string, args []Arg, tokens []string, value []bool, vars map[string]string) (Values, error) {
	step := cmd == nil
	usage := usageOf(name, args)
	v := Values{Named: map[string]string{}}
	var pos []Arg
	for _, a := range args {
		if !a.Flag {
			pos = append(pos, a)
		}
	}
	flag := func(n string) *Arg {
		for i := range args {
			if args[i].Flag && args[i].FlagName() == n {
				return &args[i]
			}
		}
		return nil
	}
	set := map[string]bool{}
	put := func(a Arg, val string) {
		if step && val == "" {
			return
		}
		if a.Repeat && set[a.Name] {
			val = v.Named[a.Name] + "\n" + val
		}
		v.Named[a.Name], set[a.Name] = val, true
	}
	n, rest := 0, false
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		literal := !rest && !(i < len(value) && value[i])
		if literal && tok == "--" { // the rest is positional, even when it starts with --
			rest = true
			continue
		}
		if literal && strings.HasPrefix(tok, "--") {
			fname, val, hasVal := strings.Cut(tok, "=")
			a := flag(fname)
			if a == nil {
				return v, usageErr(cmd, "%s: unknown option %s (usage: %s)", name, fname, usage)
			}
			switch {
			case a.Bool && !hasVal:
				val = "true"
			case a.Bool && step && val == "":
				val = "false"
			case a.Bool && val != "true" && val != "false":
				return v, usageErr(cmd, "%s: %s takes true or false", name, fname)
			case !hasVal:
				if i+1 >= len(tokens) {
					return v, usageErr(cmd, "%s: %s needs a value", name, fname)
				}
				i++
				val = tokens[i]
			}
			put(*a, val)
			continue
		}
		if n >= len(pos) {
			if last := len(pos) - 1; !step && last >= 0 && pos[last].Rest && set[pos[last].Name] {
				v.Named[pos[last].Name] += " " + tok // text goes on to the end of the line
				continue
			}
			return v, usageErr(cmd, "%s: too many arguments (usage: %s)", name, usage)
		}
		put(pos[n], tok)
		n++
	}
	roleOf, err := splitAgentRole(cmd, name, args, v, set)
	if err != nil {
		return v, err
	}
	for i := range args {
		a := &args[i]
		if set[a.Name] {
			val := v.Named[a.Name]
			if f := strings.Fields(val); a.Command && len(f) > 0 {
				val = f[0]
			}
			if a.Complete == "enum" && len(a.Options) > 0 && !slices.Contains(a.Options, val) {
				return v, usageErr(cmd, "%s: %s must be one of %s", name, a.Name, strings.Join(a.Options, ", "))
			}
			if a.Complete == "agentcli" && !slices.Contains(host.InstalledAgents(), val) {
				return v, usageErr(cmd, "%s: %s must be an installed agent (%s; installed: %s)", name, a.Name,
					strings.Join(host.KnownAgents, ", "), orNone(host.InstalledAgents()))
			}
			continue
		}
		switch {
		case a.Default != "":
			v.Named[a.Name] = expand(a.Default, vars)
		case a.Bool:
			v.Named[a.Name] = "false"
		case a.Optional || a.Flag || a.OptionalWith != "" && set[a.OptionalWith]:
			v.Named[a.Name] = ""
		default:
			return v, missingArg(cmd, name, usage, a)
		}
	}
	if roleOf != "" && !host.TakesRole(roleOf) {
		return v, usageErr(cmd, "%s: --role %s: role needs claude for now (%s has none)", name, v.Named["role"], roleOf)
	}
	for _, a := range pos {
		v.Positional = append(v.Positional, v.Named[a.Name])
	}
	return v, nil
}

// splitAgentRole reads an agentcli value written <agent>@<role> (claude@foreman --verbose) as that agent with
// --role <role>: the agent's words lose the @<role>, and role counts as given. It returns the agent that was given a
// role this way, "" when none was.
func splitAgentRole(cmd *Command, name string, args []Arg, v Values, set map[string]bool) (string, error) {
	for _, a := range args {
		f := strings.Fields(v.Named[a.Name])
		if a.Complete != "agentcli" || !set[a.Name] || len(f) == 0 {
			continue
		}
		agent, role, ok := strings.Cut(f[0], "@")
		if !ok {
			continue
		}
		if agent == "" || role == "" {
			return "", usageErr(cmd, "%s: %s %s: write <agent>@<role>, e.g. claude@reviewer", name, a.FlagName(), f[0])
		}
		if !slices.ContainsFunc(args, func(r Arg) bool { return r.Flag && r.Name == "role" }) {
			return "", usageErr(cmd, "%s: %s %s: %s takes no role (it has no --role)", name, a.FlagName(), f[0], name)
		}
		if set["role"] && v.Named["role"] != role {
			return "", usageErr(cmd, "%s: %s %s and --role %s conflict: give one role", name, a.FlagName(), f[0], v.Named["role"])
		}
		v.Named[a.Name] = strings.Join(append([]string{agent}, f[1:]...), " ")
		v.Named["role"], set["role"] = role, true
		return agent, nil
	}
	return "", nil
}

// missingArg is the usage error for a required argument a with no value.
func missingArg(cmd *Command, name, usage string, a *Arg) error {
	return &UsageError{Msg: fmt.Sprintf("%s: missing <%s> (usage: %s)", name, a.Name, usage), Command: cmd, Missing: a}
}

func (c *Command) flag(name string) *Arg {
	for i := range c.Args {
		if c.Args[i].Flag && c.Args[i].FlagName() == name {
			return &c.Args[i]
		}
	}
	return nil
}

// expand is expandErr for text that can't fail (no ${VAR:?msg}), or where a failure leaves the text empty.
func expand(s string, vars map[string]string) string {
	out, _ := expandErr(s, vars)
	return out
}

// expandErr replaces $name, ${name} and $1, $12… (all digits) with vars, like sh: unknown names are empty, $$ is a
// literal $, and in braces
//
//	${name:-word}  word when name is empty
//	${name:+word}  word when name is set, else nothing
//	${name:?msg}   an error saying msg when name is empty
//
// where word and msg are expanded themselves.
func expandErr(s string, vars map[string]string) (string, error) {
	if !strings.Contains(s, "$") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		rest := s[i+1:]
		switch {
		case rest[0] == '$':
			b.WriteByte('$')
			i++
		case rest[0] == '{':
			end := closingBrace(rest)
			if end < 0 {
				b.WriteByte('$')
				continue
			}
			val, err := braced(rest[1:end], vars)
			if err != nil {
				return "", err
			}
			b.WriteString(val)
			i += end + 1
		default:
			n := nameLen(rest)
			if n == 0 {
				b.WriteByte('$')
				continue
			}
			b.WriteString(vars[rest[:n]])
			i += n
		}
	}
	return b.String(), nil
}

// closingBrace is the index of the } that closes the { at s[0], counting nested ${…}; -1 when there is none.
func closingBrace(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// nameLen is the length of the variable name s starts with: all digits, or a letter or _ then letters, digits, _.
func nameLen(s string) int {
	n := 0
	if s != "" && s[0] >= '0' && s[0] <= '9' {
		for n < len(s) && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		return n
	}
	for n < len(s) && (s[n] == '_' || s[n] >= 'a' && s[n] <= 'z' || s[n] >= 'A' && s[n] <= 'Z' || n > 0 && s[n] >= '0' && s[n] <= '9') {
		n++
	}
	return n
}

// braced expands what is between ${ and }: a name, optionally with :-, :+ or :? and a word.
func braced(inner string, vars map[string]string) (string, error) {
	n := nameLen(inner)
	name, op := inner[:n], inner[n:]
	val := vars[name]
	if len(op) < 2 || op[0] != ':' {
		return val, nil
	}
	word, err := expandErr(op[2:], vars)
	if err != nil {
		return "", err
	}
	switch op[1] {
	case '-':
		if val == "" {
			return word, nil
		}
	case '+':
		if val != "" {
			return word, nil
		}
		return "", nil
	case '?':
		if val == "" {
			if word == "" {
				word = name + " is empty"
			}
			return "", errors.New(word)
		}
	}
	return val, nil
}

// Split cuts a line into words like sh does: whitespace separates, single quotes keep everything literal, double
// quotes and backslashes escape. The words are as meant, with nothing left to expand (a command line, the prompt).
func Split(s string) ([]string, error) { return split(s, false) }

// splitStep is Split for a step, whose words are expanded afterwards: a $ that quoting made literal comes out as $$,
// which expand turns back into $.
func splitStep(s string) ([]string, error) { return split(s, true) }

func split(s string, escape bool) ([]string, error) {
	dollar := "$"
	if escape {
		dollar = "$$"
	}
	var (
		words []string
		cur   strings.Builder
		in    bool // inside a word
		quote rune
	)
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote == '\'':
			switch r {
			case '\'':
				quote = 0
			case '$':
				cur.WriteString(dollar)
			default:
				cur.WriteRune(r)
			}
		case quote == '"':
			switch {
			case r == '"':
				quote = 0
			case r == '\\' && i+1 < len(rs) && strings.ContainsRune(`"\$`, rs[i+1]):
				i++
				if rs[i] == '$' {
					cur.WriteString(dollar)
				} else {
					cur.WriteRune(rs[i])
				}
			default:
				cur.WriteRune(r)
			}
		case r == '$' && i+1 < len(rs) && rs[i+1] == '{':
			// ${…} is one word, spaces in its :-, :+ or :? word included, as in sh
			end := -1
			for j, depth := i+1, 0; j < len(rs); j++ {
				if rs[j] == '{' {
					depth++
				} else if rs[j] == '}' {
					if depth--; depth == 0 {
						end = j
						break
					}
				}
			}
			if end < 0 {
				cur.WriteRune(r)
				in = true
				break
			}
			cur.WriteString(string(rs[i : end+1]))
			i = end
			in = true
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == '\\' && i+1 < len(rs):
			i++
			if rs[i] == '$' {
				cur.WriteString(dollar)
			} else {
				cur.WriteRune(rs[i])
			}
			in = true
		case unicode.IsSpace(r):
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	if in {
		words = append(words, cur.String())
	}
	return words, nil
}
