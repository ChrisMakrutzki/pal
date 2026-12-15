package kit

import (
	"encoding/json"
	"strings"
)

// Fake replaces Call and Output, for a test, with respond, which answers a command line (the program, then its
// arguments) with JSON for out (Output's stdout as it is), or an error. It returns the commands run, each as one line
// (its words joined by spaces, then its stdin after " <<< " when there is one), and restore, which puts both back.
func Fake(respond func(cmd []string, stdin string) (string, error)) (calls *[]string, restore func()) {
	calls = &[]string{}
	oldCall, oldOutput := Call, Output
	Output = func(stdin string, name string, args ...string) (string, error) {
		cmd := append([]string{name}, args...)
		line := strings.Join(cmd, " ")
		if stdin != "" {
			line += " <<< " + stdin
		}
		*calls = append(*calls, line)
		return respond(cmd, stdin)
	}
	Call = func(out any, stdin string, name string, args ...string) error {
		res, err := Output(stdin, name, args...)
		if err != nil || out == nil || res == "" {
			return err
		}
		return json.Unmarshal([]byte(res), out)
	}
	return calls, func() { Call, Output = oldCall, oldOutput }
}
