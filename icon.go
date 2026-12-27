// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// The icon in the size the taskbar wants, with a dot that shows the state:
// green connected, amber on the way, red something is wrong, none for off.
// (From CryptBridge-v2, internal/tray/badge.go.)
package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"math"
)

//go:embed winres/icon.png
var iconSource []byte

var dotColors = map[string]color.NRGBA{
	stateOn:         {R: 0x2e, G: 0xb8, B: 0x5c, A: 0xff},
	stateConnecting: {R: 0xf0, G: 0xa0, B: 0x20, A: 0xff},
	stateWaiting:    {R: 0xf0, G: 0xa0, B: 0x20, A: 0xff},
	stateError:      {R: 0xe5, G: 0x48, B: 0x4d, A: 0xff},
}

// iconPNG is the icon as a PNG of size by size pixels.
func iconPNG(size int, state string) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(iconSource))
	if err != nil {
		return nil, err
	}
	img := shrink(src, size)
	if c, ok := dotColors[state]; ok {
		drawDot(img, c)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// shrink averages the pixels under each new one, weighted by how opaque
// they are, so the rim does not turn dark.
func shrink(src image.Image, size int) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			x0, x1 := b.Min.X+x*b.Dx()/size, b.Min.X+max((x+1)*b.Dx()/size, x*b.Dx()/size+1)
			y0, y1 := b.Min.Y+y*b.Dy()/size, b.Min.Y+max((y+1)*b.Dy()/size, y*b.Dy()/size+1)
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					pr, pg, pb, pa := src.At(sx, sy).RGBA() // already multiplied by alpha
					r, g, bl, a, n = r+uint64(pr), g+uint64(pg), bl+uint64(pb), a+uint64(pa), n+1
				}
			}
			if a == 0 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{R: uint8(r * 255 / a), G: uint8(g * 255 / a), B: uint8(bl * 255 / a), A: uint8(a / n >> 8)})
		}
	}
	return dst
}

// drawDot puts a round dot with a white rim at the bottom right.
func drawDot(img *image.NRGBA, c color.NRGBA) {
	size := float64(img.Bounds().Dx())
	r := size * 0.23
	rim := math.Max(1, size*0.06)
	cx, cy := size-r-rim, size-r-rim
	white := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if outer := clamp(r + rim - d + 0.5); outer > 0 {
				img.SetNRGBA(x, y, blend(img.NRGBAAt(x, y), white, outer))
			}
			if inner := clamp(r - d + 0.5); inner > 0 {
				img.SetNRGBA(x, y, blend(img.NRGBAAt(x, y), c, inner))
			}
		}
	}
}

func clamp(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// blend lays top over bottom with the share amount (0 to 1).
func blend(bottom, top color.NRGBA, amount float64) color.NRGBA {
	a := float64(bottom.A) / 255
	outA := amount + a*(1-amount)
	if outA == 0 {
		return color.NRGBA{}
	}
	mix := func(t, u uint8) uint8 {
		return uint8(math.Round((float64(t)*amount + float64(u)*a*(1-amount)) / outA))
	}
	return color.NRGBA{R: mix(top.R, bottom.R), G: mix(top.G, bottom.G), B: mix(top.B, bottom.B), A: uint8(math.Round(outA * 255))}
}
