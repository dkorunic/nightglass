// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package fake

import (
	"image"
	"image/jpeg"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// healpixNest against CDS's cdshealpix (lonlat_to_healpix), as
// astro-recommender's dss.Pix: equator, both caps, near the poles, RA just
// under 360°.
func TestHealpixNest(t *testing.T) {
	for _, c := range []struct {
		ra, dec float64
		depth   uint
		want    uint64
	}{
		{0, 0, 0, 4},
		{83.8221, -5.3911, 18, 359697827929},
		{10.6847, 41.2687, 18, 45450571438},
		{0.5, 89.9, 9, 262142},
		{200, -89.5, 15, 10737554001},
		{359.99, -30, 18, 277383304870},
		{123.4, 66.6, 18, 130728725492},
	} {
		d := c.dec * math.Pi / 180
		f, x, y := healpixNest(c.depth, math.Sin(d), math.Cos(d), c.ra*math.Pi/180)
		if got := f<<(2*c.depth) | spread(x) | spread(y)<<1; got != c.want {
			t.Errorf("%v %v at %d: %d, want %d", c.ra, c.dec, c.depth, got, c.want)
		}
	}
}

// When hips2fits fails, CDS/P/DSS2/color comes from the mirror's tiles, and
// hips2fits is then skipped for the next tile.
func TestSkySurveyMirror(t *testing.T) {
	var cds, tiles atomic.Int32
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cds.Add(1)
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer down.Close()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/Norder7/Dir") {
			http.Error(w, r.URL.Path, http.StatusBadRequest)

			return
		}
		tiles.Add(1)
		img := image.NewRGBA(image.Rect(0, 0, hipsSide, hipsSide))
		for i := 0; i < len(img.Pix); i += 4 {
			copy(img.Pix[i:], []byte{220, 0, 0, 255})
		}
		_ = jpeg.Encode(w, img, nil)
	}))
	defer mirror.Close()
	oldCDS, oldMirrors := HiPS2FITS, HiPSMirrors
	HiPS2FITS, HiPSMirrors = down.URL, map[string]string{"CDS/P/DSS2/color": mirror.URL + "/"}
	reset := func() {
		surveyMu.Lock()
		if pendingStop != nil {
			pendingStop()
		}
		surveyTiles, pendingKey, pendingStop, failedKey = nil, "", nil, ""
		surveyMu.Unlock()
		cdsDown.Store(0)
	}
	reset()
	defer func() { reset(); HiPS2FITS, HiPSMirrors = oldCDS, oldMirrors }()

	s := Sky{Survey: "CDS/P/DSS2/color", RA: 83.8, Dec: -5.4, Width: OriginField, W: 60, H: 40, Depth: 1 << 30}
	red := func() bool { c := s.Image().RGBA64At(30, 20); return c.R > 40000 && c.G < 10000 }
	for end := time.Now().Add(5 * time.Second); !red(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no field from the mirror")
		}
	}
	if n := tiles.Load(); n < 4 || n > hipsMaxTiles {
		t.Errorf("%d mirror tiles for one 2.5° tile", n)
	}
	s.Dec += 2 // another tile: straight to the mirror
	for end := time.Now().Add(5 * time.Second); !red(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no second field")
		}
	}
	if n := cds.Load(); n != 1 {
		t.Errorf("hips2fits asked %d times, want once", n)
	}
}
