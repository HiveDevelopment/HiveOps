package mapshape

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/binary"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// file writes a made-up map in the layout of the game: a floor of 10 by 20
// tiles, and one crate that stands on it twice.
type file struct{ bytes.Buffer }

func (f *file) put(values ...any) {
	for _, v := range values {
		if err := binary.Write(f, binary.LittleEndian, v); err != nil {
			panic(err)
		}
	}
}
func (f *file) next(size int) { f.Write(bytes.Repeat([]byte{0xff}, size)) }
func (f *file) zero(n int)    { f.Write(make([]byte, n)) }

func made(size int, spawns bool) []byte {
	var f file
	f.zero(64)
	// The crate, 50 units wide.
	f.next(size)
	f.next(size)
	f.put(uint16(1))
	f.zero(2 + 24)
	if size == 8 {
		f.zero(4)
	}
	f.WriteString("test_crate\x00")
	surface := make([]byte, map[int]int{4: 64, 8: 88}[size])
	binary.LittleEndian.PutUint16(surface[2:], 8)
	binary.LittleEndian.PutUint16(surface[4:], 12)
	for _, at := range map[int][]int{4: {12, 28}, 8: {16, 40}}[size] {
		copy(surface[at:], bytes.Repeat([]byte{0xff}, size))
	}
	f.Write(surface)
	for i := range 8 {
		f.put(float32(i&1*50), float32(i>>1&1*50), float32(i>>2*50), float32(1))
		f.zero(16)
	}
	f.put([]uint16{0, 1, 3, 0, 3, 2, 4, 5, 7, 4, 7, 6, 0, 1, 5, 0, 5, 4, 2, 3, 7, 2, 7, 6, 0, 2, 6, 0, 6, 4, 1, 3, 7, 1, 7, 5})
	if spawns {
		f.WriteString("{\n\"classname\" \"mp_tdm_spawn\"\n\"origin\" \"200 200 0\"\n}\n{\nclassname \"mp_dm_spawn\"\norigin \"800 1800 0\"\n}\n{\n\"classname\" \"light\"\n\"origin\" \"90000 0 0\"\n}\n\x00")
	}
	// The world.
	const tiles = 200
	f.put(uint32(4 * tiles))
	f.zero(size - 4)
	f.next(size)
	f.zero(2 * size)
	f.next(size)
	f.zero(size)
	f.put(uint32(6 * tiles))
	f.zero(size - 4)
	f.next(size)
	for i := range tiles {
		for c := range 4 {
			f.put(float32((i%10+c&1)*100), float32((i/10+c>>1)*100), float32(0), float32(1))
			f.zero(worldVertex - 16)
		}
	}
	for range tiles {
		f.put([]uint16{0, 1, 3, 0, 3, 2})
	}
	crates := [][3]float32{{300, 300, 0}, {700, 1500, 0}}
	for _, at := range crates {
		f.put(at, [9]float32{1, 0, 0, 0, 1, 0, 0, 0, 1}, float32(1))
		if size == 8 {
			f.zero(4)
		}
		f.put(uint32(0x1234))
		f.zero(map[int]int{4: 20, 8: 28}[size])
	}
	for _, at := range crates {
		f.put([3]float32{at[0] + 25, at[1] + 25, 25}, [3]float32{25, 25, 25})
		f.zero(12)
	}
	for i := range tiles {
		f.put(uint32(0), uint32(4*i), uint16(4), uint16(2), uint32(6*i))
		f.next(size)
		f.zero(size)
	}
	return f.Bytes()
}

func pack(zone []byte, level int) []byte {
	var out bytes.Buffer
	w, _ := zlib.NewWriterLevel(&out, level)
	w.Write(zone)
	w.Close()
	return out.Bytes()
}

// signed is a file with a block of hashes before every 256 blocks of data.
func signed(zone []byte) []byte {
	b, packed := append([]byte("IWff0100"), make([]byte, 13+chunk)...), pack(zone, zlib.NoCompression)
	for at := 0; at < len(packed); at += 256 * chunk {
		b = append(append(b, make([]byte, chunk)...), packed[at:min(at+256*chunk, len(packed))]...)
	}
	return b
}

