package fake

import (
	"math"
	"time"

	"surflauncher/contract"
	"surflauncher/internal/analysis"
	"surflauncher/internal/bsp"
	"surflauncher/internal/catalog"
	"surflauncher/internal/zones"
)

const long, deep = 4600.0, 900.0

func sections(m catalog.Map) int {
	if m.Kind == "staged" {
		return max(1, m.Parts)
	}
	return m.Parts + 1
}

func place(section int, share, wide float64) [3]float32 {
	x := share * long
	side := 170 * math.Sin(min(1, max(0, (share-0.1)/0.8))*2*math.Pi) * wide
	z := -deep * math.Pow(share, 1.5)
	if share > 0.12 && share < 0.9 {
		z += 45 * math.Sin((share-0.12)/0.78*4*math.Pi) * wide
	}
	return [3]float32{float32(float64(section)*long + x), float32(side), float32(-float64(section)*deep + z)}
}

func pretend(seconds float64, when time.Time, wide float64, slower ...float64) analysis.Run {
	total := 0.0
	for _, s := range slower {
		total += 1 + s
	}
	r := analysis.Run{When: when, Seconds: seconds}
	const tick = 0.015
	at := 0.0
	for k, s := range slower {
		usual := seconds / total
		for t := 0.0; t < usual*(1+s); t += tick {
			share := t / usual
			switch lost := s + 0.2; {
			case share > 0.4 && share < 0.4+lost:
				share = 0.4 + (share-0.4)*0.2/lost
			case share >= 0.4+lost:
				share -= s
			}
			r.Path = append(r.Path, analysis.Sample{Time: at + t, Pos: place(k, share, wide)})
		}
		at += usual * (1 + s)
	}
	end := place(len(slower)-1, 1, wide)
	r.Path = append(r.Path, analysis.Sample{Time: seconds, Pos: end})
	return r
}

func analyze(m catalog.Map, best, record int) contract.Analysis {
	if !m.Zones {
		return contract.Analysis{Sections: []contract.Section{}}
	}
	n := sections(m)
	kind, first := zones.Checkpoint, 1
	if m.Kind == "staged" {
		kind, first = zones.Stage, 2
	}
	box := func(section, kind, data int) zones.Zone {
		p := place(section, 0, 0)
		x, z := float64(p[0]), float64(p[2])
		return zones.Zone{Type: kind, Data: data, Box: [9]float64{x - 100, -400, z - 300, x + 60, 400, z + 500}}
	}
	course := []zones.Zone{box(0, zones.Start, 0), box(n, zones.End, 0)}
	for i := 1; i < n; i++ {
		course = append(course, box(i, kind, first+i-1))
	}
	var mine []analysis.Run
	if best > 0 {
		now := time.Now()
		slower := func(every, from int, by float64) []float64 {
			s := make([]float64, n)
			for i := range s {
				if i%every == from {
					s[i] = by * (1 + float64(i)/float64(n))
				}
			}
			return s
		}
		pb := float64(best) / 1000
		mine = append(mine, pretend(pb, now.Add(-26*time.Hour), 1, slower(2, 1, 0.3)...))
		if m.Name != "surf_1998" {
			mine = append(mine, pretend(pb*1.04, now.Add(-2*time.Hour), 0.85, slower(3, 0, 0.6)...), pretend(pb*1.2, now.Add(-200*time.Hour), 1.1, slower(1, 0, 0.5)...))
		}
	}
	var wr *analysis.Run
	if record > 0 {
		r := pretend(float64(record)/1000, time.Unix(0, 0), 0.6, make([]float64, n)...)
		wr = &r
	}
	return analysis.Analyze(mine, wr, course)
}

func drawing(m catalog.Map) []byte {
	var all []bsp.Face
	face := func(p ...bsp.Vec) {
		n := p[2].Sub(p[0]).Cross(p[1].Sub(p[0])) // clockwise, seen from outside
		f := bsp.Face{Points: p, N: n.Scale(1 / n.Len()), Outer: make([]bool, len(p))}
		for i := range f.Outer {
			f.Outer[i] = true
		}
		all = append(all, f)
	}
	platform := func(section int) {
		p := place(section, 0, 0)
		x, z := float64(p[0]), float64(p[2])
		face(bsp.Vec{x - 250, -250, z}, bsp.Vec{x - 250, 250, z}, bsp.Vec{x + 250, 250, z}, bsp.Vec{x + 250, -250, z})
	}
	ramp := func(section int, from, to float64) {
		a, b := place(section, from, 0), place(section, to, 0)
		x0, z0, x1, z1 := float64(a[0]), float64(a[2]), float64(b[0]), float64(b[2])
		const high, low, wide = 190.0, -330.0, 330.0
		top0, top1 := bsp.Vec{x0, 0, z0 + high}, bsp.Vec{x1, 0, z1 + high}
		l0, l1, r0, r1 := bsp.Vec{x0, wide, z0 + low}, bsp.Vec{x1, wide, z1 + low}, bsp.Vec{x0, -wide, z0 + low}, bsp.Vec{x1, -wide, z1 + low}
		face(top0, l0, l1, top1)
		face(top0, top1, r1, r0)
		face(top0, r0, l0)
		face(top1, l1, r1)
	}
	for i := range sections(m) {
		platform(i)
		ramp(i, 0.14, 0.48)
		ramp(i, 0.53, 0.86)
	}
	platform(sections(m))
	return bsp.Pack(all)
}
