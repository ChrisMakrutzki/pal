package host_test

import (
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/host"
	_ "github.com/ChrisMakrutzki/pal/host/herdrapp"
	_ "github.com/ChrisMakrutzki/pal/host/rex"
)

// clearEnv makes this no terminal app's environment.
func clearEnv(t *testing.T) {
	for _, k := range []string{"REX_SESSION", "REX_SERVER", "HC_TERMINAL_ID"} {
		t.Setenv(k, "")
	}
}

// The apps register in their explicit order, whatever order their packages initialize in.
func TestRegistered(t *testing.T) {
	if got := strings.Join(host.Names(), " "); got != "rex herdr-app none" {
		t.Errorf("names: %s", got)
	}
}

// Every app has every capability; the plain terminal only runs things. A new app that forgets one fails here.
func TestCapabilities(t *testing.T) {
	for _, name := range host.Apps() {
		h, err := host.Detect(name, host.Options{})
		if err != nil || h.Name() != name || !host.IsApp(h) {
			t.Errorf("%s: %v, name %q", name, err, h.Name())
			continue
		}
		if _, err := host.PlacesFor(h); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := host.AgentsFor(h); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := host.ProgramsFor(h); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, ok := h.(host.WithBeside); !ok {
			t.Errorf("%s: shows a viewer only in a tab of the space", name)
		}
		if b, err := host.BesideFor(h); err != nil || b == nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, detached := host.TerminalsFor(h, true).(host.Detacher); detached {
			t.Errorf("%s: runs in tabs, not detached", name)
		}
	}
	var none host.Host = host.None{}
	if host.IsApp(none) {
		t.Error("none is an app")
	}
	if _, err := host.PlacesFor(none); err == nil {
		t.Error("none has places")
	}
	if _, err := host.AgentsFor(none); err == nil {
		t.Error("none has agents")
	}
	if _, err := host.BesideFor(none); err == nil {
		t.Error("none has a place beside")
	}
	if _, ok := host.TerminalsFor(none, false).(host.Detacher); !ok {
		t.Error("none's terminals can't say what they detached")
	}
}

func TestDetectByName(t *testing.T) {
	clearEnv(t)
	for _, n := range host.Names() {
		h, err := host.DetectOrNone(n, host.Options{})
		if err != nil || h.Name() != n {
			t.Errorf("%s: %v %v", n, h, err)
		}
	}
	if _, err := host.DetectOrNone("tmux", host.Options{}); err == nil || !strings.Contains(err.Error(), "rex, herdr-app, none") {
		t.Errorf("tmux: want an unknown host naming the apps, got %v", err)
	}
}

func TestDetectByEnv(t *testing.T) {
	clearEnv(t)
	if _, err := host.Detect("", host.Options{}); err == nil || !strings.Contains(err.Error(), "rex, herdr-app") {
		t.Errorf("no env: want an error naming the apps, got %v", err)
	}
	if h, err := host.DetectOrNone("", host.Options{}); err != nil || h.Name() != "none" {
		t.Errorf("no env: %v %v", h, err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if h, _ := host.Detect("", host.Options{}); h.Name() != "herdr-app" {
		t.Errorf("hc: %s", h.Name())
	}
	t.Setenv("REX_SESSION", "s")
	if h, _ := host.Detect("", host.Options{}); h.Name() != "rex" {
		t.Errorf("rex wins: %s", h.Name())
	}
	if h, _ := host.Detect("herdr-app", host.Options{}); h.Name() != "herdr-app" {
		t.Errorf("explicit: %s", h.Name())
	}
}

func TestDetectList(t *testing.T) {
	clearEnv(t)
	if h, err := host.Detect("auto,rex", host.Options{}); err != nil || h.Name() != "rex" {
		t.Errorf("no app detected: %v %v", h, err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if h, err := host.Detect("auto,rex", host.Options{}); err != nil || h.Name() != "herdr-app" {
		t.Errorf("an app detected: %v %v", h, err)
	}
	if _, err := host.Detect("auto,tmux", host.Options{}); err != nil {
		t.Errorf("a later choice is not looked at once one is found: %v", err)
	}
	clearEnv(t)
	if _, err := host.Detect("tmux,rex", host.Options{}); err == nil {
		t.Error("an unknown name is no error")
	}
	if h, err := host.DetectOrNone("auto,none", host.Options{}); err != nil || h.Name() != "none" {
		t.Errorf("auto,none: %v %v", h, err)
	}
}

// --session is refused where it means nothing, not ignored.
func TestSessionOnlyWhereThereAreSessions(t *testing.T) {
	clearEnv(t)
	o := host.Options{Session: "s1"}
	if _, err := host.Detect("rex", o); err != nil {
		t.Errorf("rex: %v", err)
	}
	if _, err := host.Detect("herdr-app", o); err == nil || !strings.Contains(err.Error(), "--session") {
		t.Errorf("herdr-app: %v", err)
	}
	if _, err := host.DetectOrNone("", o); err == nil || !strings.Contains(err.Error(), "--session") {
		t.Errorf("plain terminal: %v", err)
	}
	if _, err := host.DetectOrNone("none", o); err == nil {
		t.Error("none: no error")
	}
}

// Rex acts in --session, else $REX_SESSION; the herdr app and the plain terminal have no session.
func TestSessionOf(t *testing.T) {
	clearEnv(t)
	session := func(name string, o host.Options) string {
		h, err := host.Detect(name, o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return host.SessionOf(h)
	}
	if got := session("rex", host.Options{}); got != "" {
		t.Errorf("rex without a session: %q", got)
	}
	t.Setenv("REX_SESSION", "env")
	if got := session("rex", host.Options{}); got != "env" {
		t.Errorf("rex from $REX_SESSION: %q", got)
	}
	if got := session("rex", host.Options{Session: "s1"}); got != "s1" {
		t.Errorf("rex with --session: %q", got)
	}
	if got := session("herdr-app", host.Options{}); got != "" {
		t.Errorf("herdr-app: %q", got)
	}
	if got := host.SessionOf(host.None{}); got != "" {
		t.Errorf("none: %q", got)
	}
}
