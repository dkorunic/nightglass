// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dkorunic/nightglass/origin"
)

// -record appends the session, and verify reads it back: status asks for
// the focuser's limits, which the fake answers.
func TestRecordAndVerify(t *testing.T) {
	defer func(d time.Duration) { recordSettle = d }(recordSettle)
	recordSettle = 0
	s := newFake(t)
	file := filepath.Join(t.TempDir(), "session.jsonl")
	for range 2 { // a second session appends
		if code, _, errs := ctl(t, s, "-record", file, "status"); code != 0 {
			t.Fatalf("status: %d %s", code, errs)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), `"dir":"out"`); n < 2*len(origin.StatusQueries) {
		t.Errorf("%d frames sent, want both sessions' status queries", n)
	}
	var out, errb bytes.Buffer
	code := run(context.Background(), []string{"verify", file}, &out, &errb)
	if code != 0 || !strings.Contains(out.String(), "PASS   focuser-limits") ||
		!strings.Contains(out.String(), "PASS   commands") {
		t.Errorf("verify: %d\n%s%s", code, out.String(), errb.String())
	}
}

func TestVerifyErrors(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"verify"}, &out, &errb); code != 2 {
		t.Errorf("no files: %d", code)
	}
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	if err := os.WriteFile(bad, []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run(context.Background(), []string{"verify", bad}, &out, &errb); code != 1 ||
		!strings.Contains(errb.String(), "line 1") {
		t.Errorf("bad file: %d %s", code, errb.String())
	}
}
