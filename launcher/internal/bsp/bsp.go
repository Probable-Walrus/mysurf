package bsp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"surflauncher/internal/lzma"
)

var errDamaged = errors.New("damaged map file")

// ErrTooBig is for a map that asks for more memory or time than a real map needs. A map from outside can claim any size or
// count, and running out of memory can't be caught: it would end the whole app. So reading stops early instead.
var ErrTooBig = errors.New("the map is larger or more intricate than a real map")

var (
	maxFile   = int64(768 << 20) // the largest map in the list has 352 MB
	maxLump   = 128 << 20        // one compressed part, unpacked
	maxLumps  = 256 << 20        // all compressed parts together
	maxParsed = 512 << 20        // bytes for what is read out of it; a map at the game's own limits needs about 380 MB to draw
	maxTime   = 30 * time.Second
)

type budget struct {
	lumps, parsed int
	until         time.Time
	steps         uint
}

func newBudget() *budget {
	return &budget{lumps: maxLumps, parsed: maxParsed, until: time.Now().Add(maxTime)}
}

func (g *budget) use(bytes int) {
	if g.parsed -= bytes; g.parsed < 0 || bytes < 0 {
		panic(ErrTooBig)
	}
	g.step()
}

func (g *budget) step() {
	if g.steps++; g.steps&0x3fff == 1 && time.Now().After(g.until) {
		panic(ErrTooBig)
	}
}

func failure(r any) error {
	if r == any(ErrTooBig) {
		return ErrTooBig
	}
	return errDamaged
}

type Vec [3]float64

