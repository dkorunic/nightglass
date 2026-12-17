// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

// Package verify reads a session recorded at a real Origin (origin.NewTrace:
// "originctl -record FILE", or NIGHTGLASS_RECORD for the GUI) and answers
// the README hardware checklist's "verify" items that the frames alone can
// settle: which way a slew rate turns the mount, whether the Origin accepts
// a command, how closely a TargetTrack is followed. Items only a person at
// the telescope can judge (the polar alignment knobs, where a recentred star
// ends up) are reported as data, with the verdict left to them.
//
// Recordings committed under testdata/ are regression fixtures: the test
// fails when a check over one of them FAILs.
package verify

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dkorunic/nightglass/origin"
)

// Verdict is a check's outcome.
type Verdict string

// Verdicts: Info is data for a person to judge, NoData a check the
// recording has nothing for.
const (
	Pass   Verdict = "PASS"
	Fail   Verdict = "FAIL"
	Info   Verdict = "INFO"
	NoData Verdict = "NODATA"
)

// Finding is one check over a recording.
type Finding struct {
	Check   string
	Verdict Verdict
	Summary string
	Detail  []string
}

// frame is one recorded frame with its header read.
type frame struct {
	at     time.Time
	fields map[string]any
	msg    origin.Message
	out    bool
}

// mount is one error-free Mount/GetStatus, angles in degrees.
type mount struct {
	at                   time.Time
	alt, azm, ra, dec    float64
	trackingMovingTarget bool
}

type session struct {
	frames []frame
	mounts []mount
}

// Check runs every check over a recording, in a fixed order.
func Check(entries []origin.TraceEntry) []Finding {
	s := load(entries)

	return []Finding{
		s.refused(),
		s.regulatoryDomain(),
		s.focuserLimits(),
		s.slew("slew-azimuth", "AzmRate", "AltRate", func(m mount) float64 { return m.azm }),
		s.slew("slew-altitude", "AltRate", "AzmRate", func(m mount) float64 { return m.alt }),
		s.centerHere(),
		s.targetTrack(),
		s.polarAlign(),
		s.statusFields(),
	}
}

// Failed reports whether any finding failed.
func Failed(fs []Finding) bool {
	return slices.ContainsFunc(fs, func(f Finding) bool { return f.Verdict == Fail })
}

func load(entries []origin.TraceEntry) *session {
	s := &session{}
	for _, e := range entries {
		m, ok := e.Message()
		if !ok {
			continue
		}
		f := frame{at: e.Time, msg: m, out: e.Out(), fields: m.Fields()}
		s.frames = append(s.frames, f)
		if f.out || m.Key() != "Mount/GetStatus" || m.ErrorCode != 0 {
			continue
		}
		var st origin.MountStatus
		if m.Decode(&st) != nil {
			continue
		}
		s.mounts = append(s.mounts, mount{
			at: e.Time, alt: deg(st.Alt), azm: deg(st.Azm), ra: deg(st.Ra), dec: deg(st.Dec),
			trackingMovingTarget: st.IsTrackingMovingTarget,
		})
	}
	// Frames are recorded as they happen, but concurrent senders may land
	// a hair out of order.
	sort.SliceStable(s.frames, func(i, j int) bool { return s.frames[i].at.Before(s.frames[j].at) })
	sort.SliceStable(s.mounts, func(i, j int) bool { return s.mounts[i].at.Before(s.mounts[j].at) })

	return s
}

func deg(r float64) float64 { return r * 180 / math.Pi }

// response is the Response to the command at s.frames[i]: the first
// later frame of the same SequenceID from its module, or ok false. A new
// connection restarts SequenceIDs, so the first match after it wins.
func (s *session) response(i int) (origin.Message, bool) {
	cmd := s.frames[i].msg
	for _, f := range s.frames[i+1:] {
		m := f.msg
		if !f.out && m.Type == origin.TypeResponse && m.SequenceID == cmd.SequenceID &&
			m.Command == cmd.Command && m.Module() == cmd.Destination {
			return m, true
		}
	}

	return origin.Message{}, false
}

