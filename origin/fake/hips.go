// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package fake

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"sync"
)

// HiPSMirrors are HiPS tile servers holding a survey hips2fits cuts from,
// for when CDS does not answer (hips2fits has no mirror): the tile is then
// made here from the survey's own tiles, as astro-recommender's dss.Cutout
// does. ESA's mirror of CDS/P/DSS2/color: equatorial, 512-pixel JPEG tiles,
// orders 0–9. Tests replace it.
var HiPSMirrors = map[string]string{
	"CDS/P/DSS2/color": "https://skies.esac.esa.int/DSSColor/",
}

const (
	hipsBits     = 9 // a HiPS tile is 2^9 = 512 pixels a side
	hipsSide     = 1 << hipsBits
	hipsMaxOrder = 9       // DSSColor's deepest tile order
	hipsMaxTiles = 64      // a 2.5° tile at order 7 takes about 40
	hipsMaxBytes = 4 << 20 // bytes a tile may take
)

// healpixDeg is a HEALPix pixel's side at nside 1, sqrt(4π/12) rad, in
// degrees: at nside N it is healpixDeg/N.
var healpixDeg = math.Sqrt(math.Pi/3) * 180 / math.Pi

// hipsCutout is a w×h TAN picture, scale degrees a pixel, centred on the
// J2000 ra, dec, north up and east left (what hips2fits answers), resampled
// (nearest pixel) from the tiles of the HiPS at base, at the order nearest
// scale or coarser where that would take more than hipsMaxTiles. A tile the
// HiPS lacks (404) stays black; none at all is an error (a moved survey,
// not a gap), as is any other failure.
func hipsCutout(ctx context.Context, base string, ra, dec, scale float64, w, h int) (*image.RGBA, error) {
	order := uint(min(hipsMaxOrder, max(0, math.Round(math.Log2(healpixDeg/scale))-hipsBits)))
	tiles, where, off := hipsLayout(order, ra, dec, scale, w, h)
	for len(tiles) > hipsMaxTiles && order > 0 {
		order--
		tiles, where, off = hipsLayout(order, ra, dec, scale, w, h)
	}
	if err := hipsFetchAll(ctx, base, order, tiles); err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(slices.Collect(maps.Values(tiles)), func(i image.Image) bool { return i != nil }) {
		return nil, fmt.Errorf("no tile at %s", base)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for p, t := range where {
		if img := tiles[t]; img != nil {
			b, o := img.Bounds(), int(off[p])
			out.Set(p%w, p/w, img.At(b.Min.X+o%hipsSide, b.Min.Y+o/hipsSide))
		}
	}

	return out, nil
}

// hipsLayout is the tiles at order the field needs, and each pixel's tile
// and offset within it.
func hipsLayout(order uint, ra, dec, scale float64, w, h int) (map[uint64]image.Image, []uint64, []int32) {
	depth := order + hipsBits
	// The centre and its east and north unit vectors: pixel (i, j) is the
	// direction centre + ξ east + η north, ξ, η the tangent plane's.
	sr, cr := math.Sincos(ra * math.Pi / 180)
	sd, cd := math.Sincos(dec * math.Pi / 180)
	c := [3]float64{cd * cr, cd * sr, sd}
	e := [3]float64{-sr, cr, 0}
	n := [3]float64{-sd * cr, -sd * sr, cd}
	step := scale * math.Pi / 180
	tiles := map[uint64]image.Image{}
	where := make([]uint64, w*h)
	off := make([]int32, w*h)
	for j := range h {
		eta := (float64(h)/2 - float64(j) - 0.5) * step
		for i := range w {
			xi := (float64(w)/2 - float64(i) - 0.5) * step // east left
			x, y, z := c[0]+xi*e[0]+eta*n[0], c[1]+xi*e[1]+eta*n[1], c[2]+xi*e[2]+eta*n[2]
			l := math.Sqrt(x*x + y*y + z*z)
			face, ix, iy := healpixNest(depth, z/l, math.Hypot(x, y)/l, math.Atan2(y, x))
			t := face<<(2*order) | spread(ix>>hipsBits) | spread(iy>>hipsBits)<<1
			tiles[t] = nil
			where[j*w+i] = t
			// HiPS tiles run the face's y along the columns, x down the rows.
			off[j*w+i] = int32((ix&(hipsSide-1))*hipsSide + iy&(hipsSide-1))
		}
	}

	return tiles, where, off
}

// healpixNest is the base face and the x, y within it at depth of the
// direction with z = sin(dec), s = cos(dec) and longitude phi in radians:
// Górski et al. 2005's ang2pix_nest, with s for the polar caps'
// 1 - |z| = s²/(1 + |z|), which keeps its precision at the pole.
func healpixNest(depth uint, z, s, phi float64) (uint64, uint64, uint64) {
	ns := int64(1) << depth
	nsf := float64(ns)
	za := math.Abs(z)
	tt := math.Mod(phi, 2*math.Pi)
	if tt < 0 {
		tt += 2 * math.Pi
	}
	tt *= 2 / math.Pi
	if tt >= 4 { // phi a rounding under 2π
		tt -= 4
	}
	var f, x, y int64
	if za <= 2.0/3 {
		t1, t2 := nsf*(0.5+tt), nsf*z*0.75
		jp, jm := int64(t1-t2), int64(t1+t2)
		ifp, ifm := jp>>depth, jm>>depth
		switch {
		case ifp == ifm:
			f = ifp | 4
		case ifp < ifm:
			f = ifp
		default:
			f = ifm + 8
		}
		x, y = jm&(ns-1), ns-(jp&(ns-1))-1
	} else {
		ntt := min(3, int64(tt))
		tp := tt - float64(ntt)
		tmp := nsf * s * math.Sqrt(3/(1+za))
		jp, jm := min(int64(tp*tmp), ns-1), min(int64((1-tp)*tmp), ns-1)
		if z >= 0 {
			f, x, y = ntt, ns-jm-1, ns-jp-1
		} else {
			f, x, y = ntt+8, jp, jm
		}
	}

	return uint64(f), uint64(x), uint64(y) //nolint:gosec // all within 0..12·nside
}

// spread puts v's low 32 bits in the even bits of the result.
func spread(v uint64) uint64 {
	v &= 0xFFFFFFFF
	v = (v | v<<16) & 0x0000FFFF0000FFFF
	v = (v | v<<8) & 0x00FF00FF00FF00FF
	v = (v | v<<4) & 0x0F0F0F0F0F0F0F0F
	v = (v | v<<2) & 0x3333333333333333

	return (v | v<<1) & 0x5555555555555555
}

// hipsFetchAll fills tiles' images at order from base, at once; a tile the
// HiPS lacks stays nil. The first failure cancels the rest and is returned.
func hipsFetchAll(ctx context.Context, base string, order uint, tiles map[uint64]image.Image) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
	)
	for _, t := range slices.Collect(maps.Keys(tiles)) {
		wg.Go(func() {
			img, err := hipsFetch(ctx, base, order, t)
			mu.Lock()
			defer mu.Unlock()
			tiles[t] = img
			if err != nil && first == nil {
				first = err
				cancel()
			}
		})
	}
	wg.Wait()

	return first
}

// hipsFetch is tile t at order from base, nil when the HiPS lacks it.
func hipsFetch(ctx context.Context, base string, order uint, t uint64) (image.Image, error) {
	u := fmt.Sprintf("%sNorder%d/Dir%d/Npix%d.jpg", base, order, t/10000*10000, t)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := surveyHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, nil //nolint:nilnil // no tile: that part stays black
	default:
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	img, _, err := image.Decode(io.LimitReader(resp.Body, hipsMaxBytes))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", u, err)
	}
	if b := img.Bounds(); b.Dx() != hipsSide || b.Dy() != hipsSide {
		return nil, errors.New(u + ": not a 512-pixel tile")
	}

	return img, nil
}
