// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package catalog

import (
	"regexp"
	"strings"
)

// designation is a catalogue designation at the start of a text: letters,
// then a number ("NGC 224", "M31", "Sh2-275", "vdB 34", "IC 1396A").
var designation = regexp.MustCompile(`^[A-Za-z]{1,8}\d?[ -]?\d[\w.+-]*\s*`)

// CommonName is a target's common name from its description, "" when it
// has none: the first comma-separated part left once its leading
// designations are taken off ("NGC 224 Andromeda Galaxy" and "NGC 7023,
// Iris Nebula" give "Andromeda Galaxy" and "Iris Nebula").
func CommonName(t Target) string {
	for part := range strings.SplitSeq(t.Description, ",") {
		p := strings.TrimSpace(part)
		for {
			loc := designation.FindStringIndex(p)
			if loc == nil {
				break
			}
			p = strings.TrimSpace(p[loc[1]:])
		}
		if strings.ContainsFunc(p, func(r rune) bool { return r >= 'A' && r <= 'z' }) {
			return p
		}
	}

	return ""
}

// Designations are a target's own catalogue designations: its name and
// those its description gives ("NGC 7000, North America Nebula" names
// NGC 7000; "Flaming Star Nebula, IC 405, vdB 34" IC 405 and vdB 34), as
// Key gives them, so one object under several lists can be found. Only a
// deep-sky catalogue's designation counts from a description: "Opacity 4"
// (LDN) is not one, and an HD star in a nebula is not the nebula.
func Designations(t Target) []string {
	name := Key(t.Name)
	if k, ok := deepSky(t.Name); ok {
		name = k // "Barnard 33" as "B 33", as descriptions write it
	}
	out := []string{name}
	for part := range strings.SplitSeq(t.Description, ",") {
		p := strings.TrimSpace(part)
		for {
			loc := designation.FindStringIndex(p)
			if loc == nil {
				break
			}
			if k, ok := deepSky(p[:loc[1]]); ok {
				out = append(out, k)
			}
			p = strings.TrimSpace(p[loc[1]:])
		}
	}

	return out
}

// deepSkyPrefixes are the deep-sky catalogues a description's designation
// is taken from; deepSkyAliases their long forms, as some lists write them.
var (
	deepSkyPrefixes = map[string]bool{
		"m": true, "ngc": true, "ic": true, "sh": true, "lbn": true, "ldn": true, "b": true, "vdb": true, "vdbh": true,
		"cr": true, "mel": true, "abell": true, "aco": true, "arp": true, "hcg": true, "ugc": true, "pgc": true,
		"ced": true, "gum": true, "rcw": true, "trumpler": true, "berkeley": true, "pk": true, "dwb": true,
	}
	deepSkyAliases = map[string]string{"barnard": "b", "collinder": "cr", "melotte": "mel", "hickson": "hcg"}
)

// deepSkyNumber is a designation's number: digits, joined by ".", "+" or
// "-", maybe a letter ("1396a"); "2-" (a cut "Sh2- 267") and "51-type"
// (a galaxy's type) are not.
var deepSkyNumber = regexp.MustCompile(`^\d+([.+-]\d+)*[a-z]?$`)

// deepSky is a designation's Key when it is of a deep-sky catalogue. "C" is
// not one: in a description it may be Collinder as well as Caldwell.
func deepSky(d string) (string, bool) {
	k := Key(d)
	i := strings.IndexFunc(k, func(r rune) bool { return r < 'a' || r > 'z' })
	if i <= 0 || !deepSkyNumber.MatchString(k[i:]) {
		return "", false
	}
	p := k[:i]
	if a, ok := deepSkyAliases[p]; ok {
		p = a
	}

	return p + k[i:], deepSkyPrefixes[p]
}

// StyledName is the app's name style "common - catalogue"
// (kObjectNameStyleCommonThenCatalog): "Andromeda Galaxy - M 31", or the
// designation alone when there is no common name.
func StyledName(t Target) string {
	if c := CommonName(t); c != "" && c != t.Name {
		return c + " - " + t.Name
	}

	return t.Name
}