// commands returns the indexes of sent dest/cmd frames.
func (s *session) commands(dest, cmd string) []int {
	var out []int
	for i, f := range s.frames {
		if f.out && f.msg.Destination == dest && f.msg.Command == cmd {
			out = append(out, i)
		}
	}

	return out
}

// mountAt is the newest mount status at or before t.
func (s *session) mountAt(t time.Time) (mount, bool) {
	i := sort.Search(len(s.mounts), func(i int) bool { return s.mounts[i].at.After(t) })
	if i == 0 {
		return mount{}, false
	}

	return s.mounts[i-1], true
}

// refused lists every command the Origin did not know (-1 unknown module,
// -2 unknown command: a misspelt or missing command, which origin/fake
// would have refused too if its list were right). Optics is expected: an
// Origin has fixed optics and refuses the whole module, which is how the
// GUI decides to hide its Optics tab. Other errors (busy, not aligned) are
// ordinary refusals and only counted.
func (s *session) refused() Finding {
	f := Finding{Check: "commands"}
	unknown, other := map[string]int{}, map[string]int{}
	sent := 0
	for i, fr := range s.frames {
		if !fr.out {
			continue
		}
		sent++
		r, ok := s.response(i)
		if !ok || r.ErrorCode == 0 {
			continue
		}
		key := fmt.Sprintf("%s/%s: %d %s", fr.msg.Destination, fr.msg.Command, r.ErrorCode, r.ErrorMessage)
		if (r.ErrorCode == -1 || r.ErrorCode == -2) && fr.msg.Destination != "Optics" {
			unknown[key]++
		} else {
			other[key]++
		}
	}
	if sent == 0 {
		f.Verdict, f.Summary = NoData, "no commands recorded"

		return f
	}
	for _, k := range sortedKeys(unknown) {
		f.Detail = append(f.Detail, fmt.Sprintf("unknown to the Origin: %s (×%d)", k, unknown[k]))
	}
	for _, k := range sortedKeys(other) {
		f.Detail = append(f.Detail, fmt.Sprintf("refused: %s (×%d)", k, other[k]))
	}
	if len(unknown) > 0 {
		f.Verdict, f.Summary = Fail, fmt.Sprintf("%d command(s) the Origin does not know", len(unknown))
	} else {
		f.Verdict, f.Summary = Pass, fmt.Sprintf("the Origin knew all %d commands sent", sent)
	}

	return f
}

func sortedKeys(m map[string]int) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)

	return ks
}

// regulatoryDomain is checklist item 13: Network/SetRegulatoryDomain is
// accepted.
func (s *session) regulatoryDomain() Finding {
	f := Finding{Check: "regulatory-domain"}
	ok, failed := 0, 0
	for _, i := range s.commands("Network", "SetRegulatoryDomain") {
		cc, _ := s.frames[i].fields["CountryCode"].(string)
		r, answered := s.response(i)
		switch {
		case !answered:
			f.Detail = append(f.Detail, fmt.Sprintf("%s: no response", cc))
		case r.ErrorCode != 0:
			failed++
			f.Detail = append(f.Detail, fmt.Sprintf("%s: error %d %s", cc, r.ErrorCode, r.ErrorMessage))
		default:
			ok++
			f.Detail = append(f.Detail, cc+": accepted")
		}
	}
	switch {
	case failed > 0:
		f.Verdict, f.Summary = Fail, "the Origin refused SetRegulatoryDomain"
	case ok > 0:
		f.Verdict, f.Summary = Pass, "the Origin accepted SetRegulatoryDomain"
	default:
		f.Verdict, f.Summary = NoData, "no answered SetRegulatoryDomain (the GUI sends it on connect)"
	}

	return f
}

// focuserLimits is checklist item 6: Focuser/GetPositionLimits answers.
func (s *session) focuserLimits() Finding {
	f := Finding{Check: "focuser-limits"}
	for _, i := range s.commands("Focuser", "GetPositionLimits") {
		r, ok := s.response(i)
		if !ok {
			continue
		}
		if r.ErrorCode != 0 {
			f.Verdict, f.Summary = Fail, fmt.Sprintf("error %d %s", r.ErrorCode, r.ErrorMessage)

			return f
		}
		f.Verdict, f.Summary = Pass, "answered: "+payload(r)

		return f
	}
	f.Verdict, f.Summary = NoData, "no answered Focuser/GetPositionLimits"

	return f
}

