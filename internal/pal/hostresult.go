package pal

import "github.com/ChrisMakrutzki/pal/host"

// HostResult is the terminal app pal acts in and its session; Session is nil (JSON null) when it has none.
type HostResult struct {
	Host    string  `json:"host"`
	Session *string `json:"session"`
}

func hostOf(h host.Host) HostResult {
	r := HostResult{Host: h.Name()}
	if s := host.SessionOf(h); s != "" {
		r.Session = &s
	}
	return r
}

func (r HostResult) Text() string {
	if r.Session == nil {
		return r.Host
	}
	return r.Host + " (session " + *r.Session + ")"
}
