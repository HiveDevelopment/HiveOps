package mapshape

import "math"

// match finds the shape behind every reference. The references are places in the
// game's memory, which cannot be followed here, but the file also has the world
// bounds of everything placed, and only the right shape fills all of them.
func match(placed []placement, models []model) map[uint32]int {
	groups := map[uint32][]placement{}
	for _, p := range placed {
		if size := p.bounds.max.sub(p.bounds.min); size[0] > 0 && size[1] > 0 && size[2] > 0 && size.finite(1<<17) {
			groups[p.model] = append(groups[p.model], p)
		}
	}
	result := map[uint32]int{}
	for _, p := range placed {
		result[p.model] = -1
	}
	for ref, group := range groups {
		step := max(1, len(group)/12)
		best := 0.25 // of the size, on average
		for i, m := range models {
			sum, n := 0.0, 0
			for k := 0; k < len(group) && sum < best*12; k += step {
				p := group[k]
				got := emptyBox()
				for corner := range 8 {
					v := m.bounds.min
					for a := range 3 {
						if corner>>a&1 == 1 {
							v[a] = m.bounds.max[a]
						}
					}
					got.take(p.apply(v))
				}
				worst := 0.0
				for a := range 3 {
					worst = max(worst, math.Abs(got.min[a]-p.bounds.min[a]), math.Abs(got.max[a]-p.bounds.max[a]))
				}
				sum, n = sum+worst/(p.bounds.max.sub(p.bounds.min).length()+1), n+1
			}
			if n > 0 && sum/float64(n) < best {
				best, result[ref] = sum/float64(n), i
			}
		}
	}
	return result
}
