package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"time"
)

// Umgebungsvariablen für andere Orte als im Abbild: das Python der Umgebung mit Apprise und das
// Versandprogramm.
const (
	EnvPython = "FERRUMNIX_APPRISE"
	EnvScript = "FERRUMNIX_APPRISE_SEND"

	defaultPython = "/usr/local/lib/apprise/bin/python"
	defaultScript = "/usr/local/lib/ferrumnix/apprise_send.py"
)

// Wohin ein Auftrag verbinden darf: nur ins Internet, auch ins Heimnetz, auch zum Rechner selbst.
const (
	networkPublic  = "public"
	networkPrivate = "private"
	networkAny     = "any"
)

// Job ist ein Auftrag an das Versandprogramm.
type Job struct {
	Mode    string `json:"mode"`
	URL     string `json:"url"`
	Network string `json:"network,omitempty"`
	Title   string `json:"title,omitempty"`
	Body    string `json:"body,omitempty"`
	Type    string `json:"type,omitempty"`
}

// Result ist seine Antwort. Error ist die Meldung des Dienstes.
type Result struct {
	OK      bool   `json:"ok"`
	Service string `json:"service"`
	Code    string `json:"code"`
	Error   string `json:"error"`
}

// Sender prüft Adressen und verschickt (im Test ersetzt).
type Sender interface {
	Available() bool
	Check(ctx context.Context, url string) (Result, error)
	Send(ctx context.Context, job Job) (Result, error)
}

// Apprise ruft docker/apprise_send.py auf, ohne Shell und mit eigener knapper Umgebung. Die
// Adresse geht über stdin, nie als Argument.
type Apprise struct {
	python, script string
}

// NewApprise sucht die Programme.
func NewApprise(getenv func(string) string) *Apprise {
	a := &Apprise{python: defaultPython, script: defaultScript}
	if v := getenv(EnvPython); v != "" {
		a.python = v
	}
	if v := getenv(EnvScript); v != "" {
		a.script = v
	}
	return a
}

// Available sagt, ob Apprise da ist (im Abbild immer).
func (a *Apprise) Available() bool {
	for _, p := range []string{a.python, a.script} {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return false
		}
	}
	return true
}

func (a *Apprise) Check(ctx context.Context, url string) (Result, error) {
	return a.run(ctx, Job{Mode: "check", URL: url})
}

func (a *Apprise) Send(ctx context.Context, job Job) (Result, error) {
	job.Mode = "send"
	return a.run(ctx, job)
}

func (a *Apprise) run(ctx context.Context, job Job) (Result, error) {
	in, err := json.Marshal(job)
	if err != nil {
		return Result{}, err
	}
	cmd := exec.CommandContext(ctx, a.python, "-I", a.script)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "HOME=/nonexistent", "PYTHONDONTWRITEBYTECODE=1", "TZ=" + os.Getenv("TZ")}
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return Result{}, errors.New("timeout")
	}
	if err != nil {
		return Result{}, errors.New("apprise failed")
	}
	var res Result
	if json.Unmarshal(out, &res) != nil {
		return Result{}, errors.New("apprise failed")
	}
	return res, nil
}
