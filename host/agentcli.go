package host

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// KnownAgents are the agent CLIs pal can start in a tab, the first one installed being the default. Each takes its
// first message as an argument (claude "task", codex "task", pi "task").
var KnownAgents = []string{"claude", "codex", "pi"}

// agentOptions is how each of KnownAgents spells pal's agent options: --model and --allow-dir. "" means it has none.
var agentOptions = map[string]struct{ model, allowDir string }{
	"claude": {"--model", "--add-dir"},
	"codex":  {"--model", "--add-dir"},
	"pi":     {"--model", ""},
}

// AgentFlags are the words that give agent (a KnownAgents name) the model and the directories dirs, in its own
// spelling: claude --model M --add-dir D. It refuses an option the agent has no equivalent for.
func AgentFlags(agent, model string, dirs []string) ([]string, error) {
	if model == "" && len(dirs) == 0 {
		return nil, nil
	}
	o, ok := agentOptions[agent]
	if !ok {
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

// AgentInImage is the first of KnownAgents on the PATH of the container image (a sandbox's), "" when none is: one
// container run of the image, which needn't be any space's container.
func AgentInImage(image string) (string, error) {
	script := "for a in " + strings.Join(KnownAgents, " ") +
		`; do if command -v "$a" >/dev/null 2>&1; then printf '"%s"\n' "$a"; exit 0; fi; done; echo '""'`
	var agent string
	err := kit.Call(&agent, "", "container", "run", "--rm", image, "sh", "-c", script)
	return agent, err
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
