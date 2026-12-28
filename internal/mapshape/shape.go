package mapshape

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"math"
	"regexp"
)

// Magic starts every drawing. What follows, all little endian: the box people
// play in as six floats, the number of shapes, instances, points, triangle
// corners and line ends, a table with a row for every shape, the instances as
// twelve floats each, the points as three 16 bit numbers each, and the corners
// and ends as 32 bit places in the points of their shape. The first shape is
// the map itself, and the others are models that stand in it many times.
const Magic = "HIVEMAP2"

// row describes one shape. A point is Origin + Step times its three numbers.
type row struct {
	Origin                      [3]float32
	Step                        float32
	Points, Faces, Lines, Times uint32
}

// Drawing is one finished map.
type Drawing struct {
	Points, Triangles, Lines int
	// Models tells how many of the placed models are in it, Placed how many
	// there are near where people play.
	Models, Placed int
	Drawn          int    // triangles with every model counted as often as it stands
	Data           []byte // compressed with gzip
}

// Plants are thousands of crossed pictures that would only be a tangle.
var plants = regexp.MustCompile(`(?i)grass|foliage|bush|fern|shrub|weed|ivy|vine|flower|leaves`)

const (
	around = 900.0 // how far past the spawns the drawing goes
	above  = 1500.0
	below  = 500.0

	smallest = 20.0 // models below this size, such as cups, are left out
	plenty   = 400  // triangles in one model
	heavy    = 500000
)

// Draw reads one map file.
func Draw(path string) (Drawing, error) {
	z, err := openZone(path)
	if err != nil {
		return Drawing{}, err
	}
	return z.draw()
}

func (z zone) draw() (Drawing, error) {
	w, ok := z.findWorld()
	if !ok {
		return Drawing{}, errors.New("the shape of the map was not found in the file")
	}
	play := emptyBox()
	for _, s := range z.findSpots() {
		play.take(s.at)
	}
	surfaces := z.worldTriangles(w)
	if play.max[0] < play.min[0] {
		return Drawing{}, errors.New("the file has no spawns, so this is not a multiplayer map")
	}
	area := box{play.min.sub(vec{around, around, below}), play.max.add(vec{around, around, above})}
	near := func(t triangle) bool {
		// Huge faces are ground and sky far outside.
		for i := range 3 {
			if t[i].sub(t[(i+1)%3]).length() > 6000 {
				return false
			}
		}
		return area.holds(t[0]) && area.holds(t[1]) && area.holds(t[2])
	}
	world := newBuilder(area)
	kept := surfaces[:0]
	for _, t := range surfaces {
		if near(t) {
			kept = append(kept, t)
			world.face(t)
		}
	}
	for _, s := range outline(kept, shortest) {
		world.line(s)
	}
	if len(world.lines) == 0 {
		return Drawing{}, errors.New("nothing was found near where people play")
	}

	models, placed := z.findModels(w.size), z.findPlacements(w)
	shapes, simple := match(placed, models), simpler(models)
	result, instances := Drawing{}, map[int][]placement{}
	for _, p := range placed {
		if !area.holds(p.origin) {
			continue
		}
		i := shapes[p.model]
		if i >= 0 && (plants.MatchString(models[i].name) || models[i].bounds.max.sub(models[i].bounds.min).length()*p.scale < smallest) {
			continue
		}
		result.Placed++
		if i >= 0 {
			result.Models++
			instances[simple[i]] = append(instances[simple[i]], p)
		}
	}

	rows := []row{world.row(1)}
	points, faces, lines := world.points, world.faces, world.lines
	places := []float32{1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0}
	for i, m := range models {
		// Woods without a simple version of their trees would be too much to draw.
		if n := len(instances[i]); n == 0 || len(m.triangles) > plenty && n*len(m.triangles) > heavy {
			result.Models -= n
			continue
		}
		b := newBuilder(m.bounds)
		for _, t := range m.triangles {
			b.face(t)
		}
		for _, s := range outline(m.triangles, shortest) {
			b.line(s)
		}
		rows = append(rows, b.row(len(instances[i])))
		points, faces, lines = append(points, b.points...), append(faces, b.faces...), append(lines, b.lines...)
		for _, p := range instances[i] {
			for _, v := range []vec{p.axis[0].mul(p.scale), p.axis[1].mul(p.scale), p.axis[2].mul(p.scale), p.origin} {
				places = append(places, float32(v[0]), float32(v[1]), float32(v[2]))
			}
		}
		result.Drawn += len(b.faces) / 3 * len(instances[i])
	}
	result.Drawn += len(world.faces) / 3
	head := []uint32{uint32(len(rows)), uint32(len(places) / 12), uint32(len(points) / 3), uint32(len(faces)), uint32(len(lines))}
	result.Points, result.Triangles, result.Lines = len(points)/3, len(faces)/3, len(lines)/2
	if len(points)%2 == 1 {
		points = append(points, 0) // keeps what follows on a multiple of four
	}
	var out bytes.Buffer
	packed, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	limits := []float32{}
	for _, v := range []vec{play.min, play.max} {
		limits = append(limits, float32(v[0]), float32(v[1]), float32(v[2]))
	}
	for _, part := range []any{[]byte(Magic), limits, head, rows, places, points, faces, lines} {
		if err := binary.Write(packed, binary.LittleEndian, part); err != nil {
			return Drawing{}, err
		}
	}
	if err := packed.Close(); err != nil {
		return Drawing{}, err
	}
	result.Data = out.Bytes()
	return result, nil
}