func (a Vec) Add(b Vec) Vec       { return Vec{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a Vec) Sub(b Vec) Vec       { return Vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a Vec) Scale(f float64) Vec { return Vec{a[0] * f, a[1] * f, a[2] * f} }
func (a Vec) Dot(b Vec) float64   { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a Vec) Len() float64        { return math.Sqrt(a.Dot(a)) }
func (a Vec) Cross(b Vec) Vec {
	return Vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// A Plane's normal points away from what it bounds.
type Plane struct {
	N Vec
	D float64
}

// A Brush is a convex solid. Maps are compiled with extra planes on it, so that moving every plane outwards gives exactly where
// the middle of a box can't be.
type Brush struct {
	Min, Max Vec
	Planes   []Plane
	Contents uint32
	Entity   int
}

// What stops a player: solid, window, grate, moveable, player clip, monster.
const PlayerSolid = 0x1 | 0x2 | 0x8 | 0x4000 | 0x10000 | 0x2000000

type Entity struct {
	Keys   map[string]string // lower case; of keys that occur more than once, the first
	Origin Vec
	Angles Vec
}

func (e Entity) Class() string { return e.Keys["classname"] }

type Triangle struct{ A, B, C Vec }

type Map struct {
	Entities []Entity
	Brushes  []Brush
	Terrain  []Triangle
	Props    int
	Unseen   int
}

func Open(path string) (*Map, error) {
	b, err := readFile(path)
	if err != nil {
		return nil, err
	}
	return Read(b)
}

func readFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > maxFile {
		return nil, ErrTooBig
	}
	return os.ReadFile(path)
}

const (
	entities, planes, vertexes, nodes, texinfo, faces, leafs = 0, 1, 3, 5, 6, 7, 10
	edges, surfedges, models, leafbrushes                    = 12, 13, 14, 17
	brushes, brushsides, dispinfo, dispverts                 = 18, 19, 26, 33
)

type file struct {
	b       []byte
	version int
	left    *budget
}

func (f file) lump(n, size int) ([]byte, int, error) {
	h := f.b[8+16*n:]
	at, length, version := binary.LittleEndian.Uint32(h), binary.LittleEndian.Uint32(h[4:]), binary.LittleEndian.Uint32(h[8:])
	if uint64(at)+uint64(length) > uint64(len(f.b)) {
		return nil, 0, errDamaged
	}
	b, err := f.unpacked(f.b[at : at+length])
	if err != nil || len(b)%size != 0 {
		return nil, 0, fmt.Errorf("part %d: %w", n, errDamaged)
	}
	return b, int(version), nil
}

func (f file) unpacked(b []byte) ([]byte, error) {
	if !lzma.Is(b) {
		return b, nil
	}
	out, err := lzma.Unpack(b, min(maxLump, f.left.lumps))
	f.left.lumps -= len(out)
	return out, err
}

func u16(b []byte, at int) int    { return int(binary.LittleEndian.Uint16(b[at:])) }
func u32(b []byte, at int) uint32 { return binary.LittleEndian.Uint32(b[at:]) }
func i32(b []byte, at int) int    { return int(int32(binary.LittleEndian.Uint32(b[at:]))) }
func f32(b []byte, at int) float64 {
	return float64(math.Float32frombits(binary.LittleEndian.Uint32(b[at:])))
}
func vec(b []byte, at int) Vec { return Vec{f32(b, at), f32(b, at+4), f32(b, at+8)} }

const HeaderSize = 1036

var (
	ErrNotMap  = errors.New("not a Source map")
	ErrVersion = errors.New("not a map version of CS:S")
)

func CheckHeader(b []byte) (size int64, err error) {
	if len(b) < HeaderSize || string(b[:4]) != "VBSP" {
		return 0, ErrNotMap
	}
	if v := i32(b, 4); v != 19 && v != 20 {
		return 0, fmt.Errorf("%w: %d", ErrVersion, v)
	}
	for n := range 64 {
		if length := int64(u32(b, 12+16*n)); length > 0 {
			size = max(size, int64(u32(b, 8+16*n))+length)
		}
	}
	return max(size, HeaderSize), nil
}

func Read(b []byte) (m *Map, err error) {
	if _, err := CheckHeader(b); err != nil {
		return nil, err
	}
	f := file{b, i32(b, 4), newBudget()}
	defer func() { // everything in a map points to something else in it by number
		if r := recover(); r != nil {
			m, err = nil, failure(r)
		}
	}()
	m = &Map{}
	e, _, err := f.lump(entities, 1)
	if err != nil {
		return nil, err
	}
	m.Entities = parseEntities(string(e), f.left)
	if len(m.Entities) == 0 {
		return nil, errDamaged
	}
	if err := m.readBrushes(f); err != nil {
		return nil, err
	}
	if err := m.readTerrain(f); err != nil {
		return nil, err
	}
	m.readProps(f)
	return m, nil
}

func parseEntities(s string, left *budget) (all []Entity) {
	for {
		_, rest, ok := strings.Cut(s, "{")
		if !ok {
			return all
		}
		left.use(256)
		e := Entity{Keys: map[string]string{}}
		var body [2]string
		for s = rest; ; {
			s = strings.TrimLeft(s, " \t\r\n")
			if s == "" || s[0] == '}' || s[0] != '"' {
				break
			}
			for i := range body {
				_, s, _ = strings.Cut(s, `"`)
				body[i], s, _ = strings.Cut(s, `"`)
			}
			left.use(64)
			if k := strings.ToLower(body[0]); e.Keys[k] == "" {
				e.Keys[k] = body[1]
			}
		}
		e.Origin, e.Angles = ParseVec(e.Keys["origin"]), ParseVec(e.Keys["angles"])
		all = append(all, e)
	}
}

func ParseVec(s string) (v Vec) {
	for i, n := range strings.Fields(s) {
		if i < 3 {
			v[i], _ = strconv.ParseFloat(n, 64)
		}
	}
	return v
}

func (m *Map) readBrushes(f file) error {
	var l [6][]byte
	for i, x := range [6][2]int{{planes, 20}, {nodes, 32}, {models, 48}, {leafbrushes, 2}, {brushes, 12}, {brushsides, 8}} {
		var err error
		if l[i], _, err = f.lump(x[0], x[1]); err != nil {
			return err
		}
	}
	pl, no, mo, lb, br, bs := l[0], l[1], l[2], l[3], l[4], l[5]
	le, version, err := f.lump(leafs, 1)
	if err != nil {
		return err
	}
	leafSize := 32
	if version == 0 {
		leafSize = 56
	}

	owner := map[int]int{}
	for i, e := range m.Entities {
		if n, err := strconv.Atoi(strings.TrimPrefix(e.Keys["model"], "*")); err == nil && strings.HasPrefix(e.Keys["model"], "*") {
			owner[n] = i
		}
	}
	for n := range len(mo) / 48 {
		entity := 0
		if n > 0 {
			var ok bool
			if entity, ok = owner[n]; !ok {
				continue
			}
		}
		seen := map[int]bool{}
		todo := []int{i32(mo, n*48+36)}
		for steps := 0; len(todo) > 0; steps++ {
			if steps > len(no)/16+len(le)/leafSize {
				return errDamaged
			}
			f.left.step()
			at := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if at >= 0 {
				todo = append(todo, i32(no, at*32+4), i32(no, at*32+8))
				continue
			}
			leaf := (-1 - at) * leafSize
			for k := range u16(le, leaf+26) {
				f.left.step()
				id := u16(lb, 2*(u16(le, leaf+24)+k))
				if seen[id] {
					continue
				}
				seen[id] = true
				f.left.use(128)
				b := Brush{Contents: uint32(i32(br, id*12+8)), Entity: entity}
				for s := range i32(br, id*12+4) {
					f.left.use(32)
					p := u16(bs, 8*(i32(br, id*12)+s)) * 20
					b.Planes = append(b.Planes, Plane{vec(pl, p), f32(pl, p+12)})
				}
				if entity > 0 {
					b.place(m.Entities[entity])
				}
				b.bounds(f.left)
				m.Brushes = append(m.Brushes, b)
			}
		}
	}
	return nil
}

// place puts a brush of an entity where the entity is. Maps store it around the entity's own middle.
func (b *Brush) place(e Entity) {
	for i, p := range b.Planes {
		if e.Angles != (Vec{}) {
			p.N = Rotate(p.N, e.Angles)
		}
		p.D += p.N.Dot(e.Origin)
		b.Planes[i] = p
	}
}

func Rotate(v, angles Vec) Vec {
	sp, cp := math.Sincos(angles[0] * math.Pi / 180)
	sy, cy := math.Sincos(angles[1] * math.Pi / 180)
	sr, cr := math.Sincos(angles[2] * math.Pi / 180)
	return Vec{
		v[0]*cp*cy + v[1]*(sr*sp*cy-cr*sy) + v[2]*(cr*sp*cy+sr*sy),
		v[0]*cp*sy + v[1]*(sr*sp*sy+cr*cy) + v[2]*(cr*sp*sy-sr*cy),
		-v[0]*sp + v[1]*sr*cp + v[2]*cr*cp,
	}
}

// bounds works out the box around a brush from where its planes meet. For a brush with many slanted planes that is a lot of
// work, so it counts.
func (b *Brush) bounds(left *budget) {
	inf := math.Inf(1)
	b.Min, b.Max = Vec{inf, inf, inf}, Vec{-inf, -inf, -inf}
	axial := 0
	for _, p := range b.Planes {
		for k := range 3 {
			switch {
			case p.N[k] > 0.99999:
				b.Max[k] = p.D
				axial |= 1 << k
			case p.N[k] < -0.99999:
				b.Min[k] = -p.D
				axial |= 8 << k
			}
		}
	}
	if axial == 63 {
		return
	}
	b.Min, b.Max = Vec{inf, inf, inf}, Vec{-inf, -inf, -inf}
	for i, p := range b.Planes {
		for j, q := range b.Planes[:i] {
			for _, r := range b.Planes[:j] {
				left.step()
				d := p.N.Dot(q.N.Cross(r.N))
				if math.Abs(d) < 1e-6 {
					continue
				}
				x := q.N.Cross(r.N).Scale(p.D).Add(r.N.Cross(p.N).Scale(q.D)).Add(p.N.Cross(q.N).Scale(r.D)).Scale(1 / d)
				inside := true
				for _, o := range b.Planes {
					inside = inside && o.N.Dot(x) <= o.D+0.1
				}
				if inside {
					for k := range 3 {
						b.Min[k], b.Max[k] = min(b.Min[k], x[k]), max(b.Max[k], x[k])
					}
				}
			}
		}
	}
}

func (m *Map) readTerrain(f file) error {
	di, _, err := f.lump(dispinfo, 176)
	if err != nil || len(di) == 0 {
		return err
	}
	var l [5][]byte
	for i, x := range [5][2]int{{dispverts, 20}, {faces, 56}, {surfedges, 4}, {edges, 4}, {vertexes, 12}} {
		if l[i], _, err = f.lump(x[0], x[1]); err != nil {
			return err
		}
	}
	dv, fa, se, ed, ve := l[0], l[1], l[2], l[3], l[4]
	for i := range len(di) / 176 {
		d := di[i*176:]
		face := u16(d, 36) * 56
		if u16(fa, face+8) != 4 {
			return errDamaged
		}
		var corner [4]Vec
		first := 0
		for k := range corner {
			e := i32(se, 4*(i32(fa, face+4)+k))
			v := u16(ed, max(e, -e)*4)
			if e < 0 {
				v = u16(ed, -e*4+2)
			}
			corner[k] = vec(ve, v*12)
			if corner[k].Sub(vec(d, 0)).Len() < corner[first].Sub(vec(d, 0)).Len() {
				first = k
			}
		}
		at := func(k int) Vec { return corner[(first+k)%4] }
		power := i32(d, 20)
		if power < 1 || power > 4 {
			return errDamaged
		}
		n := 1 << power
		f.left.use(2 * n * n * 72)
		grid := make([]Vec, 0, (n+1)*(n+1))
		for r := range n + 1 {
			a := at(0).Add(at(1).Sub(at(0)).Scale(float64(r) / float64(n)))
			b := at(3).Add(at(2).Sub(at(3)).Scale(float64(r) / float64(n)))
			for c := range n + 1 {
				v := 20 * (i32(d, 12) + len(grid))
				grid = append(grid, a.Add(b.Sub(a).Scale(float64(c)/float64(n))).Add(vec(dv, v).Scale(f32(dv, v+12))))
			}
		}
		for r := range n {
			for c := range n {
				p, q := r*(n+1)+c, (r+1)*(n+1)+c
				if (r+c)%2 == 0 { // the diagonals alternate
					m.Terrain = append(m.Terrain, Triangle{grid[p], grid[q], grid[q+1]}, Triangle{grid[p], grid[q+1], grid[p+1]})
				} else {
					m.Terrain = append(m.Terrain, Triangle{grid[p], grid[q], grid[p+1]}, Triangle{grid[p+1], grid[q], grid[q+1]})
				}
			}
		}
	}
	return nil
}
