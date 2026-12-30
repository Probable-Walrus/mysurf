package bsp

import (
	"archive/zip"
	"bytes"
	"io"
	"math"
	"strings"
)

// Props are models placed in a map: ramps, walls, rails. One that stops a player has its shape in a .phy file packed into
// the map, as convex pieces; each becomes a Brush. One whose shape isn't in the map counts in Map.Unseen.

const (
	gameLump, pakLump = 35, 40
	ownShape          = 6          // how a prop says that it stops things with the shape in its .phy file
	metre             = 1 / 0.0254 // shapes are stored in metres
	maxShapeFile      = 16 << 20
	maxPieces         = 1 << 16
)

type placement struct {
	model          string
	origin, angles Vec
}

type piece struct {
	points []Vec
	faces  [][3]int
}

// readProps never fails a map: one whose props can't be read is a map with props that nothing is known about.
func (m *Map) readProps(f file) {
	defer func() {
		if r := recover(); r != nil {
			if r == any(ErrTooBig) {
				panic(r)
			}
			m.Unseen++
		}
	}()
	placed := staticProps(f)
	for _, e := range m.Entities {
		if strings.HasPrefix(e.Class(), "prop_dynamic") && e.Keys["solid"] == "6" && e.Keys["model"] != "" && e.Keys["parentname"] == "" {
			placed = append(placed, placement{e.Keys["model"], e.Origin, e.Angles})
		}
	}
	if len(placed) == 0 {
		return
	}
	files := packed(f)
	shapes := map[string][]piece{}
	for _, p := range placed {
		f.left.step()
		name := strings.ToLower(strings.ReplaceAll(p.model, `\`, "/"))
		pieces, known := shapes[name]
		if !known {
			pieces = shapeOf(files[strings.TrimSuffix(name, ".mdl")+".phy"], f.left)
			shapes[name] = pieces
		}
		if len(pieces) == 0 {
			m.Unseen++
			continue
		}
		m.Props++
		for i := range pieces {
			if b, ok := pieces[i].brush(p, f.left); ok {
				m.Brushes = append(m.Brushes, b)
			}
		}
	}
}

func staticProps(f file) (out []placement) {
	g, _, err := f.lump(gameLump, 1)
	if err != nil || len(g) < 4 {
		return nil
	}
	for i := range min(i32(g, 0), 64) {
		at := 4 + 16*i
		if string(g[at:at+4]) != "prps" { // "sprp", stored as a number
			continue
		}
		from, length := i32(g, at+8), i32(g, at+12)
		if from < 0 || length < 0 || from+length > len(f.b) {
			return nil
		}
		d, err := f.unpacked(f.b[from : from+length])
		if err != nil {
			return nil
		}
		models := i32(d, 0)
		names := d[4:]
		leaves := i32(names, 128*models)
		rest := names[128*models+4+2*leaves:]
		count := i32(rest, 0)
		if rest = rest[4:]; count <= 0 || models <= 0 {
			return nil
		}
		size := len(rest) / count // it grew from version to version; what is read here never moved
		if size < 32 {
			return nil
		}
		for k := range count {
			f.left.use(64)
			p := rest[k*size:]
			if p[30] != ownShape {
				continue
			}
			name := names[128*u16(p, 24):][:128]
			if end := bytes.IndexByte(name, 0); end >= 0 {
				name = name[:end]
			}
			out = append(out, placement{string(name), vec(p, 0), vec(p, 12)})
		}
	}
	return out
}

func packed(f file) map[string]*zip.File {
	out := map[string]*zip.File{}
	b, _, err := f.lump(pakLump, 1)
	if err != nil || len(b) == 0 {
		return out
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return out
	}
	for _, file := range z.File {
		f.left.use(64)
		out[strings.ToLower(strings.ReplaceAll(file.Name, `\`, "/"))] = file
	}
	return out
}

func shapeOf(file *zip.File, left *budget) (out []piece) {
	if file == nil || file.UncompressedSize64 > maxShapeFile {
		return nil
	}
	r, err := file.Open()
	if err != nil {
		return nil
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, maxShapeFile+1))
	if err != nil || len(b) > maxShapeFile {
		return nil
	}
	left.use(len(b))
	return safeShape(b, left)
}

// safeShape is readShape for a file from outside: it points into itself by number, like a map, and may point anywhere.
func safeShape(b []byte, left *budget) (out []piece) {
	defer func() {
		if r := recover(); r != nil {
			if r == any(ErrTooBig) {
				panic(r)
			}
			out = nil
		}
	}()
	return readShape(b, left)
}

// readShape takes a .phy file apart: a short header, then one or more solids. A solid is a tree whose leaves are the convex
// pieces; each piece is a list of triangles over points that follow somewhere after it.
func readShape(b []byte, left *budget) (out []piece) {
	at, solids := i32(b, 0), i32(b, 8)
	if at < 16 || solids < 0 || solids > 1024 {
		return nil
	}
	for range solids {
		size := i32(b, at)
		if size < 48 || at+4+size > len(b) {
			return nil
		}
		s := b[at+4 : at+4+size]
		at += 4 + size
		surface := 0
		if string(s[:4]) == "VPHY" {
			if u16(s, 6) != 0 { // not made of convex pieces
				continue
			}
			surface = 28
		}
		todo := []int{surface + i32(s, surface+32)}
		for steps := 0; len(todo) > 0; steps++ {
			if steps > len(s)/28+1 || len(out) > maxPieces {
				return nil
			}
			left.step()
			node := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if node < 0 {
				return nil
			}
			if right := i32(s, node); right != 0 {
				todo = append(todo, node+28, node+right)
				continue
			}
			ledge := node + i32(s, node+4)
			if ledge < 0 {
				return nil
			}
			points, triangles := ledge+i32(s, ledge), u16(s, ledge+12)
			if points < 0 {
				return nil
			}
			var p piece
			index := map[int]int{}
			left.use(64 * triangles)
			for t := range triangles {
				var face [3]int
				for k := range face {
					n := u16(s, ledge+16+16*t+4+4*k)
					i, seen := index[n]
					if !seen {
						v := vec(s, points+16*n)
						i, index[n] = len(p.points), len(p.points)
						p.points = append(p.points, Vec{v[0], v[2], -v[1]}.Scale(metre))
					}
					face[k] = i
				}
				p.faces = append(p.faces, face)
			}
			if len(p.points) >= 4 {
				out = append(out, p)
			}
		}
	}
	return out
}

// brush puts a piece where its prop is, with the extra planes a compiled brush has: the box around it, and one along each
// edge for each direction a player's box has sides in.
func (p *piece) brush(at placement, left *budget) (Brush, bool) {
	inf := math.Inf(1)
	b := Brush{Min: Vec{inf, inf, inf}, Max: Vec{-inf, -inf, -inf}, Contents: 1}
	world := make([]Vec, len(p.points))
	var middle Vec
	for i, v := range p.points {
		if at.angles != (Vec{}) {
			v = Rotate(v, at.angles)
		}
		v = v.Add(at.origin)
		for k := range 3 {
			if math.IsNaN(v[k]) || math.Abs(v[k]) > 1<<17 {
				return b, false
			}
			b.Min[k], b.Max[k] = min(b.Min[k], v[k]), max(b.Max[k], v[k])
		}
		world[i], middle = v, middle.Add(v.Scale(1/float64(len(p.points))))
	}
	add := func(n Vec, d float64) {
		for _, q := range b.Planes {
			if math.Abs(q.D-d) < 0.01 && q.N.Sub(n).Len() < 1e-4 {
				return
			}
		}
		left.use(32)
		b.Planes = append(b.Planes, Plane{n, d})
	}
	for _, f := range p.faces {
		n := world[f[1]].Sub(world[f[0]]).Cross(world[f[2]].Sub(world[f[0]]))
		l := n.Len()
		if l < 1e-9 {
			continue
		}
		n = n.Scale(1 / l)
		if d := n.Dot(world[f[0]]); n.Dot(middle) > d {
			add(n.Scale(-1), -d)
		} else {
			add(n, d)
		}
	}
	if len(b.Planes) < 4 {
		return b, false
	}
	for k := range 3 {
		var n Vec
		n[k] = 1
		add(n, b.Max[k])
		add(n.Scale(-1), -b.Min[k])
	}
	done := map[[2]int]bool{}
	for _, f := range p.faces {
		for e := range 3 {
			i, j := f[e], f[(e+1)%3]
			if i > j {
				i, j = j, i
			}
			if done[[2]int{i, j}] {
				continue
			}
			done[[2]int{i, j}] = true
			for k := range 3 {
				var axis Vec
				axis[k] = 1
				n := world[j].Sub(world[i]).Cross(axis)
				l := n.Len()
				if l < 1e-6 {
					continue
				}
				n = n.Scale(1 / l)
				for _, sign := range []float64{1, -1} {
					n, d := n.Scale(sign), sign*n.Dot(world[i])
					outside := false
					for _, v := range world {
						left.step()
						if n.Dot(v) > d+0.01 {
							outside = true
							break
						}
					}
					if !outside {
						add(n, d)
						break
					}
				}
			}
		}
	}
	return b, true
}
