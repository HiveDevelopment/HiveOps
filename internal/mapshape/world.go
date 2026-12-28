package mapshape

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The structures below were worked out from the files themselves and checked on
// 32 and 64 bit ones. Reading a file from start to end would need every kind of
// asset in it, so this looks for a few parts that are easy to recognise and
// accepts them only when their counts and references fit together.

type triangle [3]vec

const (
	worldVertex = 44 // position, then 1 or -1, colour, texture places, directions
	modelVertex = 32
	surfaceMin  = 20
)

type world struct {
	size                          int // of a pointer
	vertices, vertexCount         int
	indices, indexCount           int
	surfaces, surfaceCount, width int
}

// signed reports the 1 or -1 that every vertex has after its position.
func (z zone) signed(at int) bool { return z.u32(at+12)&0x7fffffff == 0x3f800000 }

// findWorld looks for the longest row of world vertices, then for the header in
// front of it, which gives the counts, and last for the surfaces.
func (z zone) findWorld() (world, bool) {
	var w world
	for phase := range worldVertex {
		start, count := 0, 0
		for at := phase; ; at += worldVertex {
			if z.has(at, worldVertex) && z.signed(at) {
				if count == 0 {
					start = at
				}
				count++
				continue
			}
			if count > w.vertexCount {
				w.vertices, w.vertexCount = start, count
			}
			count = 0
			if !z.has(at, worldVertex) {
				break
			}
		}
	}
	if w.vertexCount < 500 || !z.findCounts(&w) {
		return w, false
	}
	// Surfaces: layer data, first vertex, vertices, triangles, first index, then
	// a material and four small numbers.
	w.width = 16 + 2*w.size
	from, most := w.indices+2*w.indexCount, 0
	for phase := range w.width {
		start, count := 0, 0
		for at := from + phase; ; at += w.width {
			first, vertices, triangles, index := int(z.u32(at+4)), z.u16(at+8), z.u16(at+10), int(z.u32(at+12))
			if z.has(at, w.width) && vertices > 0 && first+vertices <= w.vertexCount && index+3*triangles <= w.indexCount {
				if count == 0 {
					start = at
				}
				count++
				continue
			}
			// Zeros and other data can look right too, but only the real list
			// uses most of the triangles.
			if count >= surfaceMin {
				if used := z.used(start, count, w.width); used > most {
					most, w.surfaces, w.surfaceCount = used, start, count
				}
			}
			count = 0
			if !z.has(at, w.width) {
				break
			}
		}
	}
	return w, 6*most > w.indexCount
}

// used counts the triangles of surfaces that start where the one before ended,
// as nearly all do in the real list.
func (z zone) used(start, count, width int) int {
	total := 0
	for at := start; at < start+(count-1)*width; at += width {
		if n := z.u16(at + 10); n > 0 && int(z.u32(at+12))+3*n == int(z.u32(at+width+12)) {
			total += n
		}
	}
	return total
}

func (z zone) findCounts(w *world) bool {
	for at := w.vertices - 4; at > 0; at-- {
		// The row can be a little longer than the real count, by chance.
		n := int(z.u32(at))
		if n > w.vertexCount || n < w.vertexCount-2 {
			continue
		}
		for _, size := range []int{4, 8} {
			// count, vertices, buffer, layer size, layer, buffer, count, indices
			layer, count := at+3*size, at+6*size
			if z.follows(at+size, size) && z.follows(layer+size, size) && z.follows(count+size, size) && z.u32(at+2*size) == 0 {
				start := w.vertices + n*worldVertex + int(z.u32(layer))
				if c := int(z.u32(count)); z.u32(layer) < 64<<20 && c%3 == 0 && c > 0 && z.has(start, 2*c) {
					w.size, w.vertexCount, w.indices, w.indexCount = size, n, start, c
					return true
				}
			}
		}
	}
	return false
}

func (z zone) worldTriangles(w world) []triangle {
	result, seen := []triangle{}, map[int]bool{}
	for i := range w.surfaceCount {
		at := w.surfaces + i*w.width
		first, triangles, index := int(z.u32(at+4)), z.u16(at+10), int(z.u32(at+12))
		if seen[index] {
			continue
		}
		seen[index] = true
		for t := range triangles {
			var v triangle
			ok := true
			for c := range 3 {
				n := first + z.u16(w.indices+2*(index+3*t+c))
				v[c] = z.vec(w.vertices + n*worldVertex)
				ok = ok && n < w.vertexCount && v[c].finite(1<<18)
			}
			if ok {
				result = append(result, v)
			}
		}
	}
	return result
}

