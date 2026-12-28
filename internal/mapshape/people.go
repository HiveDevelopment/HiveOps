package mapshape

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	// FiguresFile holds the soldiers and weapons, beside the drawings of the maps.
	FiguresFile = "figures.hivefigures"
	// FiguresMagic starts it. What follows, all little endian: the length of a
	// JSON text and the text, which says what is where, filled up with spaces to a
	// multiple of four; then every corner in 16 bytes: its place in 1/256 inches as
	// three 16 bit numbers and two empty bytes, its normal in three bytes and an
	// empty one, two joints, how much of 255 belongs to the first, and an empty
	// byte; then the corners of the triangles as 32 bit numbers.
	FiguresMagic = "HIVEFIG1"
)

// joints are the places where the figures bend. Everything else, such as a
// finger, moves with the nearest one towards the hips.
var joints = []string{
	"j_mainroot", "j_spineupper", "j_spine4", "j_neck", "j_head",
	"j_shoulder_le", "j_elbow_le", "j_wrist_le", "j_shoulder_ri", "j_elbow_ri", "j_wrist_ri",
	"j_hip_le", "j_knee_le", "j_ankle_le", "j_hip_ri", "j_knee_ri", "j_ankle_ri",
}

// Weapons carry every attachment they can have. These look the same on all of
// them, so one copy is kept.
var extras = []string{"tag_acog_2", "tag_eotech", "tag_red_dot", "tag_thermal_scope", "tag_heartbeat", "tag_silencer", "tag_m203", "tag_gp25", "tag_shotgun"}

var (
	weaponModel = regexp.MustCompile(`^(weapon|worldmodel)_`)
	notHeld     = regexp.MustCompile(`_(clip|stow|bombsquad|burnt|ac130|pack|bag|grenadebag|viewmodel)(_|$)|_stow_`)
	bodies      = regexp.MustCompile(`(?i)^(mp_)?body_.*assault`)
	heads       = regexp.MustCompile(`(?i)^head_`)
	special     = regexp.MustCompile(`(?i)riot|sniper|ghillie`)
)

type part struct {
	Tag   string `json:"tag"`
	First int    `json:"first"`
	Count int    `json:"count"`
}
type soldier struct {
	First  int          `json:"first"`
	Count  int          `json:"count"`
	Joints [][3]float32 `json:"joints"`
}
type gun struct {
	Parts []part                `json:"parts"`
	Tags  map[string][3]float32 `json:"tags"`
}
type figures struct {
	Corners  int            `json:"corners"`
	Indexes  int            `json:"indexes"`
	Soldiers []soldier      `json:"soldiers"` // of the first and the second team
	Weapons  map[string]gun `json:"weapons"`
	Extras   []part         `json:"extras"`

	points, places []byte
	owner          map[string]string // the weapon each extra was taken from
}

func small(v vec) [3]float32 { return [3]float32{float32(v[0]), float32(v[1]), float32(v[2])} }

// add stores one piece of a model and returns how many triangle corners it has.
func (f *figures) add(from figure, s surface, change func(corner) (vec, vec, [4]int)) int {
	for _, c := range from.corners(s) {
		at, normal, moved := change(c)
		var share [32]float64
		for i, n := range moved {
			share[min(max(n, 0), 31)] += c.weights[i]
		}
		first, second := 0, 0
		for i, v := range share {
			if v > share[first] {
				first = i
			}
		}
		for i, v := range share {
			if i != first && (second == first || v > share[second]) {
				second = i
			}
		}
		whole := max(share[first]+share[second], 0.001)
		var b [16]byte
		for i := range 3 {
			binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(math.Round(min(max(at[i]*256, -32767), 32767)))))
			b[8+i] = byte(int8(math.Round(min(max(normal[i], -1), 1) * 127)))
		}
		b[12], b[13], b[14] = byte(first), byte(second), byte(math.Round(share[first]/whole*255))
		f.points = append(f.points, b[:]...)
	}
	for i := range 3 * s.triangles {
		f.places = binary.LittleEndian.AppendUint32(f.places, uint32(f.Corners+from.from.u16(s.indexAt+2*i)))
	}
	f.Corners += s.vertices
	f.Indexes += 3 * s.triangles
	return 3 * s.triangles
}

// turned rotates a direction by a quaternion.
func turned(q [4]float64, v vec) vec {
	axis := vec{q[0], q[1], q[2]}
	t := axis.cross(v).mul(2)
	return v.add(t.mul(q[3])).add(axis.cross(t))
}
func back(q [4]float64) [4]float64 { return [4]float64{-q[0], -q[1], -q[2], q[3]} }

