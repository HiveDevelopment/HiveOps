package mapshape

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// zoneFile writes a made-up file in the layout of the game.
type zoneFile struct {
	file
	size  int
	words []string
}

func (f *zoneFile) pointer(follows bool) {
	if follows {
		f.next(f.size)
	} else {
		f.zero(f.size)
	}
}
func newZoneFile(size int, words ...string) *zoneFile {
	f := &zoneFile{size: size, words: words}
	f.zero(40)
	f.put(uint32(len(words)))
	f.zero(size - 4)
	f.next(size)
	f.zero(size) // the number of things in the file, which nothing here needs
	f.next(size)
	for range words {
		f.next(size)
	}
	for _, w := range words {
		f.put([]byte(w + "\x00"))
	}
	return f
}

// model writes one with a square on every bone. Later squares can refer to the
// triangles of the first one.
func (f *zoneFile) model(name string, bones []string, share uint32) {
	n := len(bones)
	f.next(f.size)
	f.put(uint8(n), uint8(1), uint8(n), uint8(0), float32(1), make([]byte, 24))
	f.pointer(true)
	for range 4 {
		f.pointer(n > 1)
	}
	f.pointer(true)
	f.pointer(false)
	for i := range 4 {
		if i == 0 {
			f.put(float32(100), uint16(n), uint16(0))
		} else {
			f.put(float32(1000000), uint16(0), uint16(0))
		}
		f.zero(f.size + 24 + f.size + 4 + f.size - 4)
	}
	whole := 304 - 240
	if f.size == 8 {
		whole = 408 - 320
	}
	f.zero(whole)
	f.put([]byte(name + "\x00"))
	for _, b := range bones {
		f.put(uint16(slices.Index(f.words, b)))
	}
	for i := 1; i < n; i++ {
		f.put(uint8(1)) // each hangs on the one before
	}
	if n > 1 {
		f.zero((n-1)*20 + n)
	}
	for i := range n {
		f.put([4]float32{0, 0, 0, 1}, float32(i*10), float32(0), float32(5), float32(2))
	}

	f.next(2 * f.size)
	f.put(uint16(n), uint16(0), make([]byte, 24))
	if f.size == 8 {
		f.zero(4)
	}
	f.put([]byte(name + "_lod0\x00"))
	for i := range n {
		f.put(uint16(0), uint16(4), uint16(2), make([]byte, 6))
		if f.size == 8 {
			f.zero(4)
		}
		if i > 0 && share > 0 {
			f.put(share)
			f.zero(f.size - 4)
		} else {
			f.next(f.size)
		}
		f.zero(8 + f.size)
		f.next(f.size)
		f.put(uint32(1))
		f.zero(f.size - 4)
		f.next(f.size)
		f.zero(24)
	}
	for i := range n {
		for _, c := range [][2]float32{{0, 0}, {4, 0}, {4, 4}, {0, 4}} {
			f.put(float32(i*10)+c[0], c[1], float32(5), float32(1), uint32(0), uint32(0), [4]uint8{127, 127, 254, 63}, uint32(0))
		}
		f.put(uint16(i*64), uint16(4), uint16(0), uint16(2))
		f.zero(f.size)
		if i == 0 || share == 0 {
			f.put([]uint16{0, 1, 2, 0, 2, 3})
		}
	}
}

func TestFindFigures(t *testing.T) {
	for _, size := range []int{4, 8} {
		f := newZoneFile(size, "", "tag_weapon", "tag_silencer")
		f.model("weapon_test", []string{"tag_weapon", "tag_silencer"}, 7<<28+1)
		f.zero(600)
		z := zone(f.Bytes())
		found := z.findFigures()
		if len(found) != 1 || found[0].name != "weapon_test" || len(found[0].bones) != 2 || len(found[0].lods) != 1 || len(found[0].lods[0]) != 2 {
			t.Fatalf("%d bit: %+v", size*8, found)
		}
		m := found[0]
		if m.bones[1].name != "tag_silencer" || m.bones[1].parent != 0 || m.bones[1].at != (vec{10, 0, 5}) {
			t.Fatalf("%+v", m.bones)
		}
		c := m.corners(m.lods[0][1])
		if len(c) != 4 || c[2].at != (vec{14, 4, 5}) || c[2].bones[0] != 1 || c[2].normal.sub(vec{0, 0, 1}).length() > 0.01 {
			t.Fatalf("%+v", c)
		}
		if m.lods[0][0].indexAt != m.lods[0][1].indexAt {
			t.Fatal("shared triangles were not found")
		}

		v := figures{Weapons: map[string]gun{}, owner: map[string]string{}}
		v.weapon(m)
		other := m
		other.name = "weapon_other"
		v.weapon(other)
		if len(v.Extras) != 1 || len(v.Weapons["weapon_other"].Parts) != 1 || v.Weapons["weapon_other"].Tags["tag_silencer"] != [3]float32{10, 0, 5} || v.Corners != 12 {
			t.Fatalf("%+v", v)
		}
	}
	// Whatever a damaged file says, nothing outside it is read.
	f := newZoneFile(8, "", "tag_weapon", "tag_silencer")
	f.model("weapon_test", []string{"tag_weapon", "tag_silencer"}, 0)
	whole := f.Bytes()
	for n := 0; n < len(whole); n += 7 {
		zone(whole[:n]).findFigures()
	}
	for n := range whole {
		b := bytes.Clone(whole)
		b[n] ^= 0xff
		for _, m := range zone(b).findFigures() {
			for _, l := range m.lods {
				for _, s := range l {
					m.corners(s)
				}
			}
			v := figures{Weapons: map[string]gun{}, owner: map[string]string{}}
			v.weapon(m)
		}
	}
}

func TestDrawFigures(t *testing.T) {
	game := t.TempDir()
	write := func(name string, f *zoneFile) {
		if err := os.WriteFile(filepath.Join(game, name), append(append([]byte("IWffu100"), make([]byte, 13)...), pack(f.Bytes(), 6)...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	guns := newZoneFile(8, "", "tag_weapon", "tag_silencer")
	guns.model("weapon_test", []string{"tag_weapon", "tag_silencer"}, 0)
	guns.model("weapon_test_clip", []string{"tag_weapon"}, 0)
	guns.zero(2000)
	write("common_mp.ff", guns)
	if _, _, err := drawFigures(context.Background(), game); err == nil {
		t.Fatal("found soldiers where there are none")
	}
	army := newZoneFile(8, append([]string{""}, joints...)...)
	army.model("mp_body_us_army_assault_a", joints, 0)
	army.model("head_us_army_a", []string{"j_spine4", "j_neck", "j_head"}, 0)
	army.zero(2000)
	write("iw4x_team_us_army.ff", army)
	v, data, err := drawFigures(context.Background(), game)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Soldiers) != 2 || len(v.Soldiers[0].Joints) != len(joints) || v.Soldiers[0].Count != 6*(len(joints)+3) || len(v.Weapons) != 1 {
		t.Fatalf("%+v", v)
	}
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil || string(b[:8]) != FiguresMagic {
		t.Fatal(err)
	}
	n := int(binary.LittleEndian.Uint32(b[8:]))
	var head figures
	if err = json.Unmarshal(b[12:12+n], &head); err != nil || n%4 != 0 || len(b) != 12+n+16*head.Corners+4*head.Indexes {
		t.Fatal(err, n, len(b), head)
	}
}
