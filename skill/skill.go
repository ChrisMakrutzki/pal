// Package skill is pal's agent skill, embedded so the binary can install the skill that matches its commands.
package skill

import "embed"

// Files are the skill's Markdown files: SKILL.md and the files it points to.
//
//go:embed *.md
var Files embed.FS