// about returns the turn about an axis.
func about(axis vec, angle float64) [4]float64 {
	axis = axis.mul(math.Sin(angle/2) / max(axis.length(), 1e-9))
	return [4]float64{axis[0], axis[1], axis[2], math.Cos(angle / 2)}
}

// fist closes the hands of a body around something, as they are open at rest.
func (f figure) fist(b int, p vec, direction bool) vec {
	for ; b >= 0; b = f.bones[b].parent {
		name := strings.ToLower(f.bones[b].name)
		finger := strings.HasPrefix(name, "j_index") || strings.HasPrefix(name, "j_mid_") || strings.HasPrefix(name, "j_ring") || strings.HasPrefix(name, "j_pinky")
		if !finger || len(name) < 3 {
			continue
		}
		// Bent further the way the finger is bent already.
		stem := name[:len(name)-1]
		one, two, three := f.bone(stem+"1"), f.bone(stem+"2"), f.bone(stem+"3")
		if one < 0 || two < 0 || three < 0 {
			continue
		}
		axis := f.bones[two].at.sub(f.bones[one].at).cross(f.bones[three].at.sub(f.bones[two].at))
		if axis.length() < 1e-4 {
			continue
		}
		if q := about(axis, 0.7); direction {
			p = turned(q, p)
		} else {
			p = turned(q, p.sub(f.bones[b].at)).add(f.bones[b].at)
		}
	}
	return p
}

// person puts a head on a body.
func (f *figures) person(body, head figure) bool {
	place := func(m figure) []int {
		result := make([]int, len(m.bones))
		for i, b := range m.bones {
			if result[i] = slices.Index(joints, strings.ToLower(b.name)); result[i] < 0 && b.parent >= 0 {
				result[i] = result[b.parent]
			}
			result[i] = max(result[i], 0)
		}
		return result
	}
	s := soldier{First: f.Indexes}
	for _, name := range joints {
		i := body.bone(name)
		if i < 0 {
			return false
		}
		s.Joints = append(s.Joints, small(body.bones[i].at))
	}
	root := -1
	if len(head.bones) > 0 {
		root = body.bone(head.bones[0].name)
	}
	if root < 0 {
		return false
	}
	follow := func(m figure, places []int, c corner) (moved [4]int) {
		for i, b := range c.bones {
			if b < len(places) {
				moved[i] = places[b]
			}
		}
		return moved
	}
	places := place(body)
	for _, piece := range body.lods[min(1, len(body.lods)-1)] {
		s.Count += f.add(body, piece, func(c corner) (vec, vec, [4]int) {
			var at, normal vec
			for i, w := range c.weights {
				if w > 0 && c.bones[i] < len(body.bones) {
					at, normal = at.add(body.fist(c.bones[i], c.at, false).mul(w)), normal.add(body.fist(c.bones[i], c.normal, true).mul(w))
				}
			}
			return at, normal, follow(body, places, c)
		})
	}
	// Heads are kept as if the bone they sit on were the middle of the world.
	from, to := head.bones[0], body.bones[root]
	places = place(head)
	for i, b := range head.bones {
		if slices.Index(joints, strings.ToLower(b.name)) < 0 && b.parent < 0 {
			places[i] = 2
		}
	}
	for _, piece := range head.lods[min(1, len(head.lods)-1)] {
		s.Count += f.add(head, piece, func(c corner) (vec, vec, [4]int) {
			at := turned(to.turn, turned(back(from.turn), c.at.sub(from.at))).add(to.at)
			return at, turned(to.turn, turned(back(from.turn), c.normal)), follow(head, places, c)
		})
	}
	f.Soldiers = append(f.Soldiers, s)
	return true
}

func (f *figures) weapon(m figure) {
	v := gun{Parts: []part{}, Tags: map[string][3]float32{}}
	for _, piece := range m.lods[0] {
		tag := ""
		if c := m.corners(piece); len(c) > 0 && c[0].bones[0] < len(m.bones) {
			tag = strings.ToLower(m.bones[c[0].bones[0]].name)
		}
		where := vec{}
		if slices.Contains(extras, tag) {
			where = m.bones[m.bone(tag)].at
			v.Tags[tag] = small(where)
			// Kept from the first weapon that has it.
			if f.owner[tag] == "" {
				f.owner[tag] = m.name
			} else if f.owner[tag] != m.name {
				continue
			}
		}
		p := part{Tag: tag, First: f.Indexes}
		p.Count = f.add(m, piece, func(c corner) (vec, vec, [4]int) { return c.at.sub(where), c.normal, [4]int{} })
		if slices.Contains(extras, tag) {
			f.Extras = append(f.Extras, p)
		} else {
			v.Parts = append(v.Parts, p)
		}
	}
	if len(v.Parts) > 0 {
		f.Weapons[m.name] = v
	}
}

