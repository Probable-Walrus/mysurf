package bsp

import "math"

type Hull struct{ Wide, High float64 }

var (
	Standing = Hull{16, 62}
	Ducking  = Hull{16, 45}
)

func (h Hull) Reaches(p, lo, hi Vec, r float64) bool {
	return p[0]+h.Wide+r >= lo[0] && p[0]-h.Wide-r <= hi[0] && p[1]+h.Wide+r >= lo[1] && p[1]-h.Wide-r <= hi[1] &&
		p[2]+h.High+r >= lo[2] && p[2]-r <= hi[2]
}

// Gap is how far the hull at p is from the brush. Below zero it is inside, by that much. Near corners it can be a bit less than the
// real distance, as it is for the game.
func (b *Brush) Gap(p Vec, h Hull) float64 {
	gap := math.Inf(-1)
	for _, q := range b.Planes {
		reach := h.Wide * (math.Abs(q.N[0]) + math.Abs(q.N[1]))
		if q.N[2] < 0 {
			reach -= q.N[2] * h.High
		}
		gap = max(gap, q.N.Dot(p)-q.D-reach)
	}
	return gap
}

func (t *Triangle) Gap(p Vec, h Hull) float64 {
	middle := Vec{p[0], p[1], p[2] + h.High/2}
	a, b, c := t.A.Sub(middle), t.B.Sub(middle), t.C.Sub(middle)
	sides := [3]Vec{b.Sub(a), c.Sub(b), a.Sub(c)}
	gap := math.Inf(-1)
	try := func(n Vec) {
		l := n.Len()
		if l < 1e-6 {
			return
		}
		n = n.Scale(1 / l)
		x, y, z := n.Dot(a), n.Dot(b), n.Dot(c)
		reach := h.Wide*(math.Abs(n[0])+math.Abs(n[1])) + h.High/2*math.Abs(n[2])
		gap = max(gap, min(x, y, z)-reach, -max(x, y, z)-reach)
	}
	try(sides[0].Cross(sides[1]))
	for k := range 3 {
		var axis Vec
		axis[k] = 1
		try(axis)
		for _, s := range sides {
			try(s.Cross(axis))
		}
	}
	return gap
}

func (t *Triangle) Bounds() (lo, hi Vec) {
	for k := range 3 {
		lo[k], hi[k] = min(t.A[k], t.B[k], t.C[k]), max(t.A[k], t.B[k], t.C[k])
	}
	return lo, hi
}