type model struct {
	name      string
	triangles []triangle
	bounds    box
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9_.+ -]{2,100}$`)

// findModels reads the shapes that maps place many times, such as crates.
func (z zone) findModels(size int) []model {
	result := []model{}
	head := 2*size + 4 + 24
	if size == 8 {
		head += 4
	}
	for at := 0; at+head < len(z); at++ {
		if z[at] != 0xff || !z.follows(at, size) || !z.follows(at+size, size) {
			continue
		}
		count := z.u16(at + 2*size)
		if count < 1 || count > 64 {
			continue
		}
		end := at + head
		for end < len(z) && end < at+head+101 && z[end] != 0 {
			end++
		}
		name := string(z[at+head : min(end, len(z))])
		if !modelName.MatchString(name) {
			continue
		}
		if m, after, ok := z.model(end+1, count, size); ok {
			m.name = name
			result = append(result, m)
			at = after - 1
		}
	}
	return result
}

func (z zone) model(at, count, size int) (model, int, bool) {
	m := model{bounds: emptyBox()}
	surfaces, after, ok := z.surfaces(at, count, size, nil)
	if !ok {
		return m, 0, false
	}
	for _, s := range surfaces {
		for t := range s.triangles {
			var v triangle
			for c := range 3 {
				if v[c] = z.vec(s.vertexAt + z.u16(s.indexAt+6*t+2*c)*modelVertex); !v[c].finite(1 << 16) {
					return m, 0, false
				}
				m.bounds.take(v[c])
			}
			m.triangles = append(m.triangles, v)
		}
	}
	return m, after, true
}

// surface is one piece of a model: where its corners and triangles are in the
// file, and which bones move it. The corners that bend come first, by how many
// bones they follow, and then those that follow a single bone, in groups.
type surface struct {
	vertices, vertexAt, triangles, indexAt int
	blended                                [4]int
	blendAt                                int
	groups                                 [][2]int // bone and number of corners
}

// surfaces reads the pieces of a model that start at a place in the file. Some
// files keep equal data only once and refer to it. That can be followed when all
// models of the file are read in order, with what they shared so far.
func (z zone) surfaces(at, count, size int, known *shared) ([]surface, int, bool) {
	width := 64
	if size == 8 {
		width = 88
	}
	result, data := make([]surface, 0, count), at+count*width
	if !z.has(at, count*width) {
		return nil, 0, false
	}
	for i := range count {
		s := at + i*width
		v := surface{vertices: z.u16(s + 2), triangles: z.u16(s + 4)}
		// Where each field is, for both sizes.
		indexAt, blendAt, blend, vertexAt, lists, listAt := s+12, s+16, s+24, s+28, s+32, s+36
		if size == 8 {
			indexAt, blendAt, blend, vertexAt, lists, listAt = s+16, s+24, s+32, s+40, s+48, s+56
		}
		if v.vertices < 3 || v.triangles == 0 || z.u32(lists) > 256 || known == nil && (!z.follows(indexAt, size) || !z.follows(vertexAt, size)) {
			return nil, 0, false
		}
		if z.follows(blend, size) {
			v.blendAt = data
			for k := range v.blended {
				v.blended[k] = z.u16(blendAt + 2*k)
				data += 2 * (2*k + 1) * v.blended[k]
			}
		}
		if n := v.vertices * modelVertex; z.follows(vertexAt, size) {
			v.vertexAt = data
			data += n
			known.addCorners(v.vertexAt, n)
		} else if v.vertexAt = known.corners.find(z.u32(vertexAt), cornerBlock, n); v.vertexAt < 0 {
			return nil, 0, false
		}
		if !z.has(v.vertexAt, v.vertices*modelVertex) || !z.signed(v.vertexAt) || !z.signed(v.vertexAt+(v.vertices-1)*modelVertex) {
			return nil, 0, false
		}
		if n := int(z.u32(lists)); n > 0 && z.follows(listAt, size) {
			list := data
			data += n * (8 + size)
			for k := range n {
				group := list + k*(8+size)
				v.groups = append(v.groups, [2]int{z.u16(group) / 64, z.u16(group + 2)})
				if !z.follows(group+8, size) {
					continue
				}
				// A search tree: place, scale, nodes and leaves.
				nodes, leaves := int(z.u32(data+24)), int(z.u32(data+24+2*size))
				if nodes > 1<<20 || leaves > 1<<20 {
					return nil, 0, false
				}
				tree := data
				data += 24 + 4*size
				if z.follows(tree+24+size, size) {
					data += 16 * nodes
				}
				if z.follows(tree+24+3*size, size) {
					data += 2 * leaves
				}
			}
		}
		if n := 6 * v.triangles; z.follows(indexAt, size) {
			v.indexAt = data
			data += n
			known.addIndexes(v.indexAt, n)
		} else if v.indexAt = known.indexes.find(z.u32(indexAt), indexBlock, n); v.indexAt < 0 {
			return nil, 0, false
		}
		if !z.has(v.indexAt, 6*v.triangles) {
			return nil, 0, false
		}
		for t := range 3 * v.triangles {
			if z.u16(v.indexAt+2*t) >= v.vertices {
				return nil, 0, false
			}
		}
		result = append(result, v)
	}
	return result, data, true
}

type placement struct {
	origin vec
	axis   [3]vec
	scale  float64
	model  uint32 // the reference as the file has it
	bounds box
}

func (p placement) apply(v vec) vec {
	v = v.mul(p.scale)
	return p.origin.add(p.axis[0].mul(v[0])).add(p.axis[1].mul(v[1])).add(p.axis[2].mul(v[2]))
}

func (z zone) placed(at int) bool {
	if !z.has(at, 52) || !z.vec(at).finite(1<<18) {
		return false
	}
	if s := z.float(at + 48); !(s > 0.01 && s < 100) {
		return false
	}
	a, b, c := z.vec(at+12), z.vec(at+24), z.vec(at+36)
	return math.Abs(a.dot(a)-1) < 0.01 && math.Abs(b.dot(b)-1) < 0.01 && math.Abs(c.dot(c)-1) < 0.01 && math.Abs(a.dot(b)) < 0.01 && math.Abs(a.dot(c)) < 0.01
}

// findPlacements reads where the models stand. Their world bounds are in a list
// of their own right before the surfaces, in the same order.
func (z zone) findPlacements(w world) []placement {
	width := 76
	if w.size == 8 {
		width = 88
	}
	best, most := 0, 0
	for phase := range width {
		start, count := 0, 0
		for at := w.indices + phase; ; at += width {
			if z.placed(at) {
				if count == 0 {
					start = at
				}
				count++
				continue
			}
			if count > most {
				best, most = start, count
			}
			count = 0
			if !z.has(at, width) {
				break
			}
		}
	}
	result := make([]placement, 0, most)
	for i := range most {
		at := best + i*width
		ref := at + 52
		if w.size == 8 {
			ref = at + 56
		}
		result = append(result, placement{origin: z.vec(at), axis: [3]vec{z.vec(at + 12), z.vec(at + 24), z.vec(at + 36)}, scale: z.float(at + 48), model: z.u32(ref)})
	}
	// The row can have missed some at either end, so see which start fits best.
	const instance = 36
	start, fits := 0, 0
	for missed := range min(4000, w.surfaces/instance) {
		for _, from := range []int{w.surfaces - (most+missed)*instance, w.surfaces - most*instance + missed*instance} {
			good := 0
			for i := 0; i < most; i += max(1, most/64) {
				middle, half := z.vec(from+i*instance), z.vec(from+i*instance+12)
				if near := middle.sub(result[i].origin); half[0] > 0 && half[1] > 0 && half[2] > 0 && half.finite(1<<16) && near.length() <= 2*half.length() {
					good++
				}
			}
			if good > fits {
				start, fits = from, good
			}
		}
	}
	for i := range result {
		middle, half := z.vec(start+i*instance), z.vec(start+i*instance+12)
		result[i].bounds = box{middle.sub(half), middle.add(half)}
	}
	return result
}

var (
	entityText = regexp.MustCompile(`\{\s*["a-z][^{}\x00]+\}`)
	entityPair = regexp.MustCompile(`"?(\w{1,64})"?[ \t]+"([^"\n]{0,256})"`)
)

type spot struct {
	class string
	at    vec
}

// findSpots reads spawns and the corners of the overhead map, which tell where
// people play. The rest of a map is scenery.
func (z zone) findSpots() []spot {
	result := []spot{}
	for _, text := range entityText.FindAll(z, 200000) {
		if len(text) > 4000 {
			continue
		}
		class, origin, name := "", "", ""
		for _, pair := range entityPair.FindAllSubmatch(text, 32) {
			switch string(pair[1]) {
			case "classname":
				class = string(pair[2])
			case "targetname":
				name = string(pair[2])
			case "origin":
				origin = string(pair[2])
			}
		}
		if name == "minimap_corner" {
			class = name
		}
		if class != "minimap_corner" && !(strings.HasPrefix(class, "mp_") && strings.Contains(class, "spawn")) {
			continue
		}
		parts := strings.Fields(origin)
		if len(parts) != 3 {
			continue
		}
		var v vec
		ok := true
		for i := range v {
			var err error
			v[i], err = strconv.ParseFloat(parts[i], 64)
			ok = ok && err == nil
		}
		if ok && v.finite(1<<18) {
			result = append(result, spot{class, v})
		}
	}
	return result
}
