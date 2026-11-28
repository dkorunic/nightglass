// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package catalog

import (
	"slices"
	"testing"
)

func TestCommonName(t *testing.T) {
	for desc, want := range map[string]string{
		"NGC 224 Andromeda Galaxy":                    "Andromeda Galaxy",
		"NGC 7023, Iris Nebula":                       "Iris Nebula",
		"Flaming Star Nebula, IC 405, vdB 34, AE Aur": "Flaming Star Nebula",
		"NGC 7089":         "",
		"Sh2-275, LBN 948": "",
		"":                 "",
		"Andromeda Galaxy": "Andromeda Galaxy",
	} {
		if got := CommonName(Target{Description: desc}); got != want {
			t.Errorf("CommonName(%q) = %q, want %q", desc, got, want)
		}
	}
	if got := StyledName(Target{Name: "M 31", Description: "NGC 224 Andromeda Galaxy"}); got != "Andromeda Galaxy - M 31" {
		t.Errorf("StyledName = %q", got)
	}
	if got := StyledName(Target{Name: "M 2", Description: "NGC 7089"}); got != "M 2" {
		t.Errorf("StyledName = %q", got)
	}
}

func TestDesignations(t *testing.T) {
	for _, c := range []struct {
		t    Target
		want []string
	}{
		{Target{Name: "C 20", Description: "NGC 7000, North America Nebula"}, []string{"c20", "ngc7000"}},
		{Target{Name: "LBN 1062", Description: "C 101"}, []string{"lbn1062"}}, // Collinder or Caldwell?
		{Target{Name: "Sh2-264", Description: "Flaming Star Nebula, IC 405, vdB 34, AE Aur"}, []string{"sh2-264", "ic405", "vdb34"}},
		{Target{Name: "M 31", Description: "NGC 224 Andromeda Galaxy"}, []string{"m31", "ngc224"}},
		{Target{Name: "NGC 7000"}, []string{"ngc7000"}},
		// Not designations of the object: LDN's opacity, a star in it.
		{Target{Name: "LDN 1630", Description: "Opacity 4, Barnard 33"}, []string{"ldn1630", "b33"}},
		{Target{Name: "vdB 1", Description: "HD 21291, Cr 33"}, []string{"vdb1", "cr33"}},
		{Target{Name: "Barnard 33", Description: "Horsehead Nebula"}, []string{"b33"}},
		{Target{Name: "Melotte 20"}, []string{"mel20"}},
		{Target{Name: "LBN 875", Description: "Sh2- 267, S 267"}, []string{"lbn875"}},
		{Target{Name: "AM 1325-274", Description: "M51-TYPE"}, []string{"am1325-274"}},
		{Target{Name: "Sh2-275", Description: "IC 1396A"}, []string{"sh2-275", "ic1396a"}},
	} {
		if got := Designations(c.t); !slices.Equal(got, c.want) {
			t.Errorf("Designations(%+v) = %q, want %q", c.t, got, c.want)
		}
	}
}
