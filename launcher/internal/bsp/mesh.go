package bsp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type Face struct {
	Points []Vec
	N      Vec
	Outer  []bool // whether the edge from each point to the next is a real one, and not a seam in the same surface
	Smooth bool
}

func (f *Face) Surfable() bool { return f.N[2] > 0.05 && f.N[2] < 0.7 }

const notDrawn = 0x2 | 0x4 | 0x40 | 0x80 | 0x100 | 0x200 // sky, triggers, nodraw, hints

func ReadMesh(path string) (out []Face, err error) {
	b, err := readFile(path)
	if err != nil {
		return nil, err
	}
	m, err := Read(b)
	if err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, failure(r)
		}
	}()
	f := file{b, i32(b, 4), newBudget()}
	var l [7][]byte
	for i, x := range [7][2]int{{planes, 20}, {vertexes, 12}, {texinfo, 72}, {faces, 56}, {edges, 4}, {surfedges, 4}, {models, 48}} {
		if l[i], _, err = f.lump(x[0], x[1]); err != nil {
			return nil, err
		}
	}
	pl, ve, te, fa, ed, se, mo := l[0], l[1], l[2], l[3], l[4], l[5], l[6]
	owner := map[int]Entity{}
	for _, e := range m.Entities {
		if n, err := strconv.Atoi(strings.TrimPrefix(e.Keys["model"], "*")); err == nil && strings.HasPrefix(e.Keys["model"], "*") {
			owner[n] = e
		}
	}
	for n := range len(mo) / 48 {
		e, placed := owner[n]
		if n > 0 && (!placed || strings.HasPrefix(e.Class(), "trigger_")) {
			continue
		}
		for i := i32(mo, n*48+40); i < i32(mo, n*48+40)+i32(mo, n*48+44); i++ {
			f.left.step()
			d := fa[i*56:]
			if int16(u16(d, 12)) >= 0 {
				continue
			}
			if t := int(int16(u16(d, 10))); t >= 0 && i32(te, t*72+64)&notDrawn != 0 {
				continue
			}
			face := Face{N: vec(pl, u16(d, 0)*20)}
			count := u16(d, 8)
			if count < 3 || count > 4096 {
				return nil, errDamaged
			}
			f.left.use(96 + 24*count)
			for k := range count {
				s := i32(se, 4*(i32(d, 4)+k))
				v := u16(ed, max(s, -s)*4)
				if s < 0 {
					v = u16(ed, -s*4+2)
				}
				p := vec(ve, v*12)
				if n > 0 {
					p = Rotate(p, e.Angles).Add(e.Origin)
				}
				face.Points = append(face.Points, p)
			}
			if n > 0 {
				face.N = Rotate(face.N, e.Angles)
			}
			out = append(out, face)
		}
	}
	for _, t := range m.Terrain {
		n := t.B.Sub(t.A).Cross(t.C.Sub(t.A))
		if n.Len() < 1e-6 {
			continue
		}
		n = n.Scale(1 / n.Len())
		if n[2] < 0 { // it is seen from above, nearly always
			n = n.Scale(-1)
		}
		f.left.use(96 + 72)
		out = append(out, Face{Points: []Vec{t.A, t.B, t.C}, N: n, Smooth: true})
	}
	if len(out) == 0 {
		return nil, errors.New("nothing to see in this map")
	}
	for i := range out {
		for _, p := range out[i].Points {
			if math.IsNaN(p.Len()) || p.Len() > 1e5 {
				return nil, fmt.Errorf("a point of a surface: %w", errDamaged)
			}
		}
	}
	outline(out, f.left)
	return out, nil
}

// outline finds the real edges. The compiler cuts surfaces into pieces, so most edges have the same surface on both sides.
func outline(all []Face, left *budget) {
	type edge struct{ a, b [3]int }
	at := func(p Vec) (k [3]int) {
		for i := range k {
			k[i] = int(math.Round(p[i] * 4))
		}
		return k
	}
	key := func(a, b Vec) edge {
		p, q := at(a), at(b)
		for i := range p {
			if p[i] != q[i] {
				if p[i] > q[i] {
					p, q = q, p
				}
				break
			}
		}
		return edge{p, q}
	}
	first := map[edge][]int{}
	for i, f := range all {
		for k, p := range f.Points {
			left.use(64)
			e := key(p, f.Points[(k+1)%len(f.Points)])
			first[e] = append(first[e], i)
		}
	}
	for i := range all {
		f := &all[i]
		f.Outer = make([]bool, len(f.Points))
		flat := 0.999
		if f.Smooth {
			flat = 0.8
		}
		for k, p := range f.Points {
			f.Outer[k] = true
			for _, j := range first[key(p, f.Points[(k+1)%len(f.Points)])] {
				left.step()
				if j != i && all[j].N.Dot(f.N) > flat {
					f.Outer[k] = false
				}
			}
		}
	}
}

// Pack is what the page draws: two 32-bit counts, then that many corners of triangles, then that many ends of lines.
// Each takes 12 bytes: x, y, z and kind as 16-bit numbers (kind 1 is surfable), then the normal as three signed bytes, and one empty.
func Pack(faces []Face) []byte {
	var triangles, lines []byte
	add := func(to []byte, f *Face, p Vec) []byte {
		kind := 0
		if f.Surfable() {
			kind = 1
		}
		for _, v := range [4]float64{p[0], p[1], p[2], float64(kind)} {
			to = binary.LittleEndian.AppendUint16(to, uint16(int16(max(-32768, min(32767, math.Round(v))))))
		}
		return append(to, byte(int8(f.N[0]*127)), byte(int8(f.N[1]*127)), byte(int8(f.N[2]*127)), 0)
	}
	for i := range faces {
		f := &faces[i]
		for k := 2; k < len(f.Points); k++ {
			triangles = add(add(add(triangles, f, f.Points[0]), f, f.Points[k-1]), f, f.Points[k])
		}
		for k, p := range f.Points {
			if f.Outer[k] {
				lines = add(add(lines, f, p), f, f.Points[(k+1)%len(f.Points)])
			}
		}
	}
	out := binary.LittleEndian.AppendUint32(nil, uint32(len(triangles)/12))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(lines)/12))
	return append(append(out, triangles...), lines...)
}
