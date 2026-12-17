// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package control

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dkorunic/nightglass/origin"
	"github.com/dkorunic/nightglass/origin/verify"
)

// System → Record Session records every frame to and from the Origin
// (origin.NewTrace, passwords left out) into SaveDir, so a user can send a
// session from their telescope and "originctl verify" can settle the
// README checklist's "verify" items from it. Not app parity: a
// development aid of Nightglass's own.

// Recording is the "recording" event and Recording's answer: Active while
// frames are written to Path; once stopped, Path is the file last written.
type Recording struct {
	Path   string
	Active bool
}

// sessionRecorder holds the recording. Every connection's Client.Trace is
// its frame method, so a recording starts and stops mid-connection without
// touching the client (its Trace is read unlocked on the read loop).
type sessionRecorder struct {
	cur  atomic.Pointer[recordFile]
	last string // the file last recorded, for CheckRecording
	mu   sync.Mutex
}

type recordFile struct {
	f     *os.File
	write func(out bool, frame []byte)
}

// frame is the Client.Trace hook.
func (r *sessionRecorder) frame(out bool, b []byte) {
	if c := r.cur.Load(); c != nil {
		c.write(out, b)
	}
}

// start records into path, appending to it, or into a new file named after
// path (openNew's numbering) when fresh is set. Already recording, it does
// nothing.
func (r *sessionRecorder) start(path string, fresh bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur.Load() != nil {
		return nil
	}
	var f *os.File
	var err error
	if fresh {
		f, err = openNew(strings.TrimSuffix(path, ".jsonl"), ".jsonl")
	} else {
		f, err = os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	}
	if err != nil {
		return err
	}
	r.cur.Store(&recordFile{f: f, write: origin.NewTrace(f)})
	r.last = f.Name()
	slog.Info("recording the Origin's frames", "file", f.Name())

	return nil
}

// stop ends the recording; a frame still being written goes nowhere (its
// error is dropped, as every recording error).
func (r *sessionRecorder) stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.cur.Swap(nil)
	if c == nil {
		return nil
	}
	slog.Info("recording stopped", "file", c.f.Name())

	return c.f.Close()
}

func (r *sessionRecorder) state() Recording {
	r.mu.Lock()
	defer r.mu.Unlock()

	return Recording{Path: r.last, Active: r.cur.Load() != nil}
}

// errNoRecording is CheckRecording's refusal before anything was recorded.
var errNoRecording = errors.New("Record Session: nothing has been recorded yet")

// Recording reports whether a session is being recorded, and where.
func (a *App) Recording() Recording { return a.rec.state() }

// StartRecording records every frame of this and later connections into a
// new Nightglass-recording-<time>.jsonl in SaveDir, until StopRecording or
// the app quits.
func (a *App) StartRecording() (Recording, error) {
	dir := a.Settings().SaveDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Recording{}, err
	}
	name := filepath.Join(dir, "Nightglass-recording-"+a.now().Format("20060102-150405")+".jsonl")
	if err := a.rec.start(name, true); err != nil {
		return Recording{}, err
	}
	st := a.rec.state()
	a.emit("recording", st)

	return st, nil
}

// StopRecording ends the recording and returns the file it was saved in.
func (a *App) StopRecording() (Recording, error) {
	err := a.rec.stop()
	st := a.rec.state()
	a.emit("recording", st)
	if err != nil {
		return st, err
	}
	a.emit("toast", Toast{toastInfo, "Saved " + st.Path})

	return st, nil
}

// CheckRecording runs "originctl verify" over the file last recorded (only
// that one: the frontend names no path), as far as it has been written.
func (a *App) CheckRecording() ([]verify.Finding, error) {
	path := a.rec.state().Path
	if path == "" {
		return nil, errNoRecording
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := origin.ReadTrace(f)
	if err != nil {
		return nil, err
	}

	return verify.Check(entries), nil
}
