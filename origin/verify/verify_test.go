// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dkorunic/nightglass/origin"
	"github.com/dkorunic/nightglass/origin/fake"
)

// rec builds a recording frame by frame, one second apart unless moved on.
type rec struct {
	t       time.Time
	entries []origin.TraceEntry
	seq     int
}

func newRec() *rec { return &rec{t: time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC)} }

func (r *rec) wait(d time.Duration) { r.t = r.t.Add(d) }

func (r *rec) add(out bool, fields map[string]any) {
	b, _ := json.Marshal(fields)
	dir := "in"
	if out {
		dir = "out"
	}
	r.entries = append(r.entries, origin.TraceEntry{Time: r.t, Dir: dir, Frame: b})
	r.t = r.t.Add(time.Second)
}

// cmd sends dest/cmd and returns its SequenceID.
func (r *rec) cmd(dest, cmd string, p map[string]any) int {
	r.seq++
	f := map[string]any{"Command": cmd, "Destination": dest, "SequenceID": r.seq, "Source": origin.Source, "Type": "Command"}
	for k, v := range p {
		f[k] = v
	}
	r.add(true, f)

	return r.seq
}

func (r *rec) reply(module, cmd string, seq, code int, p map[string]any) {
	f := map[string]any{
		"Command": cmd, "Destination": origin.Source, "SequenceID": seq, "Source": module,
		"Type": "Response", "ErrorCode": code, "ErrorMessage": "",
	}
	for k, v := range p {
		f[k] = v
	}
	r.add(false, f)
}

func rad(d float64) float64 { return d * math.Pi / 180 }

// mount records a Mount/GetStatus notification at alt/azm and RA/Dec.
func (r *rec) mount(alt, azm, ra, dec float64, moving bool) {
	r.add(false, map[string]any{
		"Command": "GetStatus", "Destination": "All", "SequenceID": 0, "Source": "Mount", "Type": "Notification",
		"Alt": rad(alt), "Azm": rad(azm), "Ra": rad(ra), "Dec": rad(dec), "IsTrackingMovingTarget": moving,
	})
}

func find(t *testing.T, fs []Finding, check string) Finding {
	t.Helper()
	for _, f := range fs {
		if f.Check == check {
			return f
		}
	}
	t.Fatalf("no %s finding", check)

	return Finding{}
}

func TestEmptyRecordingHasNoData(t *testing.T) {
	for _, f := range Check(nil) {
		if f.Verdict != NoData {
			t.Errorf("%s: %s %s", f.Check, f.Verdict, f.Summary)
		}
	}
}

func TestSlewSigns(t *testing.T) {
	r := newRec()
	r.mount(30, 359.9, 10, 20, false)
	r.cmd("Mount", "Slew", map[string]any{"AltRate": 0, "AzmRate": 5})
	r.mount(30, 0.4, 10, 20, false) // through north: +0.5°, not −359.5°
	r.cmd("Mount", "Slew", map[string]any{"AltRate": 0, "AzmRate": 0})
	r.mount(30, 0.5, 10, 20, false)
	r.wait(10 * time.Second)
	r.cmd("Mount", "Slew", map[string]any{"AltRate": 4, "AzmRate": 0})
	r.mount(29, 0.5, 10, 20, false) // altitude went down: opposite
	r.cmd("Mount", "Slew", map[string]any{"AltRate": 0, "AzmRate": 0})
	fs := Check(r.entries)
	if f := find(t, fs, "slew-azimuth"); f.Verdict != Pass {
		t.Errorf("azimuth %s: %s %q", f.Verdict, f.Summary, f.Detail)
	}
	if f := find(t, fs, "slew-altitude"); f.Verdict != Fail {
		t.Errorf("altitude %s: %s %q", f.Verdict, f.Summary, f.Detail)
	}
	if !Failed(fs) {
		t.Error("Failed false")
	}
}

