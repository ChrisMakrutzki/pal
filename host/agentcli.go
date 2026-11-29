package host

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// KnownAgents are the agent CLIs pal can start in a tab, the first one installed being the default. Each takes its
// first message as an argument (claude "task", codex "task", pi "task").
var KnownAgents = []string{"claude", "codex", "pi"}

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
