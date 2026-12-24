// mkicon draws the mark and writes everything that is made from it: the .ico,
// the PNGs of the extension and the setup, the SVGs in brand and the Windows
// resources linked into Barq.exe.
// Run it from the project folder: go run ./cmd/mkicon
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	imagedraw "image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

type pt struct{ x, y float64 }

// The mark is the first letter of the name, the Arabic ba. Its body is the tray
// of every download sign, and the bolt falls into it. Everything lies on a grid
// of 100, and small sizes have their own, heavier drawing.
type drawing struct {
	bolt  []pt
	tray  []pt // left end, two corners, right end
	round float64
	width float64
	dot   []pt    // of the letter; it only muddles the smallest sizes
	scale float64 // of the mark on its tile
}

var (
	large = drawing{
		bolt: []pt{{62, 5}, {32.5, 39.5}, {48, 39.5}, {41.5, 62.5}, {69, 28.5}, {53.5, 28.5}},
		tray: []pt{{17, 46}, {17, 71}, {83, 71}, {83, 39}}, round: 17, width: 9.5,
		dot: []pt{{50, 79.5}, {58, 87.5}, {50, 95.5}, {42, 87.5}}, scale: .73,
	}
	middle = drawing{
		bolt: []pt{{63, 3}, {29, 41}, {47, 41}, {39.5, 65.5}, {72, 29}, {54, 29}},
		tray: []pt{{15.5, 46}, {15.5, 72}, {84.5, 72}, {84.5, 39}}, round: 18, width: 12,
		dot: []pt{{50, 81}, {59, 90}, {50, 99}, {41, 90}}, scale: .79,
	}
	small = drawing{
		bolt: []pt{{66, 0}, {22, 45}, {46, 45}, {35, 75}, {80, 30}, {56, 30}},
		tray: []pt{{9, 50}, {9, 91}, {91, 91}, {91, 43}}, round: 23, width: 14.5, scale: .84,
	}
)

func forSize(px int) drawing {
	switch {
	case px >= 64:
		return large
	case px > 24:
		return middle
	}
	return small
}

// line is the tray's middle line, with its corners rounded.
func (d drawing) line() []pt {
	a, b, c, e := d.tray[0], d.tray[1], d.tray[2], d.tray[3]
	l := []pt{a}
	bend := func(from, at, to pt) { // a quadratic curve, as in the SVG
		for i := range 25 {
			t := float64(i) / 24
			u := 1 - t
			l = append(l, pt{u*u*from.x + 2*u*t*at.x + t*t*to.x, u*u*from.y + 2*u*t*at.y + t*t*to.y})
		}
	}
	bend(pt{b.x, b.y - d.round}, b, pt{b.x + d.round, b.y})
	bend(pt{c.x - d.round, c.y}, c, pt{c.x, c.y - d.round})
	return append(l, e)
}

func onLine(l []pt, x, y, width float64) bool {
	r := width * width / 4
	for i := 1; i < len(l); i++ {
		a, b := l[i-1], l[i]
		dx, dy := b.x-a.x, b.y-a.y
		long := dx*dx + dy*dy
		if long == 0 {
			continue
		}
		t := ((x-a.x)*dx + (y-a.y)*dy) / long
		if t >= 0 && t <= 1 {
			if ex, ey := a.x+t*dx-x, a.y+t*dy-y; ex*ex+ey*ey <= r {
				return true
			}
		}
		if i > 1 && (x-a.x)*(x-a.x)+(y-a.y)*(y-a.y) <= r {
			return true
		}
	}
	return false
}

func inside(p []pt, x, y float64) bool {
	in := false
	for i, j := 0, len(p)-1; i < len(p); j, i = i, i+1 {
		if (p[i].y > y) != (p[j].y > y) && x < (p[j].x-p[i].x)*(y-p[i].y)/(p[j].y-p[i].y)+p[i].x {
			in = !in
		}
	}
	return in
}