func TestSlewTooSmallIsNoData(t *testing.T) {
	r := newRec()
	r.mount(30, 100, 10, 20, false)
	r.cmd("Mount", "Slew", map[string]any{"AltRate": 0, "AzmRate": 1})
	r.cmd("Mount", "Slew", map[string]any{"AltRate": 0, "AzmRate": 0})
	r.mount(30, 100.01, 10, 20, false)
	if f := find(t, Check(r.entries), "slew-azimuth"); f.Verdict != NoData || !strings.Contains(f.Detail[0], "too little") {
		t.Errorf("%s %q", f.Verdict, f.Detail)
	}
}

func TestCommandsRefused(t *testing.T) {
	r := newRec()
	r.reply("Mount", "GotoRaDec", r.cmd("Mount", "GotoRaDec", nil), -78, nil)  // busy: an ordinary refusal
	r.reply("Optics", "GetStatus", r.cmd("Optics", "GetStatus", nil), -1, nil) // expected on an Origin
	f := find(t, Check(r.entries), "commands")
	if f.Verdict != Pass || len(f.Detail) != 2 {
		t.Errorf("%s %q", f.Verdict, f.Detail)
	}
	r.reply("Mount", "Slue", r.cmd("Mount", "Slue", nil), -2, nil)
	if f := find(t, Check(r.entries), "commands"); f.Verdict != Fail || !strings.Contains(f.Detail[0], "Mount/Slue") {
		t.Errorf("%s %q", f.Verdict, f.Detail)
	}
}

func TestRegulatoryDomainAndFocuserLimits(t *testing.T) {
	r := newRec()
	r.reply("Network", "SetRegulatoryDomain", r.cmd("Network", "SetRegulatoryDomain", map[string]any{"CountryCode": "HR"}), 0, nil)
	r.reply("Focuser", "GetPositionLimits", r.cmd("Focuser", "GetPositionLimits", nil), 0, map[string]any{"Min": 1000, "Max": 35000})
	fs := Check(r.entries)
	if f := find(t, fs, "regulatory-domain"); f.Verdict != Pass || f.Detail[0] != "HR: accepted" {
		t.Errorf("%s %q", f.Verdict, f.Detail)
	}
	if f := find(t, fs, "focuser-limits"); f.Verdict != Pass || !strings.Contains(f.Summary, `"Max":35000`) {
		t.Errorf("%s %s", f.Verdict, f.Summary)
	}
	r.reply("Network", "SetRegulatoryDomain", r.cmd("Network", "SetRegulatoryDomain", map[string]any{"CountryCode": "XX"}), -5, nil)
	if f := find(t, Check(r.entries), "regulatory-domain"); f.Verdict != Fail {
		t.Errorf("%s %q", f.Verdict, f.Detail)
	}
}

func TestCenterHereMapping(t *testing.T) {
	r := newRec()
	alt, azm := 40.0, 120.0
	r.mount(alt, azm, 50, 30, false)
	center := func(x, y, dAzm, dAlt float64) {
		r.cmd("TaskController", "RunCenterTarget", map[string]any{"OffsetX": x, "OffsetY": y})
		alt, azm = alt+dAlt, azm+dAzm
		r.mount(alt, azm, 50, 30, false)
		r.wait(5 * time.Second)
	}
	center(0.8, 0.2, 0.3, 0.2) // right and up: azimuth up, altitude up
	center(0.2, 0.9, -0.3, -0.2)
	center(0.8, 0.5, 0.3, 0.01) // altitude drift below the noise: no vote
	f := find(t, Check(r.entries), "center-here")
	if f.Verdict != Info || !strings.Contains(f.Summary, "right→azimuth same sign ×3") ||
		!strings.Contains(f.Summary, "down→altitude opposite sign ×2") || len(f.Detail) != 3 {
		t.Errorf("%s %s %q", f.Verdict, f.Summary, f.Detail)
	}
	center(0.8, 0.5, -0.3, 0) // the other way this time: mixed, still only data
	if f := find(t, Check(r.entries), "center-here"); f.Verdict != Info ||
		!strings.Contains(f.Summary, "right→azimuth mixed (3 same, 1 opposite)") {
		t.Errorf("%s %s", f.Verdict, f.Summary)
	}
}