// header keys are left out of payload.
var header = map[string]bool{
	"Command": true, "Destination": true, "SequenceID": true, "Source": true,
	"Type": true, "ErrorCode": true, "ErrorMessage": true,
}

// payload is a frame's payload fields as compact JSON, keys sorted.
func payload(m origin.Message) string {
	p := map[string]any{}
	for k, v := range m.Fields() {
		if !header[k] {
			p[k] = v
		}
	}
	b, _ := json.Marshal(p) // map keys marshal sorted

	return string(b)
}

// slewSettle is how long after a stop the mount status may still be
// catching up with where the mount stopped.
const slewSettle = 3 * time.Second

// minMove is the smallest change, in degrees, a slew check counts: below
// it a short slow slew is lost in tracking and encoder noise.
const minMove = 0.05

// slew is checklist item 4: a positive rate on one axis (the other at 0)
// moves that axis up. Each Mount/Slew starting a move is compared with the
// mount's place just before it and once the next Slew (the stop) has
// settled.
func (s *session) slew(check, rate, other string, axis func(mount) float64) Finding {
	f := Finding{Check: check}
	agree, disagree := 0, 0
	slews := s.commands("Mount", "Slew")
	for n, i := range slews {
		r, _ := s.frames[i].fields[rate].(float64)
		o, _ := s.frames[i].fields[other].(float64)
		if r == 0 || o != 0 {
			continue
		}
		t0 := s.frames[i].at
		end := t0.Add(time.Minute)
		if n+1 < len(slews) {
			end = s.frames[slews[n+1]].at.Add(slewSettle)
			if n+2 < len(slews) && s.frames[slews[n+2]].at.Before(end) {
				end = s.frames[slews[n+2]].at
			}
		}
		before, ok1 := s.mountAt(t0)
		after, ok2 := s.mountAt(end)
		if !ok1 || !ok2 || !after.at.After(t0) {
			f.Detail = append(f.Detail, fmt.Sprintf("%s %s=%+g: no mount status around it", t0.Format("15:04:05"), rate, r))

			continue
		}
		d := axis(after) - axis(before)
		if check == "slew-azimuth" {
			d = math.Remainder(d, 360)
		}
		line := fmt.Sprintf("%s %s=%+g moved %+.3f°", t0.Format("15:04:05"), rate, r, d)
		switch {
		case math.Abs(d) < minMove:
			line += " (too little to tell)"
		case (d > 0) == (r > 0):
			agree++
		default:
			disagree++
			line += " (opposite)"
		}
		f.Detail = append(f.Detail, line)
	}
	what := map[string]string{"AzmRate": "azimuth", "AltRate": "altitude"}[rate]
	switch {
	case disagree > 0:
		f.Verdict = Fail
		f.Summary = fmt.Sprintf("+%s turned %s down in %d of %d slews", rate, what, disagree, agree+disagree)
	case agree > 0:
		f.Verdict = Pass
		f.Summary = fmt.Sprintf("+%s turned %s up in all %d slews", rate, what, agree)
	default:
		f.Verdict = NoData
		f.Summary = fmt.Sprintf("no single-axis %s slew with mount statuses around it", what)
	}

	return f
}

// centerSettle bounds how long a RunCenterTarget may take to move the
// mount: its place is read before the next motion command, or this long
// after.
const centerSettle = 2 * time.Minute

// moves are commands after which the mount's place is no longer a
// recentre's doing.
var moves = map[string]bool{
	"Mount/Slew": true, "Mount/GotoRaDec": true, "Mount/GotoAltAz": true, "Mount/TrackMovingTarget": true,
	"TaskController/RunCenterTarget": true, "TaskController/RunInitialize": true,
	"TaskController/RunImaging": true, "TaskController/PolarAlign": true, "TaskController/HaltTasks": true,
}

