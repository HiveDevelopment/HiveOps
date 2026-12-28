// Package card draws the picture that a link to a page shows in a chat program.
package card

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // logos
	"math"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
	_ "golang.org/x/image/webp" // map pictures of the owner
)

// The size that chat programs and search engines ask for.
const (
	Width  = 1200
	Height = 630
	margin = 72
)

type Fact struct{ Label, Value string }

// Card is all that a picture shows. Texts that do not fit are shortened.
type Card struct {
	Site       string // empty when the title is the name of the website already
	Kicker     string // a small line above the title
	Title      string
	Text       string // only drawn without facts and rows
	Facts      []Fact // at most four numbers
	Rows       []Fact // at most three places, the best first
	Accent     string // #rrggbb
	Background string
	Logo       []byte // PNG
	LogoOnly   bool   // the logo has the name in it
	Picture    []byte // JPEG of a map, behind everything
}

//go:embed fonts/InstrumentSans-Bold.ttf
var boldTTF []byte

//go:embed fonts/InstrumentSans-Medium.ttf
var mediumTTF []byte

// The second font has Greek and Cyrillic, which the website's own font lacks.
type family [2]*sfnt.Font

var bold, medium = load(boldTTF, gobold.TTF), load(mediumTTF, gomedium.TTF)

func load(own, other []byte) (f family) {
	for i, data := range [][]byte{own, other} {
		v, err := opentype.Parse(data)
		if err != nil {
			panic("a font of the preview pictures is damaged")
		}
		f[i] = v
	}
	return f
}

var (
	white = color.RGBA{0xf4, 0xf4, 0xf5, 0xff}
	muted = color.RGBA{0xb4, 0xb4, 0xbd, 0xff}
)

func parse(hex string, otherwise color.RGBA) color.RGBA {
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil || len(hex) != 7 {
		return otherwise
	}
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 0xff}
}

func mix(a, b color.RGBA, share float64) color.RGBA {
	f := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + (float64(y)-float64(x))*share)) }
	return color.RGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 0xff}
}

// readable moves a dark colour towards white until it stands out on the background.
func readable(c color.RGBA) color.RGBA {
	for i := 0; i < 10 && 0.2126*float64(c.R)+0.7152*float64(c.G)+0.0722*float64(c.B) < 150; i++ {
		c = mix(c, white, 0.15)
	}
	return c
}

// pen writes with one size. It is not for use by two pictures at once.
type pen struct {
	fonts family
	faces [2]font.Face
	buf   sfnt.Buffer
}

func (f family) pen(size float64) *pen {
	p := &pen{fonts: f}
	for i, v := range f {
		p.faces[i], _ = opentype.NewFace(v, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	}
	return p
}

func (p *pen) pick(r rune) (font.Face, rune) {
	for i, f := range p.fonts {
		if n, err := f.GlyphIndex(&p.buf, r); err == nil && n != 0 {
			return p.faces[i], r
		}
	}
	return p.faces[0], '?'
}

// write returns the length of a text, and draws it when there is a picture.
func (p *pen) write(to draw.Image, c color.Color, x, y float64, text string) float64 {
	dot := fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(y * 64)}
	start := dot.X
	for _, r := range text {
		face, r := p.pick(r)
		if to != nil {
			if box, mask, at, _, ok := face.Glyph(dot, r); ok {
				draw.DrawMask(to, box, image.NewUniform(c), image.Point{}, mask, at, draw.Over)
			}
		}
		advance, _ := face.GlyphAdvance(r)
		dot.X += advance
	}
	return float64(dot.X-start) / 64
}

func (p *pen) width(text string) float64 { return p.write(nil, nil, 0, 0, text) }

func (p *pen) fit(text string, most float64) string {
	if p.width(text) <= most {
		return text
	}
	runes := []rune(text)
	for len(runes) > 1 && p.width(string(runes)+"…") > most {
		runes = runes[:len(runes)-1]
	}
	return strings.TrimSpace(string(runes)) + "…"
}

// lines breaks a text at spaces into at most n lines.
func (p *pen) lines(text string, most float64, n int) []string {
	result, line := []string{}, ""
	words := strings.Fields(text)
	for i, word := range words {
		next := strings.TrimSpace(line + " " + word)
		if line != "" && p.width(next) > most {
			if len(result) == n-1 {
				return append(result, p.fit(line+" "+strings.Join(words[i:], " "), most))
			}
			result, next = append(result, p.fit(line, most)), word
		}
		line = next
	}
	return append(result, p.fit(line, most))
}

// plain keeps what can be drawn on one line, in at most 200 characters.
func plain(text string) string {
	n := 0
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if n++; n > 200 || !unicode.IsPrint(r) || unicode.Is(unicode.Mn, r) || r >= 0xfe00 && r <= 0xfe0f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "")))
}

func hexagon(to draw.Image, c color.Color, x, y, size, thick float64) {
	r := vector.NewRasterizer(Width, Height)
	ring := func(size float64, back bool) {
		for i := range 7 {
			k := i % 6
			if back {
				k = (6 - i) % 6
			}
			sin, cos := math.Sincos(math.Pi/6 + float64(k)*math.Pi/3)
			px, py := float32(x+cos*size), float32(y+sin*size)
			if i == 0 {
				r.MoveTo(px, py)
			} else {
				r.LineTo(px, py)
			}
		}
		r.ClosePath()
	}
	ring(size, false)
	ring(size-thick, true)
	r.Draw(to, to.Bounds(), image.NewUniform(c), image.Point{})
}

