package host

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// KnownAgents are the agent CLIs pal can start in a tab, the first one installed being the default. Each takes its
// first message as an argument (claude "task", codex "task", pi "task").
var KnownAgents = []string{"claude", "codex", "pi"}

// agentOptions is how each of KnownAgents spells pal's agent options: --model, --allow-dir and a role's prompt file
// (appended to the agent's system prompt). "" means it has none. pi's role would be "--append-system-prompt" (it
// takes a file too) and codex's "-c developer_instructions=…" (the text itself); until they are tested, a role needs
// claude.
var agentOptions = map[string]struct{ model, allowDir, role string }{
	"claude": {"--model", "--add-dir", "--append-system-prompt-file"},
	"codex":  {"--model", "--add-dir", ""},
	"pi":     {"--model", "", ""},
}

// TakesRole says whether agent (a KnownAgents name) can start with a role's prompt file.
func TakesRole(agent string) bool { return agentOptions[agent].role != "" }

// AgentFlags are the words that give agent (a KnownAgents name) the model, the directories dirs and the role prompt
// file roleFile, in its own spelling: claude --model M --add-dir D --append-system-prompt-file F. It refuses an
// option the agent has no equivalent for.
func AgentFlags(agent, model string, dirs []string, roleFile string) ([]string, error) {
	if model == "" && len(dirs) == 0 && roleFile == "" {
		return nil, nil
	}
	o, ok := agentOptions[agent]
	if !ok {
		if model == "" && len(dirs) == 0 {
			return nil, fmt.Errorf("role needs claude for now (%s has none)", agent)
		}
		return nil, fmt.Errorf("pal knows no options for %s: --model and --allow-dir work with %s", agent, strings.Join(KnownAgents, ", "))
	}
	var out []string
	if model != "" {
		if o.model == "" {
			return nil, fmt.Errorf("%s has no option for --model", agent)
		}
		out = append(out, o.model, model)
	}
	for _, d := range dirs {
		if o.allowDir == "" {
			return nil, fmt.Errorf("%s has no option for --allow-dir", agent)
		}
		out = append(out, o.allowDir, d)
	}
	if roleFile != "" {
		if o.role == "" {
			return nil, fmt.Errorf("role needs claude for now (%s has none)", agent)
		}
		out = append(out, o.role, roleFile)
	}
	return out, nil
}

// lookPath finds a program on PATH; tests replace it.
var lookPath = exec.LookPath

// InstalledAgents are the KnownAgents found on PATH, in that order.
func InstalledAgents() []string {
	var out []string
	for _, a := range KnownAgents {
		if _, err := lookPath(a); err == nil {
			out = append(out, a)
		}
	}
	return out
}

// AgentOf is the known agent a process runs, from its name and its command line (args, as ps prints it), or "".
// A Node or Bun program (pi) has the runtime's name, so its script is looked at too.
func AgentOf(name, args string) string {
	if slices.Contains(KnownAgents, filepath.Base(name)) {
		return filepath.Base(name)
	}
	f := strings.Fields(args)
	for i := 0; i < len(f) && i < 2; i++ {
		if b := filepath.Base(f[i]); slices.Contains(KnownAgents, b) {
			return b
		}
	}
	return ""
}

// IsScriptRuntime says whether a foreground program named name may be an agent written in a script language, whose
// command line AgentOf needs.
func IsScriptRuntime(name string) bool {
	switch filepath.Base(name) {
	case "node", "bun", "deno":
		return true
	}
	return false
}