// centerNoise is the smallest recentre move, in degrees, that votes on a
// mapping: below it tracking drift (up to 15′ an hour of hour angle) and
// plate-solve scatter can flip the sign.
const centerNoise = 5.0 / 60

// centerHere is checklist item 10 (Reframe, Center Here): the mount's move
// for each RunCenterTarget offset. Which way is right depends on how the
// image is turned on the sky (alt-az on a tripod, RA/Dec on a wedge, and
// field rotation besides), so this only reports the mapping from image
// offset to mount move and how often it held, never a FAIL; a person
// confirms once that the clicked star ends up centred.
func (s *session) centerHere() Finding {
	f := Finding{Check: "center-here"}
	signs := map[string]map[int]int{} // "x→azimuth" → product sign → count
	vote := func(name string, img, move float64) {
		if math.Abs(img) < 0.1 || math.Abs(move) < centerNoise {
			return
		}
		if signs[name] == nil {
			signs[name] = map[int]int{}
		}
		signs[name][sign(img*move)]++
	}
	for _, i := range s.commands("TaskController", "RunCenterTarget") {
		t0 := s.frames[i].at
		x, _ := s.frames[i].fields["OffsetX"].(float64)
		y, _ := s.frames[i].fields["OffsetY"].(float64)
		end := t0.Add(centerSettle)
		for _, g := range s.frames {
			if g.out && g.at.After(t0) && g.at.Before(end) && moves[g.msg.Destination+"/"+g.msg.Command] {
				end = g.at

				break
			}
		}
		before, ok1 := s.mountAt(t0)
		after, ok2 := s.mountAt(end)
		if !ok1 || !ok2 || !after.at.After(t0) {
			f.Detail = append(f.Detail, fmt.Sprintf("%s (%.2f, %.2f): no mount status around it", t0.Format("15:04:05"), x, y))

			continue
		}
		dx, dy := x-0.5, y-0.5
		dAzm, dAlt := math.Remainder(after.azm-before.azm, 360), after.alt-before.alt
		dRA := math.Remainder(after.ra-before.ra, 360) * math.Cos(before.dec*math.Pi/180)
		dDec := after.dec - before.dec
		f.Detail = append(f.Detail, fmt.Sprintf(
			"%s offset right %+.2f down %+.2f → azimuth %+.1f′ altitude %+.1f′, RA %+.1f′ Dec %+.1f′",
			t0.Format("15:04:05"), dx, dy, dAzm*60, dAlt*60, dRA*60, dDec*60))
		vote("right→azimuth", dx, dAzm)
		vote("down→altitude", dy, dAlt)
		vote("right→RA", dx, dRA)
		vote("down→Dec", dy, dDec)
	}
	if len(f.Detail) == 0 {
		f.Verdict, f.Summary = NoData, "no RunCenterTarget recorded"

		return f
	}
	var parts []string
	for _, name := range []string{"right→azimuth", "down→altitude", "right→RA", "down→Dec"} {
		v := signs[name]
		switch {
		case v[1] > 0 && v[-1] > 0:
			parts = append(parts, fmt.Sprintf("%s mixed (%d same, %d opposite)", name, v[1], v[-1]))
		case v[1] > 0:
			parts = append(parts, fmt.Sprintf("%s same sign ×%d", name, v[1]))
		case v[-1] > 0:
			parts = append(parts, fmt.Sprintf("%s opposite sign ×%d", name, v[-1]))
		}
	}
	f.Verdict = Info
	f.Summary = strings.Join(parts, "; ")
	if f.Summary == "" {
		f.Summary = "recentres too small to tell"
	}
	f.Summary += " (confirm once that the clicked star ends up centred)"

	return f
}

func sign(v float64) int {
	if v < 0 {
		return -1
	}

	return 1
}

// trackSettle skips the go-to and first plate solve of a tracked run
// before its places are compared; trackLimit is the largest offset that
// keeps a planet well inside the field (an Origin's is about 1.3° × 0.85°).
const (
	trackSettle = time.Minute
	trackLimit  = 15.0 // arc minutes
)