func check(t *testing.T, v Drawing) {
	t.Helper()
	if v.Models != 2 || v.Placed != 2 || v.Lines != 4+12 || v.Triangles != 400+12 || v.Drawn != 400+24 {
		t.Fatalf("%+v", Drawing{v.Points, v.Triangles, v.Lines, v.Models, v.Placed, v.Drawn, nil})
	}
	r, err := gzip.NewReader(bytes.NewReader(v.Data))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil || string(b[:8]) != Magic {
		t.Fatal(err)
	}
	var head struct {
		Limits [6]float32
		Counts [5]uint32
	}
	if err = binary.Read(bytes.NewReader(b[8:]), binary.LittleEndian, &head); err != nil {
		t.Fatal(err)
	}
	c := head.Counts
	if want := 52 + 32*c[0] + 48*c[1] + 6*c[2] + 2*(c[2]%2) + 4*c[3] + 4*c[4]; head.Limits != [6]float32{200, 200, 0, 800, 1800, 0} || c[0] != 2 || c[1] != 3 || uint32(len(b)) != want {
		t.Fatal(head, len(b), want)
	}
}

func TestDrawBothPointerSizes(t *testing.T) {
	for _, size := range []int{4, 8} {
		z, err := unpack(append(append([]byte("IWffu100"), make([]byte, 13)...), pack(made(size, true), zlib.BestSpeed)...))
		if err != nil {
			t.Fatal(size, err)
		}
		v, err := z.draw()
		if err != nil {
			t.Fatal(size, err)
		}
		check(t, v)
	}
}

func TestDrawRefusesOtherFiles(t *testing.T) {
	if _, err := zone(made(4, false)).draw(); err == nil || !strings.Contains(err.Error(), "no spawns") {
		t.Fatal(err)
	}
	for _, b := range [][]byte{nil, []byte("IWffu100"), bytes.Repeat([]byte("x"), 5000), append([]byte("IWff0100"), make([]byte, 100)...)} {
		if _, err := unpack(b); err == nil {
			t.Fatal("accepted", len(b))
		}
	}
	// Damaged files must end in an error or a drawing, never in a crash.
	random, whole := rand.New(rand.NewSource(1)), made(4, true)
	for range 40 {
		b := bytes.Clone(whole)
		for range 200 {
			b[random.Intn(len(b))] = byte(random.Intn(256))
		}
		_, _ = zone(b[:len(b)-random.Intn(len(b)/2)]).draw()
	}
}

func TestBuildSavesDrawings(t *testing.T) {
	game, data := t.TempDir(), t.TempDir()
	noise := make([]byte, 3<<20)
	rand.New(rand.NewSource(2)).Read(noise)
	content := signed(append(made(8, true), noise...))
	for _, path := range []string{"zone/english/mp_test.ff", "zone/english/mp_test_load.ff", "zone/english/common.ff", "usermaps/own/own.ff"} {
		path = filepath.Join(game, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var report bytes.Buffer
	if err := Build(context.Background(), game, data, &report); err != nil {
		t.Fatal(err, report.String())
	}
	files, _ := filepath.Glob(filepath.Join(data, Folder, "*"))
	if len(files) != 2 || filepath.Base(files[0]) != "mp_test.hivemap" || filepath.Base(files[1]) != "own.hivemap" || !strings.Contains(report.String(), "2 of 2 maps") {
		t.Fatal(files, report.String())
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	v, err := Draw(filepath.Join(game, "zone/english/mp_test.ff"))
	if err != nil || !bytes.Equal(v.Data, b) {
		t.Fatal(err)
	}
	check(t, v)
	if err := Build(context.Background(), t.TempDir(), data, io.Discard); err == nil {
		t.Fatal("an empty folder was accepted")
	}
}