var detail = regexp.MustCompile(`(?i)_?lod\d+$`)

// simpler picks, for every model, the version that is easiest to draw but still
// has its form. The game brings up to four for different distances.
func simpler(models []model) []int {
	groups := map[string][]int{}
	for i, m := range models {
		if name := detail.ReplaceAllString(m.name, ""); name != m.name {
			groups[name] = append(groups[name], i)
		}
	}
	result := make([]int, len(models))
	for i, m := range models {
		result[i] = i
		size := m.bounds.max.sub(m.bounds.min).length()
		for _, k := range groups[detail.ReplaceAllString(m.name, "")] {
			other, chosen := models[k], models[result[i]]
			if other.bounds.max.sub(m.bounds.max).length()+other.bounds.min.sub(m.bounds.min).length() > 0.15*size {
				continue
			}
			// Up to this many triangles more detail is better, above it less.
			a, b := len(other.triangles), len(chosen.triangles)
			if b > plenty && a < b || b <= plenty && a <= plenty && a > b {
				result[i] = k
			}
		}
	}
	return result
}

type builder struct {
	origin vec
	step   float64
	places map[[3]uint16]uint32
	points []uint16
	faces  []uint32
	lines  []uint32
}

func newBuilder(area box) builder {
	b := builder{origin: area.min, step: 0.03125, places: map[[3]uint16]uint32{}}
	for _, v := range area.max.sub(area.min) {
		b.step = max(b.step, v/65000)
	}
	return b
}

func (b *builder) row(times int) row {
	return row{[3]float32{float32(b.origin[0]), float32(b.origin[1]), float32(b.origin[2])}, float32(b.step), uint32(len(b.points) / 3), uint32(len(b.faces)), uint32(len(b.lines)), uint32(times)}
}

func (b *builder) point(p vec) uint32 {
	var k [3]uint16
	for i := range k {
		k[i] = uint16(math.Round(min(max((p[i]-b.origin[i])/b.step, 0), 65535)))
	}
	n, ok := b.places[k]
	if !ok {
		n = uint32(len(b.points) / 3)
		b.places[k] = n
		b.points = append(b.points, k[:]...)
	}
	return n
}

func (b *builder) face(t triangle) {
	// Tiny faces hide nothing that could be seen.
	if t[1].sub(t[0]).cross(t[2].sub(t[0])).length() < 4 {
		return
	}
	b.faces = append(b.faces, b.point(t[0]), b.point(t[1]), b.point(t[2]))
}

func (b *builder) line(s segment) {
	if from, to := b.point(s[0]), b.point(s[1]); from != to {
		b.lines = append(b.lines, from, to)
	}
}