func rounded(x, y, r float64) bool {
	dx, dy := math.Max(math.Abs(x-50)-(48-r), 0), math.Max(math.Abs(y-50)-(48-r), 0)
	return dx*dx+dy*dy <= r*r
}

type rgb struct{ r, g, b float64 }

var (
	bolt = rgb{255, 201, 64}
	ink  = rgb{233, 237, 245}
	high = rgb{70, 87, 122} // the evening sky, darker towards the ground
	low  = rgb{37, 46, 66}
)

func (c rgb) String() string { return fmt.Sprintf("#%02x%02x%02x", int(c.r), int(c.g), int(c.b)) }

// draw makes the icon in one size, as 8 by 8 samples for every pixel.
// at is the colour of one point of the mark, or of the sky behind it at a
// height between 0 and 1.
func (d drawing) at(line []pt, x, y, height float64) rgb {
	switch {
	case inside(d.bolt, x, y) || d.dot != nil && inside(d.dot, x, y):
		return bolt
	case onLine(line, x, y, d.width):
		return ink
	}
	return rgb{high.r + (low.r-high.r)*height, high.g + (low.g-high.g)*height, high.b + (low.b-high.b)*height}
}

// panel is the picture on the last page of the setup: the same sky, higher.
func panel(w, h int) image.Image {
	const ss = 4
	line := large.line()
	mark := .58 * float64(w)
	left, top := (float64(w)-mark)/2, (float64(h)-mark)*.44
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for py := range h {
		for px := range w {
			var r, g, b float64
			for i := range ss * ss {
				x, y := float64(px)+(float64(i%ss)+.5)/ss, float64(py)+(float64(i/ss)+.5)/ss
				c := large.at(line, (x-left)*100/mark, (y-top)*100/mark, y/float64(h))
				r, g, b = r+c.r, g+c.g, b+c.b
			}
			img.SetNRGBA(px, py, color.NRGBA{uint8(r / (ss * ss)), uint8(g / (ss * ss)), uint8(b / (ss * ss)), 255})
		}
	}
	return img
}

func draw(size int) image.Image {
	const ss = 8
	d := forSize(size)
	line, off := d.line(), 50-50*d.scale
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for py := range size {
		for px := range size {
			var r, g, b, a float64
			for i := range ss * ss {
				x := (float64(px) + (float64(i%ss)+.5)/ss) * 100 / float64(size)
				y := (float64(py) + (float64(i/ss)+.5)/ss) * 100 / float64(size)
				if !rounded(x, y, 23) {
					continue
				}
				a++
				mx, my := (x-off)/d.scale, (y-off)/d.scale
				c := d.at(line, mx, my, y/100)
				r, g, b = r+c.r, g+c.g, b+c.b
			}
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a * 255 / (ss * ss))})
			}
		}
	}
	return img
}

func path(p []pt) string {
	var b strings.Builder
	for i, v := range p {
		fmt.Fprintf(&b, "%c%g %g", "ML"[min(i, 1)], v.x, v.y)
	}
	return b.String() + "Z"
}

// svg gives the mark in two colours.
func (d drawing) svg(bolt, letter string) string {
	a, b, c, e, r := d.tray[0], d.tray[1], d.tray[2], d.tray[3], d.round
	dot := ""
	if d.dot != nil {
		dot = fmt.Sprintf(`<path fill="%s" d="%s"/>`, bolt, path(d.dot))
	}
	return fmt.Sprintf(`<path fill="%s" d="%s"/>%s<path fill="none" stroke="%s" stroke-width="%g" d="M%g %gV%gQ%g %g %g %gH%gQ%g %g %g %gV%g"/>`,
		bolt, path(d.bolt), dot, letter, d.width, a.x, a.y, b.y-r, b.x, b.y, b.x+r, b.y, c.x-r, c.x, c.y, c.x, c.y-r, e.y)
}