func TestTargetTrack(t *testing.T) {
	r := newRec()
	jd := julian(r.t)
	pts := []any{}
	for i := range 16 { // RA moves 0.01° a minute
		pts = append(pts, map[string]any{"Ra": rad(100 + 0.01*float64(i)), "Dec": rad(20), "JulianDate": jd + float64(i)/1440})
	}
	r.cmd("TaskController", "RunImaging", map[string]any{"TargetTrack": pts})
	r.mount(50, 180, 100, 20, true) // within the first minute: skipped
	r.wait(2 * time.Minute)
	r.mount(50, 180, 100.02+0.05, 20, true) // 3′ off
	f := find(t, Check(r.entries), "target-track")
	if f.Verdict != Pass || !strings.Contains(f.Detail[0], "1 places") {
		t.Errorf("%s %s %q", f.Verdict, f.Summary, f.Detail)
	}
	r.mount(50, 180, 100.5, 20, true) // 28′ off
	if f := find(t, Check(r.entries), "target-track"); f.Verdict != Fail {
		t.Errorf("%s %s", f.Verdict, f.Summary)
	}
}

func TestPolarAlignChanges(t *testing.T) {
	r := newRec()
	for _, e := range [][2]float64{{0.01, -0.02}, {0.01, -0.02}, {0.005, -0.01}} {
		r.add(false, map[string]any{
			"Command": "GetStatus", "Source": "TaskController", "Type": "Notification", "State": "POLAR_ALIGN",
			"PolarAlignInfo": map[string]any{"AzimuthError": e[0], "AltitudeError": e[1]},
		})
	}
	f := find(t, Check(r.entries), "polar-align")
	if f.Verdict != Info || len(f.Detail) != 2 || !strings.HasPrefix(f.Summary, "3 statuses, 2 changes") {
		t.Errorf("%s %s %q", f.Verdict, f.Summary, f.Detail)
	}
}

func TestStatusFields(t *testing.T) {
	r := newRec()
	r.add(false, map[string]any{
		"Command": "GetStatus", "Source": "Focuser", "Type": "Notification",
		"Position": 5000, "Velocity": 0, "IsMoveToOver": true, "Temperature": 4.5,
	})
	f := find(t, Check(r.entries), "status-fields")
	want := []string{
		"Focuser/GetStatus never reported (read as zero): IsCalibrationComplete",
		"Focuser/GetStatus reported, not read: Temperature",
	}
	if f.Verdict != Info || strings.Join(f.Detail, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s %q", f.Verdict, f.Detail)
	}
}

// A Client with Trace records both ways, and the recording reads back.
func TestClientRecording(t *testing.T) {
	s, err := fake.New("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var buf lockedBuffer
	c := origin.New(s.Host())
	c.PollInterval = -1
	c.Trace = origin.NewTrace(&buf)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = c.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for !c.Connected() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := c.Send(ctx, "Focuser", "GetPositionLimits", nil); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-done
	entries, err := origin.ReadTrace(strings.NewReader(buf.String()))
	if err != nil {
		t.Fatal(err)
	}
	var out, in bool
	for _, e := range entries {
		m, ok := e.Message()
		if !ok {
			t.Errorf("unreadable frame %s", e.Frame)

			continue
		}
		out = out || (e.Out() && m.Command == "GetPositionLimits")
		in = in || (!e.Out() && m.Key() == "Focuser/GetPositionLimits")
	}
	if !out || !in {
		t.Errorf("sent %v received %v in %d entries", out, in, len(entries))
	}
	if f := find(t, Check(entries), "focuser-limits"); f.Verdict != Pass {
		t.Errorf("%s %s", f.Verdict, f.Summary)
	}
}

// lockedBuffer is written by the connect-time status queries, which may
// still be under way when the test reads it.
type lockedBuffer struct {
	b  bytes.Buffer
	mu sync.Mutex
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.b.String()
}

// Recordings from real telescopes, committed under testdata/, keep their
// verdicts: a change that turns one into a FAIL is caught here.
func TestRecordings(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "*.jsonl"))
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := origin.ReadTrace(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range Check(entries) {
				if f.Verdict == Fail {
					t.Errorf("%s: %s\n\t%s", f.Check, f.Summary, strings.Join(f.Detail, "\n\t"))
				}
			}
		})
	}
}
