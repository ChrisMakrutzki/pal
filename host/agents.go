package host

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Agents talks to the agents of an app, by place id (see Places): types a message into one, reads its screen, and
// says what it is doing (working, idle, done, blocked; shell, claude's turn ended with background shells or monitors
// still running, which counts as working).
type Agents interface {
	Send(id, text string) error
	Read(id string, lines int) (string, error)
	Status(id string) (string, error)
}

// WaitAgent waits until the agent at id stops working, up to timeout, and returns its status then; shell counts as
// working (claude resumes on its own when its background shells or monitors end), so a wait that ends well never
// returns it. It returns as soon as the agent is blocked (on a permission prompt or other question): that needs the
// user, not more waiting. afterStart waits for the turn that is starting (a message just sent) instead of taking the
// agent as it is now: it first gives a turn up to 20 seconds (or timeout, if shorter) to show, as working, shell,
// blocked or any other status than the one read first (a turn that ran between two reads), and fails when none does, so
// "never started" doesn't read as "done". throughPrompts keeps waiting while the agent is blocked as well, for the user
// to answer the prompt, and returns the first status that is not working, shell or blocked. neededYou reports whether
// any status read during the wait was blocked.
func WaitAgent(a Agents, id string, afterStart, throughPrompts bool, timeout time.Duration) (status string, neededYou bool, err error) {
	deadline := time.Now().Add(timeout)
	read := func() (string, error) {
		st, err := a.Status(id)
		if st == "blocked" {
			neededYou = true
		}
		return st, err
	}
	st, err := read()
	if err != nil {
		return "", neededYou, err
	}
	if afterStart {
		window, first := min(20*time.Second, timeout), st
		for start := time.Now(); st == first && !busy(st) && st != "blocked"; {
			if time.Since(start) >= window {
				return st, neededYou, fmt.Errorf("the agent did not start a turn within %s", window)
			}
			time.Sleep(time.Second)
			if st, err = read(); err != nil {
				return "", neededYou, err
			}
		}
	}
	for busy(st) || throughPrompts && st == "blocked" {
		if time.Now().After(deadline) {
			return st, neededYou, fmt.Errorf("still %s after %s", st, timeout)
		}
		time.Sleep(1500 * time.Millisecond)
		if st, err = read(); err != nil {
			return "", neededYou, err
		}
	}
	return st, neededYou, nil
}

// WaitAgents waits until one of the agents at ids stops working, up to timeout, and returns the first of them (in
// ids' order) that did, with its status; shell counts as working. A Status error for any of them ends the wait.
func WaitAgents(a Agents, ids []string, timeout time.Duration) (id, status string, err error) {
	deadline := time.Now().Add(timeout)
	for {
		for _, id := range ids {
			st, err := a.Status(id)
			if err != nil {
				if !strings.Contains(err.Error(), id) {
					err = fmt.Errorf("%s: %w", id, err)
				}
				return "", "", err
			}
			if !busy(st) {
				return id, st, nil
			}
		}
		if time.Now().After(deadline) {
			return "", "", fmt.Errorf("none of %s stopped working after %s", strings.Join(ids, ", "), timeout)
		}
		time.Sleep(1500 * time.Millisecond)
	}
}

// busy says whether status st is an agent still in its turn: working, or claude's shell (its turn ended, but
// background shells or monitors still run and it resumes on its own when they end).
func busy(st string) bool { return st == "working" || st == "shell" }

// ErrNoStatus is what Status wraps when an agent runs at id but the app can't tell what it is doing (Rex knows only
// claude's status). Any other Status error means no agent is up there (yet).
var ErrNoStatus = errors.New("the app can't tell this agent's status")

// SubmitTask's timing: how often it reads the status, how long it lets an agent that just turned ready settle
// before typing, and how long a task just sent has to start a turn. Variables so tests can shorten them.
var (
	StatusPoll    = time.Second
	ReadySettle   = time.Second
	SubmitConfirm = 20 * time.Second
)

// SubmitTask gives the agent just started at id its first message: it waits up to ready for the agent to accept
// input (a status other than working; an error or "" is an agent not up yet), sends task once, as agent send does,
// and confirms the agent took it (it turns working). It returns the status then, "unknown" when the app can't tell
// this agent's status (ErrNoStatus), so there is nothing to wait for or confirm. agent names it in errors. A task
// not confirmed is never sent again: a slow status may mean it was taken after all.
func SubmitTask(a Agents, agent, id, task string, ready time.Duration) (string, error) {
	deadline := time.Now().Add(ready)
	var last error
	noStatus := false
	for {
		st, err := a.Status(id)
		if noStatus = errors.Is(err, ErrNoStatus); noStatus || err == nil && st != "" && st != "working" {
			break // running, though the app can't say what it does, or ready
		}
		last = err
		if time.Now().After(deadline) {
			why := ""
			if last != nil {
				why = " (" + last.Error() + ")"
			}
			return "", fmt.Errorf("%s in %s did not accept input within %gs%s; send the task with: pal agent send %s …",
				agent, id, ready.Seconds(), why, id)
		}
		time.Sleep(StatusPoll)
	}
	time.Sleep(ReadySettle) // a TUI may report ready a moment before its input box takes keys
	if err := a.Send(id, task); err != nil {
		return "", err
	}
	if noStatus {
		return "unknown", nil // nothing to confirm
	}
	state := ""
	for start := time.Now(); ; time.Sleep(StatusPoll) {
		st, err := a.Status(id)
		switch {
		case errors.Is(err, ErrNoStatus):
			return "unknown", nil
		case err != nil:
			state = err.Error()
		case st == "working":
			return st, nil
		default:
			state = "agent is " + st
		}
		if time.Since(start) >= SubmitConfirm {
			return "", fmt.Errorf("the task was not submitted to %s (%s); send it with: pal agent send %s …", id, state, id)
		}
	}
}
