package core

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// StatePath is a file of pal's state: elem under $XDG_STATE_HOME, by default ~/.local/state.
func StatePath(elem ...string) string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(append([]string{dir}, elem...)...)
}

// WriteFile writes data to path in one step (a temporary file, renamed), making its directory: a reader never sees
// half of it.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// WriteJSON is WriteFile for v as JSON.
func WriteJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteFile(path, b)
}

// ClaudeDir is Claude Code's config dir on this host: $CLAUDE_CONFIG_DIR when set, else ~/.claude.
func ClaudeDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}