// targetTrack is checklist item 14: with a TargetTrack sent (RunImaging,
// Mount/TrackMovingTarget) the mount stays on the track's place for the
// time, as the computer's clock gives it (the one the track was made by).
func (s *session) targetTrack() Finding {
	f := Finding{Check: "target-track"}
	var seps []float64
	for i, fr := range s.frames {
		raw, ok := fr.fields["TargetTrack"].([]any)
		if !fr.out || !ok {
			continue
		}
		track := points(raw)
		if len(track) < 2 {
			continue
		}
		end := time.Time{}
		for _, g := range s.frames[i+1:] {
			if g.out && moves[g.msg.Destination+"/"+g.msg.Command] {
				end = g.at

				break
			}
		}
		var these []float64
		moving := false
		for _, m := range s.mounts {
			if m.at.Before(fr.at.Add(trackSettle)) || (!end.IsZero() && m.at.After(end)) {
				continue
			}
			ra, dec, ok := track.at(julian(m.at))
			if !ok {
				continue
			}
			moving = moving || m.trackingMovingTarget
			these = append(these, separation(ra, dec, m.ra, m.dec)*60)
		}
		if len(these) == 0 {
			f.Detail = append(f.Detail, fmt.Sprintf("%s %s/%s: no mount status within the track's span",
				fr.at.Format("15:04:05"), fr.msg.Destination, fr.msg.Command))

			continue
		}
		f.Detail = append(f.Detail, fmt.Sprintf("%s %s/%s: %d places, median %.1f′, worst %.1f′ off the track; IsTrackingMovingTarget %v",
			fr.at.Format("15:04:05"), fr.msg.Destination, fr.msg.Command, len(these), median(these), slices.Max(these), moving))
		seps = append(seps, these...)
	}
	switch {
	case len(seps) == 0:
		f.Verdict, f.Summary = NoData, "no tracked run with mount statuses after its first minute"
	case slices.Max(seps) > trackLimit:
		f.Verdict = Fail
		f.Summary = fmt.Sprintf("the mount strayed %.1f′ from the track (limit %.0f′)", slices.Max(seps), trackLimit)
	default:
		f.Verdict = Pass
		f.Summary = fmt.Sprintf("the mount stayed within %.1f′ of the track", slices.Max(seps))
	}

	return f
}

type trackPoint struct{ ra, dec, jd float64 } // degrees, Julian date

type track []trackPoint

func points(raw []any) track {
	var t track
	for _, p := range raw {
		m, ok := p.(map[string]any)
		if !ok {
			continue
		}
		ra, ok1 := m["Ra"].(float64)
		dec, ok2 := m["Dec"].(float64)
		jd, ok3 := m["JulianDate"].(float64)
		if ok1 && ok2 && ok3 {
			t = append(t, trackPoint{deg(ra), deg(dec), jd})
		}
	}
	sort.Slice(t, func(i, j int) bool { return t[i].jd < t[j].jd })

	return t
}

// at interpolates the track linearly at jd, within its span only.
func (t track) at(jd float64) (float64, float64, bool) {
	for i := 1; i < len(t); i++ {
		a, b := t[i-1], t[i]
		if jd < a.jd || jd > b.jd || b.jd == a.jd {
			continue
		}
		k := (jd - a.jd) / (b.jd - a.jd)

		return a.ra + k*math.Remainder(b.ra-a.ra, 360), a.dec + k*(b.dec-a.dec), true
	}

	return 0, 0, false
}

func julian(t time.Time) float64 {
	return 2440587.5 + float64(t.UnixNano())/86400e9
}

// separation is the angle between two places, degrees.
func separation(ra1, dec1, ra2, dec2 float64) float64 {
	r := math.Pi / 180
	c := math.Sin(dec1*r)*math.Sin(dec2*r) + math.Cos(dec1*r)*math.Cos(dec2*r)*math.Cos((ra1-ra2)*r)

	return math.Acos(min(max(c, -1), 1)) / r
}

func median(v []float64) float64 {
	s := slices.Clone(v)
	slices.Sort(s)

	return s[len(s)/2]
}