// backdrop is the map, or without one a glow in the main colour with hexagons.
func backdrop(v Card, back, accent color.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, Width, Height))
	var picture image.Image
	if len(v.Picture) > 0 {
		if size, _, err := image.DecodeConfig(bytes.NewReader(v.Picture)); err == nil && size.Width > 0 && size.Height > 0 && size.Width*size.Height <= 16<<20 {
			picture, _, _ = image.Decode(bytes.NewReader(v.Picture))
		}
	}
	if picture != nil {
		from := picture.Bounds() // the middle of it, in the shape of the card
		if w := from.Dy() * Width / Height; w < from.Dx() {
			from.Min.X += (from.Dx() - w) / 2
			from.Max.X = from.Min.X + w
		} else {
			h := from.Dx() * Height / Width
			from.Min.Y += (from.Dy() - h) / 2
			from.Max.Y = from.Min.Y + h
		}
		draw.ApproxBiLinear.Scale(out, out.Bounds(), picture, from, draw.Src, nil)
	}
	for y := range Height {
		for x := range Width {
			i := out.PixOffset(x, y)
			c := back
			if picture != nil {
				// Darker at the left and at the bottom, where the text is.
				shade := 0.40 + 0.46*math.Max(float64(y)/Height, 1-float64(x)/(Width*0.8))
				c = mix(color.RGBA{out.Pix[i], out.Pix[i+1], out.Pix[i+2], 0xff}, back, math.Min(shade, 0.86))
			} else if d := math.Hypot(float64(x)-Width, float64(y)) / 900; d < 1 {
				c = mix(back, accent, 0.20*(1-d)*(1-d))
			}
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = c.R, c.G, c.B, 0xff
		}
	}
	if picture == nil {
		const size = 74.0
		step := size * math.Sqrt(3)
		for row := range 5 {
			for column := range 5 {
				x, y := Width-40-float64(column)*step-float64(row%2)*step/2, 20+float64(row)*size*1.5
				if far := math.Hypot(x-Width, y) / 620; far < 1 {
					hexagon(out, color.NRGBA{accent.R, accent.G, accent.B, uint8(90 * (1 - far))}, x, y, size-5, 2.5)
				}
			}
		}
	}
	return out
}

func logo(to *image.RGBA, data []byte, x, y, height, most int) (width int) {
	size, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width < 1 || size.Height < 1 || size.Width*size.Height > 4<<20 {
		return 0
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return 0
	}
	width = max(size.Width*height/size.Height, 1)
	if width > most {
		y += (height - max(height*most/width, 1)) / 2
		height, width = max(height*most/width, 1), most
	}
	draw.CatmullRom.Scale(to, image.Rect(x, y, x+width, y+height), picture, picture.Bounds(), draw.Over, nil)
	return width
}

// Draw makes a JPEG of the card.
func Draw(v Card) ([]byte, error) {
	for _, text := range []*string{&v.Site, &v.Kicker, &v.Title, &v.Text} {
		*text = plain(*text)
	}
	back, accent := parse(v.Background, color.RGBA{0x0b, 0x0d, 0x0f, 0xff}), readable(parse(v.Accent, color.RGBA{0xff, 0x9f, 0x24, 0xff}))
	out := backdrop(v, back, accent)
	const inner = Width - 2*margin

	x := margin
	if width := logo(out, v.Logo, margin, 56, 72, 480); width > 0 {
		x += width + 20
		if v.LogoOnly {
			v.Site = ""
		}
	}
	if v.Site != "" {
		p := bold.pen(32)
		p.write(out, white, float64(x), 103, p.fit(v.Site, float64(Width-margin-x)))
	}

	// From the bottom up, so that the title stands on what belongs to it.
	bottom := float64(Height - 64)
	switch {
	case len(v.Rows) > 0:
		rows := v.Rows[:min(len(v.Rows), 3)]
		const step = 62
		place, name, value := bold.pen(36), bold.pen(36), medium.pen(32)
		for i, row := range rows {
			y := bottom - float64(len(rows)-1-i)*step
			text := value.fit(plain(row.Value), inner/2)
			width := value.width(text)
			place.write(out, accent, margin, y, strconv.Itoa(i+1))
			name.write(out, white, margin+52, y, name.fit(plain(row.Label), inner-52-width-32))
			value.write(out, muted, Width-margin-width, y, text)
		}
		bottom -= float64(len(rows)-1)*step + 84
	case len(v.Facts) > 0:
		facts := v.Facts[:min(len(v.Facts), 4)]
		number, label := bold.pen(56), medium.pen(26)
		each := float64(inner) / float64(max(len(facts), 3))
		for i, fact := range facts {
			at := margin + float64(i)*each
			number.write(out, white, at, bottom-38, number.fit(plain(fact.Value), each-24))
			label.write(out, muted, at, bottom, label.fit(plain(fact.Label), each-24))
		}
		bottom -= 144
	case v.Text != "":
		p := medium.pen(34)
		lines := p.lines(v.Text, inner-60, 2)
		for i, line := range lines {
			p.write(out, muted, margin, bottom-float64(len(lines)-1-i)*46, line)
		}
		bottom -= float64(len(lines)-1)*46 + 68
	}
	size := 92.0
	title := bold.pen(size)
	for size > 60 && title.width(v.Title) > inner {
		size -= 8
		title = bold.pen(size)
	}
	// One long line is shortened; two only fit where nothing else needs the room.
	most := 1
	if len(v.Rows) == 0 {
		most = 2
	}
	lines := title.lines(v.Title, inner, most)
	for i, line := range lines {
		title.write(out, white, margin-3, bottom-float64(len(lines)-1-i)*size*1.05, line)
	}
	if v.Kicker != "" {
		p := bold.pen(30)
		p.write(out, accent, margin, bottom-float64(len(lines)-1)*size*1.05-size*0.95-6, p.fit(v.Kicker, inner))
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, out, &jpeg.Options{Quality: 90})
	return b.Bytes(), err
}
