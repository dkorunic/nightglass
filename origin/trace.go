// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package origin

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// TraceEntry is one frame of a recorded session: when it was sent or
// received, which way, and the frame as it went over the wire. A recording
// is JSON Lines, one entry per line ({"t":…,"dir":"out"|"in","frame":{…}}),
// so sessions at a real telescope can be appended to and committed as test
// fixtures (origin/verify reads them).
type TraceEntry struct {
	Time  time.Time       `json:"t"`
	Dir   string          `json:"dir"`
	Frame json.RawMessage `json:"frame"`
}

// Out reports whether the entry was sent to the telescope.
func (e TraceEntry) Out() bool { return e.Dir == "out" }

// Message is the entry's frame with its header read; ok is false for a
// frame that is not a JSON object.
func (e TraceEntry) Message() (Message, bool) {
	m, err := parse(e.Frame)

	return m, err == nil
}

// Redacted replaces every secret in a recording.
const Redacted = "[redacted]"

// NewTrace returns a Client.Trace hook that appends each frame to w as a
// TraceEntry line. Secrets are left out: any string under a key naming a
// password (Network/AddWiFiNetwork's and SetDirectConnectPassword's
// Password) is recorded as Redacted, so a recording can be shared. It is
// safe for concurrent use; write errors are dropped, as a recording must
// never disturb the session.
func NewTrace(w io.Writer) func(out bool, frame []byte) {
	var mu sync.Mutex

	return func(out bool, frame []byte) {
		dir := "in"
		if out {
			dir = "out"
		}
		raw := json.RawMessage(frame)
		if !json.Valid(frame) { // a malformed frame is kept, as a JSON string
			raw, _ = json.Marshal(string(frame))
		} else if r, ok := redact(frame); ok {
			raw = r
		}
		b, err := json.Marshal(TraceEntry{Time: time.Now(), Dir: dir, Frame: raw})
		if err != nil {
			return
		}
		mu.Lock()
		_, _ = w.Write(append(b, '\n'))
		mu.Unlock()
	}
}

// ReadTrace reads a recording written by NewTrace. Blank lines are skipped.
func ReadTrace(r io.Reader) ([]TraceEntry, error) {
	var out []TraceEntry
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for n := 1; sc.Scan(); n++ {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var e TraceEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return out, fmt.Errorf("line %d: %w", n, err)
		}
		out = append(out, e)
	}

	return out, sc.Err()
}

// redact returns frame with every secret replaced, and whether there was
// one; most frames have none and are kept byte for byte.
func redact(frame []byte) (json.RawMessage, bool) {
	if !strings.Contains(strings.ToLower(string(frame)), "password") {
		return nil, false
	}
	var v any
	if json.Unmarshal(frame, &v) != nil || !scrub(v) {
		return nil, false
	}
	b, err := json.Marshal(v)

	return b, err == nil
}

// scrub replaces, in place, string values under password keys at any depth.
func scrub(v any) bool {
	changed := false
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && s != "" && strings.Contains(strings.ToLower(k), "password") {
				t[k] = Redacted
				changed = true
			} else if scrub(x) {
				changed = true
			}
		}
	case []any:
		for _, x := range t {
			changed = scrub(x) || changed
		}
	}

	return changed
}