// polarAlign is checklist item 12: the PolarAlignInfo errors over the run,
// for comparing with the knobs turned (each change of the errors is
// listed). Only a person knows which knob was turned which way.
func (s *session) polarAlign() Finding {
	f := Finding{Check: "polar-align"}
	type pa struct{ az, alt float64 }
	var last *pa
	n := 0
	for _, fr := range s.frames {
		if fr.out || fr.msg.Key() != "TaskController/GetStatus" || fr.msg.ErrorCode != 0 {
			continue
		}
		var ts origin.TaskStatus
		if fr.msg.Decode(&ts) != nil || ts.PolarAlignInfo == nil {
			continue
		}
		p := pa{ts.PolarAlignInfo.AzimuthError, ts.PolarAlignInfo.AltitudeError}
		n++
		if last != nil && *last == p {
			continue
		}
		last = &p
		f.Detail = append(f.Detail, fmt.Sprintf("%s AzimuthError %+.5g AltitudeError %+.5g", fr.at.Format("15:04:05"), p.az, p.alt))
	}
	if n == 0 {
		f.Verdict, f.Summary = NoData, "no PolarAlignInfo recorded"

		return f
	}
	f.Verdict = Info
	f.Summary = fmt.Sprintf("%d statuses, %d changes: check each change against the knob turned", n, len(f.Detail))

	return f
}

// statusTypes are the payloads Nightglass decodes, by key.
var statusTypes = map[string]any{
	"Mount/GetStatus":          origin.MountStatus{},
	"TaskController/GetStatus": origin.TaskStatus{},
	"Focuser/GetStatus":        origin.FocuserStatus{},
	"Camera/GetCameraInfo":     origin.CameraInfo{},
	"Mount/GetMountConfig":     origin.MountConfig{},
}

// statusFields compares the fields the firmware reports with the ones
// Nightglass reads: a plain (non-pointer) field never reported is read as
// zero, which is a misspelling or a firmware difference; fields reported
// but not read are listed as possible new features. Pointer fields are
// optional by design and only listed.
func (s *session) statusFields() Finding {
	f := Finding{Check: "status-fields"}
	seen := map[string]map[string]bool{}
	for _, fr := range s.frames {
		k := fr.msg.Key()
		if fr.out || fr.msg.ErrorCode != 0 || statusTypes[k] == nil {
			continue
		}
		if seen[k] == nil {
			seen[k] = map[string]bool{}
		}
		for name := range fr.fields {
			seen[k][name] = true
		}
	}
	if len(seen) == 0 {
		f.Verdict, f.Summary = NoData, "no status payloads recorded"

		return f
	}
	missing := 0
	for _, k := range sortedKeys(mapLen(seen)) {
		t := reflect.TypeOf(statusTypes[k])
		known := map[string]bool{}
		var absent, optional []string
		for i := range t.NumField() {
			fl := t.Field(i)
			known[fl.Name] = true
			if seen[k][fl.Name] {
				continue
			}
			if fl.Type.Kind() == reflect.Pointer {
				optional = append(optional, fl.Name)
			} else {
				absent = append(absent, fl.Name)
			}
		}
		var extra []string
		for name := range seen[k] {
			if !known[name] && !header[name] {
				extra = append(extra, name)
			}
		}
		sort.Strings(extra)
		missing += len(absent)
		if len(absent) > 0 {
			f.Detail = append(f.Detail, fmt.Sprintf("%s never reported (read as zero): %s", k, strings.Join(absent, ", ")))
		}
		if len(optional) > 0 {
			f.Detail = append(f.Detail, fmt.Sprintf("%s optional, not seen: %s", k, strings.Join(optional, ", ")))
		}
		if len(extra) > 0 {
			f.Detail = append(f.Detail, fmt.Sprintf("%s reported, not read: %s", k, strings.Join(extra, ", ")))
		}
	}
	f.Verdict = Info
	f.Summary = fmt.Sprintf("%d field(s) Nightglass reads were never reported", missing)
	if missing == 0 {
		f.Summary = "every field Nightglass reads was reported"
	}

	return f
}

func mapLen[V any](m map[string]V) map[string]int {
	out := make(map[string]int, len(m))
	for k := range m {
		out[k] = 1
	}

	return out
}
