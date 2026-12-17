// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package control

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dkorunic/nightglass/origin"
	"github.com/dkorunic/nightglass/origin/fake"
	"github.com/dkorunic/nightglass/origin/verify"
)

// readRecording reads a recording as far as it has been written.
func readRecording(t *testing.T, path string) []origin.TraceEntry {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	entries, err := origin.ReadTrace(f)
	if err != nil {
		t.Fatal(err)
	}

	return entries
}

// has reports whether entries hold dest/cmd sent (out) or its reply.
func has(entries []origin.TraceEntry, out bool, key string) bool {
	for _, e := range entries {
		m, _ := e.Message()
		if e.Out() == out && ((out && m.Destination+"/"+m.Command == key) || (!out && m.Key() == key)) {
			return true
		}
	}

	return false
}

// Record Session starts and stops mid-connection, into a new file in the
// save folder, leaves the Wi-Fi password out, and the recording can be
// checked from the app.
func TestRecordSession(t *testing.T) {
	a, rec, s := connected(t)
	if st := a.Recording(); st.Active || st.Path != "" {
		t.Fatalf("recording before start: %+v", st)
	}
	if _, err := a.CheckRecording(); err == nil {
		t.Error("checked a recording that does not exist")
	}
	st, err := a.StartRecording()
	if err != nil {
		t.Fatal(err)
	}
	dir := a.Settings().SaveDir
	if !st.Active || filepath.Dir(st.Path) != dir || !strings.HasPrefix(filepath.Base(st.Path), "Nightglass-recording-") ||
		filepath.Ext(st.Path) != ".jsonl" {
		t.Errorf("started %+v", st)
	}
	rec.wait(t, "recording", func(d any) bool { return d.(Recording).Active })
	if again, err := a.StartRecording(); err != nil || again.Path != st.Path {
		t.Errorf("a second start: %+v %v", again, err)
	}
	if err := a.JoinWiFi("Cafe", "longenough", true); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Wait(fake.Is("Network", "AddWiFiNetwork"), 2*time.Second); !ok {
		t.Fatal("no AddWiFiNetwork")
	}
	c, _ := a.cl()
	if _, err := c.Send(t.Context(), "Focuser", "GetPositionLimits", nil); err != nil {
		t.Fatal(err)
	}
	stopped, err := a.StopRecording()
	if err != nil || stopped.Active || stopped.Path != st.Path {
		t.Fatalf("stopped %+v %v", stopped, err)
	}
	rec.wait(t, "toast", func(d any) bool { return d.(Toast).Message == "Saved "+st.Path })
	b, err := os.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "longenough") || !strings.Contains(string(b), origin.Redacted) {
		t.Error("the Wi-Fi password was recorded")
	}
	entries := readRecording(t, st.Path)
	if !has(entries, true, "Network/AddWiFiNetwork") || !has(entries, false, "Focuser/GetPositionLimits") {
		t.Errorf("recording lacks the session's frames (%d entries)", len(entries))
	}
	// Stopped, nothing more is written.
	n := len(entries)
	if _, err := c.Send(t.Context(), "Focuser", "GetPositionLimits", nil); err != nil {
		t.Fatal(err)
	}
	if got := len(readRecording(t, st.Path)); got != n {
		t.Errorf("%d entries after stopping, want %d", got, n)
	}
	fs, err := a.CheckRecording()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if f.Check == "focuser-limits" && f.Verdict != verify.Pass {
			t.Errorf("focuser-limits %s %s", f.Verdict, f.Summary)
		}
	}
	// A new recording is a new file.
	next, err := a.StartRecording()
	if err != nil || next.Path == st.Path {
		t.Errorf("next recording %+v %v", next, err)
	}
	_, _ = a.StopRecording()
}

// NIGHTGLASS_RECORD records from the start, appending to the file named.
func TestRecordEnvironment(t *testing.T) {
	file := filepath.Join(tempDir(t), "session.jsonl")
	if err := os.WriteFile(file, []byte(`{"t":"2026-12-17T20:00:00Z","dir":"in","frame":{"Command":"GetStatus","Source":"Mount"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NIGHTGLASS_RECORD", file)
	a, _, s := connected(t)
	t.Cleanup(func() { _ = a.rec.stop() })
	if st := a.Recording(); !st.Active || st.Path != file {
		t.Errorf("state %+v", st)
	}
	if _, ok := s.Wait(fake.Is("Network", "SetRegulatoryDomain"), 2*time.Second); !ok {
		t.Fatal("no SetRegulatoryDomain")
	}
	time.Sleep(100 * time.Millisecond) // its response
	entries := readRecording(t, file)
	if entries[0].Time.Year() != 2026 || entries[0].Time.Hour() != 20 {
		t.Errorf("the earlier session was not kept: %+v", entries[0])
	}
	if !has(entries, true, "Network/SetRegulatoryDomain") || !has(entries, false, "Network/SetRegulatoryDomain") {
		t.Errorf("recording lacks SetRegulatoryDomain (%d entries)", len(entries))
	}
}

func TestRecordUnwritable(t *testing.T) {
	t.Setenv("NIGHTGLASS_RECORD", filepath.Join(tempDir(t), "missing", "session.jsonl"))
	a, _ := newApp(t)
	if w := a.Warnings(); len(w) != 1 || !strings.HasPrefix(w[0], "Recording: ") {
		t.Errorf("warnings %q", w)
	}
	if a.Recording().Active {
		t.Error("recording without a file")
	}
}
