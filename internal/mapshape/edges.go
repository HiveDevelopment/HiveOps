package mapshape

import (
	"math"
	"sort"
)

type segment [2]vec

const (
	shortest = 5.0  // game units, about 13 cm; shorter lines are only noise
	sharp    = 0.88 // about 28 degrees; flatter folds are not drawn
	loose    = 0.6  // how far apart lines may be that count as one
)

// outline returns the lines somebody would draw: where a surface ends or folds.
// Maps are cut into many flat pieces whose corners do not meet, so all edges on
// one line are looked at together instead of comparing whole edges.
func outline(triangles []triangle, least float64) []segment {
	type edge struct {
		from, to float64
		normal   vec
	}
	type line struct {
		at, direction vec
		edges         []edge
	}
	cells, lines := map[[3]int32][]int32{}, []line{}
	cell := func(p vec) [3]int32 {
		return [3]int32{int32(math.Floor(p[0])), int32(math.Floor(p[1])), int32(math.Floor(p[2]))}
	}
	find := func(at, direction vec) int32 {
		c := cell(at)
		for i := range int32(27) {
			for _, n := range cells[[3]int32{c[0] + i%3 - 1, c[1] + i/3%3 - 1, c[2] + i/9 - 1}] {
				if lines[n].direction.dot(direction) > 0.99995 && lines[n].at.sub(at).length() < loose {
					return n
				}
			}
		}
		lines = append(lines, line{at: at, direction: direction})
		n := int32(len(lines) - 1)
		cells[c] = append(cells[c], n)
		return n
	}
	for _, t := range triangles {
		normal := t[1].sub(t[0]).cross(t[2].sub(t[0]))
		area := normal.length()
		if area < 0.01 {
			continue
		}
		normal = normal.mul(1 / area)
		for i := range 3 {
			a, b := t[i], t[(i+1)%3]
			direction := b.sub(a)
			size := direction.length()
			if size < 0.05 {
				continue
			}
			direction = direction.mul(1 / size)
			for _, v := range direction {
				if v < -1e-3 {
					direction = direction.mul(-1)
				}
				if math.Abs(v) > 1e-3 {
					break
				}
			}
			from, to := a.dot(direction), b.dot(direction)
			n := find(a.sub(direction.mul(from)), direction)
			lines[n].edges = append(lines[n].edges, edge{min(from, to), max(from, to), normal})
		}
	}
	result := []segment{}
	for _, l := range lines {
		cuts := make([]float64, 0, 2*len(l.edges))
		for _, e := range l.edges {
			cuts = append(cuts, e.from, e.to)
		}
		sort.Float64s(cuts)
		sort.Slice(l.edges, func(i, j int) bool { return l.edges[i].from < l.edges[j].from })
		start, end, open := 0.0, 0.0, false
		finish := func() {
			if open && end-start >= least {
				result = append(result, segment{l.at.add(l.direction.mul(start)), l.at.add(l.direction.mul(end))})
			}
			open = false
		}
		for i := 1; i < len(cuts); i++ {
			if cuts[i]-cuts[i-1] < 0.1 {
				continue
			}
			middle := (cuts[i] + cuts[i-1]) / 2
			var first vec
			count, fold := 0, false
			for _, e := range l.edges {
				if e.from > middle {
					break
				}
				if e.to < middle {
					continue
				}
				if count == 0 {
					first = e.normal
				} else if math.Abs(first.dot(e.normal)) < sharp {
					fold = true
				}
				count++
			}
			if count == 1 || fold {
				if !open || cuts[i-1]-end > 0.2 {
					finish()
					start, open = cuts[i-1], true
				}
				end = cuts[i]
			} else if count > 0 {
				finish()
			}
		}
		finish()
	}
	return result
}
