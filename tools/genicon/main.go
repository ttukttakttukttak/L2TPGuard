// Command genicon generates winres/icon.png and multi-resolution winres/icon.ico
// matching L2TPGuard's UI brand logo (blue-to-emerald rounded square with white shield & checkmark).
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

func main() {
	outDir := "winres"
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		panic(err)
	}

	// Render master 256x256 PNG
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	pngBlobs := make([][]byte, len(sizes))

	for i, sz := range sizes {
		ss := 4
		if sz <= 32 {
			ss = 8
		}
		img := renderIcon(sz, ss)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			panic(err)
		}
		pngBlobs[i] = buf.Bytes()

		var outName string
		switch sz {
		case 256:
			outName = "icon.png"
		case 16, 24, 32, 48, 64, 128:
			outName = fmt.Sprintf("icon-%d.png", sz)
		}
		if outName != "" {
			pngPath := filepath.Join(outDir, outName)
			if err := os.WriteFile(pngPath, pngBlobs[i], 0o644); err != nil {
				panic(err)
			}
			fmt.Printf("wrote %s (%d bytes)\n", pngPath, len(pngBlobs[i]))
		}
	}

	icoBytes := buildICO(sizes, pngBlobs)
	icoPath := filepath.Join(outDir, "icon.ico")
	if err := os.WriteFile(icoPath, icoBytes, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("wrote %s (%d bytes, %d sizes)\n", icoPath, len(icoBytes), len(sizes))
}

func buildICO(sizes []int, pngBlobs [][]byte) []byte {
	var buf bytes.Buffer
	// ICONDIR
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // type: icon
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(sizes)))

	offset := uint32(6 + 16*len(sizes))
	for i, sz := range sizes {
		w := byte(sz)
		h := byte(sz)
		if sz >= 256 {
			w = 0
			h = 0
		}
		_ = buf.WriteByte(w)                                       // width
		_ = buf.WriteByte(h)                                       // height
		_ = buf.WriteByte(0)                                       // color count
		_ = buf.WriteByte(0)                                       // reserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))     // planes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))    // bit count
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngBlobs[i])))
		_ = binary.Write(&buf, binary.LittleEndian, offset)
		offset += uint32(len(pngBlobs[i]))
	}
	for _, blob := range pngBlobs {
		buf.Write(blob)
	}
	return buf.Bytes()
}

func renderIcon(size, ss int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	inv := 1.0 / float64(size*ss)
	samples := float64(ss * ss)

	// Slight thickening at small sizes so shield and check stay crisp at 16x16 / 24x24
	sizeBoost := 0.0
	if size <= 16 {
		sizeBoost = 0.022
	} else if size <= 24 {
		sizeBoost = 0.012
	} else if size <= 32 {
		sizeBoost = 0.006
	}

	shieldStroke := 0.044 + sizeBoost
	checkStroke := 0.052 + sizeBoost

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var rSum, gSum, bSum, aSum float64
			for sy := 0; sy < ss; sy++ {
				py := (float64(y*ss+sy) + 0.5) * inv
				for sx := 0; sx < ss; sx++ {
					px := (float64(x*ss+sx) + 0.5) * inv
					r, g, b, a := samplePixel(px, py, shieldStroke, checkStroke)
					rSum += r * a
					gSum += g * a
					bSum += b * a
					aSum += a
				}
			}
			a := aSum / samples
			if a <= 1e-4 {
				img.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 0})
				continue
			}
			r := clampByte((rSum / aSum) * 255.0)
			g := clampByte((gSum / aSum) * 255.0)
			b := clampByte((bSum / aSum) * 255.0)
			img.SetNRGBA(x, y, color.NRGBA{r, g, b, clampByte(a * 255.0)})
		}
	}
	return img
}

