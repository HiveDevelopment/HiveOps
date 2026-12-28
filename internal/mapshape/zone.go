// Package mapshape turns the map files of the owner's own game into small line
// drawings for the live match view. It only reads the game files, and HiveOps
// brings no drawings itself, because the maps are part of the game.
package mapshape

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
)

const (
	maxFile = 512 << 20
	maxZone = 1 << 30
	chunk   = 0x2000
	inline  = 0xffffffff // a pointer whose data follows in the file
)

var errFormat = errors.New("not a map file that HiveOps can read")

// openZone unpacks a fast file. Signed files carry a block of hashes before
// every 256 blocks of data; unsigned ones are one compressed stream.
func openZone(path string) (zone, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxFile {
		return nil, errFormat
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return unpack(b)
}

func unpack(b []byte) (zone, error) {
	const head = 21 // magic, version, a flag and the file time
	if len(b) < head+2 {
		return nil, errFormat
	}
	var packed io.Reader
	switch string(b[:8]) {
	case "IWffu100":
		packed = bytes.NewReader(b[head:])
	case "IWff0100":
		parts := []io.Reader{}
		for at := head + 2*chunk; at < len(b); at += 257 * chunk {
			parts = append(parts, bytes.NewReader(b[at:min(at+256*chunk, len(b))]))
		}
		packed = io.MultiReader(parts...)
	default:
		return nil, errFormat
	}
	r, err := zlib.NewReader(packed)
	if err != nil {
		return nil, errFormat
	}
	// The end is often padded, so what was unpacked until an error counts.
	var out bytes.Buffer
	out.Grow(min(3*len(b), maxZone))
	_, _ = io.Copy(&out, io.LimitReader(r, maxZone))
	if out.Len() < 1024 {
		return nil, errFormat
	}
	return out.Bytes(), nil
}

// zone is the unpacked file: structures in the order in which they refer to
// each other. Reads outside it give zero.
type zone []byte

func (z zone) has(at, size int) bool { return at >= 0 && size >= 0 && at <= len(z)-size }
func (z zone) u16(at int) int {
	if !z.has(at, 2) {
		return 0
	}
	return int(binary.LittleEndian.Uint16(z[at:]))
}
func (z zone) u32(at int) uint32 {
	if !z.has(at, 4) {
		return 0
	}
	return binary.LittleEndian.Uint32(z[at:])
}
func (z zone) float(at int) float64 { return float64(math.Float32frombits(z.u32(at))) }
func (z zone) vec(at int) vec       { return vec{z.float(at), z.float(at + 4), z.float(at + 8)} }

// follows reports a pointer whose data comes next, in a 32 or 64 bit file.
func (z zone) follows(at, size int) bool {
	return z.u32(at) == inline && (size == 4 || z.u32(at+4) == inline) && z.has(at, size)
}

type vec [3]float64

func (a vec) add(b vec) vec     { return vec{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a vec) sub(b vec) vec     { return vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a vec) mul(f float64) vec { return vec{a[0] * f, a[1] * f, a[2] * f} }
func (a vec) dot(b vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a vec) length() float64   { return math.Sqrt(a.dot(a)) }
func (a vec) cross(b vec) vec {
	return vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func (a vec) finite(limit float64) bool {
	return math.Abs(a[0]) <= limit && math.Abs(a[1]) <= limit && math.Abs(a[2]) <= limit // false for NaN
}

type box struct{ min, max vec }

func emptyBox() box {
	return box{vec{math.Inf(1), math.Inf(1), math.Inf(1)}, vec{math.Inf(-1), math.Inf(-1), math.Inf(-1)}}
}
func (b *box) take(p vec) {
	for i, v := range p {
		b.min[i], b.max[i] = min(b.min[i], v), max(b.max[i], v)
	}
}
func (b box) holds(p vec) bool {
	for i, v := range p {
		if v < b.min[i] || v > b.max[i] {
			return false
		}
	}
	return true
}