// words that two names share, such as those of a body and its head.
func alike(a, b string) int {
	n, other := 0, strings.Split(strings.ToLower(b), "_")
	for _, word := range strings.Split(strings.ToLower(a), "_") {
		if len(word) > 1 && slices.Contains(other, word) {
			n++
		}
	}
	return n
}

// team adds the soldier of a file whose name fits best to the words.
func (f *figures) team(all []figure, words string, taken *string) bool {
	best := func(pattern *regexp.Regexp, words string) *figure {
		var result *figure
		for i := range all {
			if m := &all[i]; pattern.MatchString(m.name) && !special.MatchString(m.name) && m.name != *taken && (result == nil || alike(m.name, words) > alike(result.name, words)) {
				result = m
			}
		}
		return result
	}
	body := best(bodies, words)
	if body == nil {
		return false
	}
	head := best(heads, body.name)
	if head == nil || !f.person(*body, *head) {
		return false
	}
	*taken = body.name
	return true
}

// gameFiles lists the files of the game that may hold soldiers and weapons.
func gameFiles(ctx context.Context, game string) (weapons, teams, maps []string) {
	_ = filepath.WalkDir(game, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil // one closed folder does not end the search
		}
		name := strings.ToLower(entry.Name())
		if entry.IsDir() || !strings.HasSuffix(name, ".ff") || strings.HasSuffix(name, "_load.ff") {
			return nil
		}
		switch {
		case name == "common_mp.ff", name == "mod.ff", strings.HasSuffix(name, "patch_mp.ff") && !strings.Contains(name, "localized"):
			weapons = append(weapons, path)
		case strings.Contains(name, "team_"):
			teams = append(teams, path)
		case strings.HasPrefix(name, "mp_"):
			maps = append(maps, path)
		}
		return nil
	})
	// The weapons of the game itself come first.
	slices.SortStableFunc(weapons, func(a, b string) int {
		own := func(p string) int {
			if strings.EqualFold(filepath.Base(p), "common_mp.ff") {
				return 0
			}
			return 1
		}
		return own(a) - own(b)
	})
	return weapons, teams, maps
}

// drawFigures collects the soldiers and weapons of the owner's own game.
func drawFigures(ctx context.Context, game string) (figures, []byte, error) {
	f := figures{Weapons: map[string]gun{}, owner: map[string]string{}}
	weapons, teams, maps := gameFiles(ctx, game)
	common := false
	for _, path := range weapons {
		if ctx.Err() != nil {
			return f, nil, ctx.Err()
		}
		own := strings.EqualFold(filepath.Base(path), "common_mp.ff")
		if own && common {
			continue // the same weapons, made for another version
		}
		z, err := openZone(path)
		if err != nil {
			continue
		}
		before := len(f.Weapons)
		for _, m := range z.findFigures() {
			if _, known := f.Weapons[m.name]; !known && weaponModel.MatchString(m.name) && !notHeld.MatchString(m.name) {
				f.weapon(m)
			}
		}
		common = common || own && len(f.Weapons) > before
	}

	taken := ""
	for _, side := range [][]string{{"us_army", "socom", "sas", "usmc", "seals"}, {"opforce", "opfor", "spetsnaz", "militia"}} {
		wanted, found := len(f.Soldiers)+1, false
		for _, word := range side {
			for _, path := range teams {
				if ctx.Err() != nil {
					return f, nil, ctx.Err()
				}
				if found || !strings.Contains(strings.ToLower(filepath.Base(path)), word) {
					continue
				}
				if z, err := openZone(path); err == nil {
					found = f.team(z.findFigures(), word, &taken)
				}
			}
		}
		// The game as it was sold keeps the soldiers in its maps.
		for _, path := range maps[:min(len(maps), 6)] {
			if found || ctx.Err() != nil {
				break
			}
			if z, err := openZone(path); err == nil {
				found = f.team(z.findFigures(), strings.Join(side, "_"), &taken)
			}
		}
		if len(f.Soldiers) < wanted {
			break
		}
	}
	if len(f.Soldiers) == 0 {
		return f, nil, errors.New("no soldiers were found in the files of the game")
	}
	if len(f.Soldiers) == 1 {
		f.Soldiers = append(f.Soldiers, f.Soldiers[0])
	}
	data, err := f.pack()
	return f, data, err
}

func (f figures) pack() ([]byte, error) {
	text, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	for len(text)%4 != 0 {
		text = append(text, ' ')
	}
	var out bytes.Buffer
	packed, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	for _, part := range [][]byte{[]byte(FiguresMagic), binary.LittleEndian.AppendUint32(nil, uint32(len(text))), text, f.points, f.places} {
		if _, err = io.Copy(packed, bytes.NewReader(part)); err != nil {
			return nil, err
		}
	}
	if err = packed.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