func samplePixel(px, py, shieldStroke, checkStroke float64) (r, g, b, a float64) {
	// Outer rounded square SDF: centered at (0.5, 0.5), half-size 0.44 (6%..94%), radius 0.21
	dBox := sdRoundBox(px-0.5, py-0.5, 0.44, 0.44, 0.21)
	if dBox > 0.008 {
		return 0, 0, 0, 0
	}

	// Base diagonal gradient: #2563eb (top-left) -> #1d9bf0 (mid) -> #10b981 (bottom-right)
	t := clamp01((px*0.58 + py*0.42 - 0.08) / 0.84)
	if t < 0.5 {
		k := t * 2.0
		r = lerp(0x25/255.0, 0x1d/255.0, k)
		g = lerp(0x63/255.0, 0x9b/255.0, k)
		b = lerp(0xeb/255.0, 0xd8/255.0, k)
	} else {
		k := (t - 0.5) * 2.0
		r = lerp(0x1d/255.0, 0x10/255.0, k)
		g = lerp(0x9b/255.0, 0xb9/255.0, k)
		b = lerp(0xd8/255.0, 0x81/255.0, k)
	}

	// Subtle top-left soft glow for depth
	glowDist := math.Hypot(px-0.28, py-0.20)
	glow := clamp01(1.0 - glowDist/0.55)
	glow = glow * glow * 0.16
	r = lerp(r, 1.0, glow)
	g = lerp(g, 1.0, glow)
	b = lerp(b, 1.0, glow)

	// Subtle bright inner rim along the rounded square border
	rim := 1.0 - smoothstep(0.0, 0.025, math.Abs(dBox+0.012))
	if dBox <= 0 {
		rimAlpha := rim * 0.22
		r = lerp(r, 1.0, rimAlpha)
		g = lerp(g, 1.0, rimAlpha)
		b = lerp(b, 1.0, rimAlpha)
	}

	// Soft drop shadow behind shield for crisp separation
	dShieldShadow := shieldSDF(px, py-0.025)
	if dShieldShadow < 0.05 {
		sh := (1.0 - smoothstep(-0.02, 0.05, dShieldShadow)) * 0.20
		r *= 1.0 - sh
		g *= 1.0 - sh
		b *= 1.0 - sh
	}

	// White translucent shield body fill
	dShield := shieldSDF(px, py)
	if dShield < 0.0 {
		fillAlpha := 0.18
		r = lerp(r, 1.0, fillAlpha)
		g = lerp(g, 1.0, fillAlpha)
		b = lerp(b, 1.0, fillAlpha)
	}

	// Crisp white shield outline
	halfS := shieldStroke * 0.5
	dOutline := math.Abs(dShield) - halfS
	if dOutline < 0.008 {
		oa := 1.0 - smoothstep(-0.006, 0.008, dOutline)
		r = lerp(r, 1.0, oa)
		g = lerp(g, 1.0, oa)
		b = lerp(b, 1.0, oa)
	}

	// Crisp white checkmark inside the shield (rounded caps)
	dCheck := checkSDF(px, py) - checkStroke*0.5
	if dCheck < 0.008 {
		ca := 1.0 - smoothstep(-0.006, 0.008, dCheck)
		r = lerp(r, 1.0, ca)
		g = lerp(g, 1.0, ca)
		b = lerp(b, 1.0, ca)
	}

	// Anti-aliased outer edge alpha
	a = 1.0 - smoothstep(-0.006, 0.006, dBox)
	return r, g, b, a
}

// shieldSDF returns signed distance to a classic Lucide-style shield polygon centered at (0.5, 0.5).
func shieldSDF(px, py float64) float64 {
	// Normalized coordinates relative to center (0.5, 0.5), mirrored in x.
	ax := math.Abs(px - 0.5)
	y := py

	// Smooth Lucide-style shield curve for the right half (top center -> shoulder -> lower side -> bottom point)
	verts := [][2]float64{
		{0.00, 0.195},
		{0.06, 0.220},
		{0.13, 0.248},
		{0.20, 0.268},
		{0.255, 0.278},
		{0.272, 0.295},
		{0.278, 0.320},
		{0.278, 0.460},
		{0.272, 0.520},
		{0.256, 0.575},
		{0.230, 0.630},
		{0.194, 0.680},
		{0.150, 0.725},
		{0.100, 0.764},
		{0.048, 0.795},
		{0.00, 0.812},
	}

	minD := math.Inf(1)
	for i := 0; i < len(verts)-1; i++ {
		d := distToSegment(ax, y, verts[i][0], verts[i][1], verts[i+1][0], verts[i+1][1])
		if d < minD {
			minD = d
		}
	}

	// Determine inside/outside via horizontal scanline intersection on right half polygon
	inside := false
	j := len(verts) - 1
	for i := 0; i < len(verts); i++ {
		xi, yi := verts[i][0], verts[i][1]
		xj, yj := verts[j][0], verts[j][1]
		if (yi > y) != (yj > y) {
			xInt := (xj-xi)*(y-yi)/(yj-yi) + xi
			if ax < xInt {
				inside = !inside
			}
		}
		j = i
	}
	if inside {
		return -minD
	}
	return minD
}

func checkSDF(px, py float64) float64 {
	// Crisp balanced checkmark matching Lucide `m9 12 2 2 4-4`
	d1 := distToSegment(px, py, 0.375, 0.505, 0.465, 0.595)
	d2 := distToSegment(px, py, 0.465, 0.595, 0.635, 0.415)
	if d1 < d2 {
		return d1
	}
	return d2
}

func sdRoundBox(x, y, bx, by, r float64) float64 {
	qx := math.Abs(x) - (bx - r)
	qy := math.Abs(y) - (by - r)
	ox := math.Max(qx, 0.0)
	oy := math.Max(qy, 0.0)
	return math.Hypot(ox, oy) + math.Min(math.Max(qx, qy), 0.0) - r
}

func distToSegment(px, py, ax, ay, bx, by float64) float64 {
	abx := bx - ax
	aby := by - ay
	apx := px - ax
	apy := py - ay
	denom := abx*abx + aby*aby
	var t float64
	if denom > 0 {
		t = clamp01((apx*abx + apy*aby) / denom)
	}
	cx := ax + abx*t - px
	cy := ay + aby*t - py
	return math.Hypot(cx, cy)
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func smoothstep(edge0, edge1, x float64) float64 {
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3.0 - 2.0*t)
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(math.Round(v))
}
