package claude

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// UpdateCommand is how to upgrade claude: brew for a Homebrew cask install (claude update only tells those to
// upgrade themselves), else claude update.
func UpdateCommand() []string {
	if cask := cask(); cask != "" {
		return []string{"brew", "upgrade", "--cask", cask}
	}
	return []string{"claude", "update"}
}

// cask is the Homebrew cask claude comes from (e.g. claude-code@latest), or "" when it isn't one.
func cask() string {
	path, err := exec.LookPath("claude")
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	_, rest, ok := strings.Cut(path, "/Caskroom/")
	if !ok {
		return ""
	}
	c, _, _ := strings.Cut(rest, "/")
	return c
}
