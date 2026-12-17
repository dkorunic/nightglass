// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package origin

import (
	"bytes"
	"strings"
	"testing"
)

// A recording never holds a Wi-Fi password, whichever way it went; the
// flags about passwords (HasConfiguredPassword) are kept.
func TestTraceRedactsPasswords(t *testing.T) {
	var buf bytes.Buffer
	tr := NewTrace(&buf)
	tr(true, []byte(`{"Command":"AddWiFiNetwork","Destination":"Network","Ssid":"home","Password":"hunter2hunter2"}`))
	tr(true, []byte(`{"Command":"SetDirectConnectPassword","Destination":"Network","Password":"s3cret-pass"}`))
	tr(false, []byte(`{"Command":"GetStatus","Source":"Network","Networks":[{"Ssid":"x","WifiPassword":"nested-secret","HasConfiguredPassword":true}]}`))
	tr(false, []byte(`{"Command":"GetStatus","Source":"Mount","Alt":0.5}`))
	out := buf.String()
	for _, secret := range []string{"hunter2hunter2", "s3cret-pass", "nested-secret"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q recorded:\n%s", secret, out)
		}
	}
	entries, err := ReadTrace(&buf)
	if err != nil || len(entries) != 4 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	if !strings.Contains(string(entries[0].Frame), `"Ssid":"home"`) || !strings.Contains(string(entries[2].Frame), `"HasConfiguredPassword":true`) {
		t.Errorf("redaction dropped other fields: %s / %s", entries[0].Frame, entries[2].Frame)
	}
	if string(entries[3].Frame) != `{"Command":"GetStatus","Source":"Mount","Alt":0.5}` {
		t.Errorf("a frame without secrets changed: %s", entries[3].Frame)
	}
}
