package host

import (
	"fmt"
	"time"
)

// Agents talks to the agents of an app, by place id (see Places): types a message into one, reads its screen, and
// says what it is doing (working, idle, done, blocked).
type Agents interface {
	Send(id, text string) error
	Read(id string, lines int) (string, error)
	Status(id string) (string, error)
}

// WaitAgent waits until the agent at id stops working, up to timeout, and returns its status then. afterSend first
// gives a message just sent up to 20 seconds to start a turn, so an agent that hasn't picked it up yet doesn't count
// as done.
func WaitAgent(a Agents, id string, afterSend bool, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	st, err := a.Status(id)
	if err != nil {
		return "", err
	}
	if afterSend {
		for start := time.Now(); st != "working" && time.Since(start) < 20*time.Second; {
			time.Sleep(time.Second)
			if st, err = a.Status(id); err != nil {
				return "", err
			}
		}
	}
	for st == "working" {
		if time.Now().After(deadline) {
			return st, fmt.Errorf("still working after %s", timeout)
		}
		time.Sleep(1500 * time.Millisecond)
		if st, err = a.Status(id); err != nil {
			return "", err
		}
	}
	return st, nil
}
