package kit

import (
	"encoding/json"
	"strings"
)

// Fake replaces Call, for a test, with respond, which answers a command line (the program, then its arguments) with
// JSON for out, or an error. It returns the commands run, each as one line (its words joined by spaces, then its
// stdin after " <<< " when there is one), and restore, which puts Call back.
func Fake(respond func(cmd []string, stdin string) (string, error)) (calls *[]string, restore func()) {
	calls = &[]string{}
	old := Call
	Call = func(out any, stdin string, name string, args ...string) error {
		cmd := append([]string{name}, args...)
		line := strings.Join(cmd, " ")
		if stdin != "" {
			line += " <<< " + stdin
		}
		*calls = append(*calls, line)
		res, err := respond(cmd, stdin)
		if err != nil || out == nil || res == "" {
			return err
		}
		return json.Unmarshal([]byte(res), out)
	}
	return calls, func() { Call = old }
}
