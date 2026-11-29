package prompt

import (
	"encoding/json"
	"os"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/internal/pal"
)

// Usage counts how often and how lately each command, and each value of an argument, was run from the prompt, so
// the often and recently used come first ("frecency").
type Usage map[string]use

type use struct {
	N    int   `json:"n"`
	Last int64 `json:"last"` // unix seconds
}

func usagePath() string { return core.StatePath("pal", "usage.json") }

func cmdKey(name string) string            { return "c\x00" + name }
func valKey(cmd, arg, value string) string { return "v\x00" + cmd + "\x00" + arg + "\x00" + value }

// LoadUsage reads the counts; none yet is empty.
func LoadUsage() Usage {
	u := Usage{}
	if b, err := os.ReadFile(usagePath()); err == nil {
		_ = json.Unmarshal(b, &u)
	}
	return u
}

// score is the count weighted by how recent the last use is.
func (u Usage) score(key string, now time.Time) float64 {
	x, ok := u[key]
	if !ok {
		return 0
	}
	age := now.Sub(time.Unix(x.Last, 0))
	w := 0.5
	switch {
	case age < time.Hour:
		w = 4
	case age < 24*time.Hour:
		w = 2
	case age < 7*24*time.Hour:
		w = 1
	}
	return float64(x.N) * w
}

// RecordUse counts line: its command, and the values of its arguments that have candidates. Entries unused for 90
// days are dropped.
func RecordUse(reg *pal.Registry, vars map[string]string, line string) {
	_, tokens, _ := pal.SplitGlobals(words(line))
	cmd, rest, err := reg.Match(tokens)
	if err != nil {
		return
	}
	u := LoadUsage()
	now := time.Now()
	bump := func(k string) { x := u[k]; x.N++; x.Last = now.Unix(); u[k] = x }
	bump(cmdKey(cmd.Name))
	if v, err := cmd.Bind(rest, vars); err == nil {
		for _, a := range cmd.Args {
			if val := v.Named[a.Name]; val != "" && a.HasCandidates() {
				bump(valKey(cmd.Name, a.Name, val))
			}
		}
	}
	for k, x := range u {
		if now.Sub(time.Unix(x.Last, 0)) > 90*24*time.Hour {
			delete(u, k)
		}
	}
	_ = core.WriteJSON(usagePath(), u)
}