// writeSVGs keeps the drawings for print, the web and other programs in brand.
func writeSVGs() {
	must(os.MkdirAll("brand", 0o755))
	put := func(name, box, body string) {
		must(os.WriteFile(filepath.Join("brand", name), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="`+box+`" role="img" aria-label="Barq">`+body+"</svg>\n"), 0o644))
	}
	tile := func(d drawing) string {
		off := 50 - 50*d.scale
		return fmt.Sprintf(`<defs><linearGradient id="sky" x1="0" y1="0" x2="0" y2="1"><stop stop-color="%s"/><stop offset="1" stop-color="%s"/></linearGradient></defs><rect x="2" y="2" width="96" height="96" rx="23" fill="url(#sky)"/><g transform="translate(%.4g %.4g) scale(%g)">%s</g>`,
			high, low, off, off, d.scale, d.svg(bolt.String(), ink.String()))
	}
	put("icon.svg", "0 0 100 100", tile(large))
	put("icon-small.svg", "0 0 100 100", tile(small))
	put("mark-on-dark.svg", "0 0 100 100", large.svg(bolt.String(), ink.String()))
	put("mark-on-light.svg", "0 0 100 100", large.svg("#f5b81c", "#1b2333"))
	put("mark-one-colour.svg", "0 0 100 100", large.svg("currentColor", "currentColor"))
}
func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	writeSVGs()
	var imgs []image.Image
	for _, s := range []int{256, 128, 64, 48, 40, 32, 24, 20, 16} {
		imgs = append(imgs, draw(s))
	}
	ico, err := winres.NewIconFromImages(imgs)
	must(err)
	must(os.MkdirAll("build", 0o755))
	var b bytes.Buffer
	must(ico.SaveICO(&b))
	must(os.WriteFile("build/icon.ico", b.Bytes(), 0o644))

	picture := func(file string, img image.Image) {
		b.Reset()
		must(png.Encode(&b, img))
		must(os.MkdirAll(filepath.Dir(file), 0o755))
		must(os.WriteFile(file, b.Bytes(), 0o644))
	}
	for _, s := range []int{16, 32, 48, 128} {
		picture("extension/icons/"+strconv.Itoa(s)+".png", draw(s))
	}
	// For scripts/installer.iss, in the sizes of Windows' scales from 100% to 250%.
	for _, s := range []int{58, 77, 97, 116, 124, 143, 159} {
		in := s * 3 / 4 // with some air around it, because the setup puts it into the corner
		img := image.NewNRGBA(image.Rect(0, 0, s, s))
		at := image.Pt((s-in)/2, (s-in)/2)
		imagedraw.Draw(img, image.Rectangle{Min: at, Max: at.Add(image.Pt(in, in))}, draw(in), image.Point{}, imagedraw.Src)
		picture("build/setup/mark-"+strconv.Itoa(s)+".png", img)
	}
	picture("build/setup/side.png", panel(430, 824))

	rs := winres.ResourceSet{}
	must(rs.SetIcon(winres.ID(3), ico))
	rs.SetManifest(winres.AppManifest{
		Description: "Barq", Compatibility: winres.Win10AndAbove, ExecutionLevel: winres.AsInvoker,
		DPIAwareness: winres.DPIPerMonitorV2, LongPathAware: true, UseCommonControlsV6: true,
	})
	src, err := os.ReadFile("main.go")
	must(err)
	v := regexp.MustCompile(`version = "([^"]+)"`).FindSubmatch(src)
	if v == nil {
		log.Fatal("no version in main.go")
	}
	vi := version.Info{}
	vi.SetFileVersion(string(v[1]) + ".0")
	vi.SetProductVersion(string(v[1]) + ".0")
	must(vi.Set(version.LangDefault, version.ProductName, "Barq"))
	must(vi.Set(version.LangDefault, version.FileDescription, "Barq"))
	must(vi.Set(version.LangDefault, version.LegalCopyright, "© 2026 The Barq authors"))
	must(vi.Set(version.LangDefault, version.OriginalFilename, "Barq.exe"))
	rs.SetVersionInfo(vi)
	f, err := os.Create("rsrc_windows_amd64.syso")
	must(err)
	must(rs.WriteObject(f, winres.ArchAMD64))
	must(f.Close())
}
