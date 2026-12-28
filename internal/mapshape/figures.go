package mapshape

import (
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The game keeps the corners and the triangles of all models of a file in two
// long rows of memory. References are places in those rows, plus one, with the
// number of the row in the highest bits.
const (
	cornerBlock = 6
	indexBlock  = 7
)

type stretch struct{ place, at, size int }
type sharedRow struct {
	next int
	list []stretch
}
type shared struct{ corners, indexes sharedRow }

func (r *sharedRow) add(at, size int) {
	r.next = (r.next + 15) &^ 15
	r.list = append(r.list, stretch{r.next, at, size})
	r.next += size
}

// find returns where in the file the data behind a reference is, or -1.
func (r *sharedRow) find(reference uint32, block, size int) int {
	place := int(reference) - 1
	if place>>28 != block {
		return -1
	}
	place &= 1<<28 - 1
	i := sort.Search(len(r.list), func(i int) bool { return r.list[i].place > place }) - 1
	if i < 0 || place+size > r.list[i].place+r.list[i].size {
		return -1
	}
	return r.list[i].at + place - r.list[i].place
}
func (s *shared) addCorners(at, size int) {
	if s != nil {
		s.corners.add(at, size)
	}
}
func (s *shared) addIndexes(at, size int) {
	if s != nil {
		s.indexes.add(at, size)
	}
}

// words reads the list of names at the start of a file, which bones refer to,
// and tells whether it is a 32 or 64 bit file.
func (z zone) words() ([]string, int) {
	for _, size := range []int{4, 8} {
		const start = 40
		count := int(z.u32(start))
		if count < 1 || count > 1<<16 || !z.follows(start+size, size) || !z.follows(start+3*size, size) {
			continue
		}
		list, at := start+4*size, start+4*size+count*size
		result := make([]string, count)
		for i := range result {
			if !z.follows(list+i*size, size) {
				continue
			}
			end := z.end(at, 1024)
			if end < 0 {
				return nil, 0
			}
			result[i], at = string(z[at:end]), end+1
		}
		return result, size
	}
	return nil, 0
}

// end finds the zero after a text.
func (z zone) end(at, longest int) int {
	for i := at; i < len(z) && i <= at+longest; i++ {
		if z[i] == 0 {
			return i
		}
	}
	return -1
}

type bone struct {
	name   string
	parent int
	turn   [4]float64 // x, y, z, w
	at     vec
}

// figure is a model with its bones, such as a soldier or a weapon.
type figure struct {
	name  string
	bones []bone
	lods  [][]surface // the finest first
	from  zone
}

var level = regexp.MustCompile(`_lod_?\d+$`)

// findFigures reads the models of a file whose bones are written out in it.
func (z zone) findFigures() []figure {
	words, size := z.words()
	if size == 0 {
		return nil
	}
	head := 36
	if size == 8 {
		head = 48
	}
	var known shared
	result, current := []figure{}, -1
	for at := 40; at+head < len(z); at++ {
		// Both start with a pointer: that of a name, or one to a name used before.
		if f, after, ok := z.figureHead(at, size, words); ok {
			f.from = z
			result, current = append(result, f), len(result)
			at = after - 1
			continue
		}
		if z[at] != 0xff || !z.follows(at, size) || !z.follows(at+size, size) {
			continue
		}
		count, end := z.u16(at+2*size), z.end(at+head, 100)
		if count < 1 || count > 64 || end < 0 || !modelName.Match(z[at+head:end]) {
			continue
		}
		before := known
		surfaces, after, ok := z.surfaces(end+1, count, size, &known)
		if !ok {
			known = before
			continue
		}
		if current >= 0 {
			f := &result[current]
			if f.name == "" {
				f.name = level.ReplaceAllString(string(z[at+head:end]), "")
			}
			f.lods = append(f.lods, surfaces)
		}
		at = after - 1
	}
	return slices.DeleteFunc(result, func(f figure) bool { return len(f.lods) == 0 || len(f.bones) == 0 })
}

// figureHead reads the start of a model: its bones and where they are at rest.
func (z zone) figureHead(at, size int, words []string) (figure, int, bool) {
	arrays, lods, width, whole := 36, 64, 44, 304
	if size == 8 {
		arrays, lods, width, whole = 40, 96, 56, 408
	}
	if !z.has(at, whole) || z.u32(at) == 0 || z.u32(at+size+4) != 0x3f800000 {
		return figure{}, 0, false
	}
	count, roots, pieces := int(z[at+size]), int(z[at+size+1]), int(z[at+size+2])
	if count == 0 || roots == 0 || roots > count || pieces == 0 {
		return figure{}, 0, false
	}
	// The pieces of all levels of detail follow each other.
	sum, last := 0, 0.0
	for i := range 4 {
		l := at + lods + i*width
		distance, n := z.float(l), z.u16(l+4)
		if n == 0 {
			break
		}
		if z.u16(l+6) != sum || !(distance > last) || distance > 1e7 {
			return figure{}, 0, false
		}
		sum, last = sum+n, distance
	}
	if sum != pieces {
		return figure{}, 0, false
	}
	f, data := figure{}, at+whole
	if z.follows(at, size) {
		end := z.end(data, 100)
		if end < 0 || !modelName.Match(z[data:end]) {
			return figure{}, 0, false
		}
		f.name, data = string(z[data:end]), end+1
	}
	part := func(i, bytes int) int {
		if bytes == 0 || !z.follows(at+arrays+i*size, size) {
			return -1
		}
		start := data
		data += bytes
		return start
	}
	children := count - roots
	names, parents := part(0, 2*count), part(1, children)
	part(2, 8*children)
	part(3, 12*children)
	part(4, count)
	rest := part(5, 32*count)
	if !z.has(at, data-at) {
		return figure{}, 0, false
	}
	// Repainted versions of a weapon refer to the bones of the first one.
	if names < 0 || rest < 0 || children > 0 && parents < 0 {
		return f, data, true
	}
	for i := range count {
		b := bone{parent: -1, at: z.vec(rest + 32*i + 16)}
		if n := z.u16(names + 2*i); n < len(words) {
			b.name = words[n]
		}
		for k := range b.turn {
			b.turn[k] = z.float(rest + 32*i + 4*k)
		}
		if i >= roots {
			if b.parent = i - int(z[parents+i-roots]); b.parent < 0 || b.parent >= i {
				return figure{}, 0, false
			}
		}
		if !b.at.finite(1<<16) || math.Abs(b.turn[0]*b.turn[0]+b.turn[1]*b.turn[1]+b.turn[2]*b.turn[2]+b.turn[3]*b.turn[3]-1) > 0.01 {
			return figure{}, 0, false
		}
		f.bones = append(f.bones, b)
	}
	return f, data, true
}

func (f figure) bone(name string) int {
	return slices.IndexFunc(f.bones, func(b bone) bool { return strings.EqualFold(b.name, name) })
}

// corner is one point of a model at rest.
type corner struct {
	at, normal vec
	bones      [4]int
	weights    [4]float64
}

// corners reads the points of one piece with the bones they follow.
func (f figure) corners(s surface) []corner {
	z, result := f.from, make([]corner, s.vertices)
	for i := range result {
		at := s.vertexAt + i*modelVertex
		c := &result[i]
		c.at, c.weights[0] = z.vec(at), 1
		// A direction in three bytes and a fourth for its length.
		if z.has(at, modelVertex) {
			b := z[at+24 : at+28]
			scale := (float64(b[3]) + 192) / 32385
			c.normal = vec{(float64(b[0]) - 127) * scale, (float64(b[1]) - 127) * scale, (float64(b[2]) - 127) * scale}
		}
	}
	i, at := 0, s.blendAt
	for more, n := range s.blended {
		for ; n > 0 && i < len(result); n, i = n-1, i+1 {
			c := &result[i]
			c.bones[0] = z.u16(at) / 64
			for k := 1; k <= more; k++ {
				c.bones[k] = z.u16(at+4*k-2) / 64
				c.weights[k] = float64(z.u16(at+4*k)) / 65536
				c.weights[0] -= c.weights[k]
			}
			at += 2 * (2*more + 1)
		}
	}
	for _, g := range s.groups {
		for n := g[1]; n > 0 && i < len(result); n, i = n-1, i+1 {
			result[i].bones[0] = g[0]
		}
	}
	return result
}
