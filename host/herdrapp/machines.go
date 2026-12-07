package herdrapp

import (
	"bytes"
	"errors"
	"os/exec"

	"github.com/ChrisMakrutzki/pal/host"
)

// RunOn runs argv on a machine herdr-core knows (hc machine add) with hc exec, which passes on argv's output and
// exit status.
func (Host) RunOn(machine string, argv []string) (host.Ran, error) {
	var out, errb bytes.Buffer
	cmd := exec.Command("hc", append([]string{"exec", "--on", machine, "--"}, argv...)...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return host.Ran{}, err
	}
	return host.Ran{Stdout: out.Bytes(), Stderr: errb.Bytes(), Code: cmd.ProcessState.ExitCode()}, nil
}
