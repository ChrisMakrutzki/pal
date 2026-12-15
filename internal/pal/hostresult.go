package pal

import (
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// HostResult is the terminal app pal acts in and its session; Session is nil (JSON null) when it has none. Sandbox
// says whether a sandboxed space can work here.
type HostResult struct {
	Host    string         `json:"host"`
	Session *string        `json:"session"`
	Sandbox SandboxSupport `json:"sandbox"`
}

// SandboxSupport is whether the container runtime is installed and running (Available) and whether the project's
// config (the main checkout's) has a [sandbox] table (Configured; a config that can't be read has none).
type SandboxSupport struct {
	Available  bool `json:"available"`
	Configured bool `json:"configured"`
}

func hostOf(c *Ctx) HostResult {
	r := HostResult{Host: c.Host.Name()}
	if s := host.SessionOf(c.Host); s != "" {
		r.Session = &s
	}
	sb, err := sandbox.Load(c.Main, c.Worktree)
	r.Sandbox = SandboxSupport{Available: sandbox.Available(), Configured: err == nil && sb != nil}
	return r
}

func (r HostResult) Text() string {
	if r.Session == nil {
		return r.Host
	}
	return r.Host + " (session " + *r.Session + ")"
}
