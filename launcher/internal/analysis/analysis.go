// Package analysis compares a player's own runs part by part (a stage, or what lies between two checkpoints) and finds
// where the PB was slower. Runs are compared by where they are, not by when.
package analysis

import (
	"cmp"
	"encoding/binary"
	"math"
	"slices"
	"time"

	"surflauncher/contract"
	"surflauncher/internal/replay"
	"surflauncher/internal/zones"
)

type Sample struct {
	Time float64
	Pos  [3]float32
	Cut  bool
}

type Path []Sample

func PathOf(r *replay.Replay) Path {
	f := r.Frames[r.Pre : len(r.Frames)-r.Post]
	if len(f) < 2 || r.Tickrate < 1 {
		return nil
	}
	rate := float64(r.Tickrate)
	p := make(Path, len(f))
	for i, at := range f {
		p[i] = Sample{Time: float64(i) / rate, Pos: at.Pos}
		if n := int(at.Stage) - 1; n >= 0 && n < len(r.Skipped) {
			p[i].Time += float64(r.Skipped[n].Frames) / rate
		}
		p[i].Cut = i > 0 && math.Sqrt(distance(p[i-1].Pos, at.Pos)) > 10000/rate
	}
	return p
}

type Run struct {
	When    time.Time
	Stage   int
	Seconds float64
	Path    Path
}

func RunOf(r *replay.Replay) Run {
	return Run{When: r.When, Stage: r.Stage, Seconds: float64(r.Seconds), Path: PathOf(r)}
}

const (
	same    = 0.05 // seconds; a try that isn't better by more is no better, because a path can be a tick off at each end
	retried = 3.0  // longer than this between reaching a stage and leaving its start zone: there were earlier tries
	worth   = 0.1  // a smaller loss isn't told
	settled = 0.06 // this much the other way ends one
	narrow  = 3.0  // a longer one is cut down to where most of it happens
	most    = 0.65
	spots   = 2
	cells   = 4 << 20 // of the matching table
	smooth  = 0.25    // seconds to each side
)

type try struct {
	run     *Run
	path    Path
	seconds float64
	before  float64
}

type course struct {
	stages bool
	marks  [][]zones.Zone
	number []int
}

func courseOf(zs []zones.Zone) (c course) {
	kind := zones.Checkpoint
	if slices.ContainsFunc(zs, func(z zones.Zone) bool { return z.Type == zones.Stage }) {
		kind, c.stages = zones.Stage, true
	}
	by := map[int][]zones.Zone{}
	for _, z := range zs {
		if z.Type == kind && !(c.stages && z.Data < 2) {
			by[z.Data] = append(by[z.Data], z)
		}
	}
	c.number = []int{1}
	var numbers []int
	for n := range by {
		numbers = append(numbers, n)
	}
	slices.Sort(numbers)
	for _, n := range numbers {
		c.add(by[n], n)
	}
	return c
}

func (c *course) add(zs []zones.Zone, n int) {
	if !c.stages {
		n = len(c.number) + 1
	}
	c.marks, c.number = append(c.marks, zs), append(c.number, n)
}

// only leaves out parts that this run didn't come through in order. Players find ways around a checkpoint.
func (c course) only(p Path) course {
	out := course{stages: c.stages, number: []int{1}}
	at := 0
	for i, m := range c.marks {
		if n := p.reach(m, at); n > at {
			at = n
			out.add(m, c.number[i+1])
		}
	}
	return out
}

func (c course) split(r *Run) []*try {
	out := make([]*try, len(c.number))
	if len(r.Path) < 2 {
		return out
	}
	if r.Stage > 0 {
		if i := slices.Index(c.number, r.Stage); i >= 0 && c.stages {
			out[i] = newTry(r, 0, 0, len(r.Path)-1)
			out[i].seconds = r.Seconds
		}
		return out
	}
	ends := []int{0}
	last := 0
	for _, m := range c.marks {
		n := r.Path.reach(m, last)
		if n > last {
			last = n
		} else {
			n = -1
		}
		ends = append(ends, n)
	}
	ends = append(ends, len(r.Path)-1)
	for i := range out {
		from, to := ends[i], ends[i+1]
		if from < 0 || to <= from {
			continue
		}
		left := from
		if c.stages && i > 0 {
			left = r.Path.leave(c.marks[i-1], from, to)
		}
		if left < to {
			out[i] = newTry(r, from, left, to)
		}
	}
	return out
}

func newTry(r *Run, reached, left, to int) *try {
	p := slices.Clone(r.Path[left : to+1])
	t := &try{run: r, seconds: p[len(p)-1].Time - p[0].Time, before: p[0].Time - r.Path[reached].Time}
	if len(p) > 2 && p[len(p)-1].Cut {
		p = p[:len(p)-1]
	}
	start := p[0].Time
	for i := range p {
		p[i].Time -= start
	}
	p[0].Cut = false
	t.path = p
	return t
}

func touches(z zones.Zone, a, b [3]float32) bool {
	for k, size := range [3][2]float64{{-16, 16}, {-16, 16}, {0, 72}} {
		lo, hi := min(z.Box[k], z.Box[k+3]), max(z.Box[k], z.Box[k+3])
		x, y := float64(a[k]), float64(b[k])
		if max(x, y)+size[1] < lo || min(x, y)+size[0] > hi {
			return false
		}
	}
	return true
}

func (p Path) reach(zs []zones.Zone, from int) int {
	for i := from; i < len(p); i++ {
		before := p[i].Pos
		if i > 0 && !p[i].Cut { // thin zones lie between two samples
			before = p[i-1].Pos
		}
		for _, z := range zs {
			if touches(z, before, p[i].Pos) {
				return i
			}
		}
	}
	return -1
}

func (p Path) leave(zs []zones.Zone, from, to int) int {
	for i := to - 1; i > from; i-- {
		for _, z := range zs {
			if touches(z, p[i].Pos, p[i].Pos) {
				return i
			}
		}
	}
	return from
}

// ms is what the page shows: hundredths, cut off like the timer does. Differences are taken between those, so that they add up.
func ms(seconds float64) int { return int(seconds*100+0.001) * 10 }

func Analyze(mine []Run, wr *Run, zs []zones.Zone) contract.Analysis {
	c := courseOf(zs)
	var pb *Run
	whole := 0
	for i := range mine {
		if r := &mine[i]; r.Stage == 0 && len(r.Path) > 1 {
			if whole++; pb == nil || r.Seconds < pb.Seconds {
				pb = r
			}
		}
	}
	out := contract.Analysis{Sections: []contract.Section{}}
	if pb != nil {
		c = c.only(pb.Path)
		out.PB = ms(pb.Seconds)
	} else if wr != nil {
		c = c.only(wr.Path)
	}
	out.Stages = c.stages

	tries := make([][]*try, len(c.number))
	var ofPB, ofWR []*try
	for i := range mine {
		t := c.split(&mine[i])
		if &mine[i] == pb {
			ofPB = t
		}
		for k := range t {
			if t[k] != nil {
				tries[k] = append(tries[k], t[k])
			}
		}
	}
	if wr != nil {
		ofWR = c.split(wr)
	}
	for k, n := range c.number {
		s := contract.Section{Number: n, Spots: []contract.Spot{}}
		var first *try
		if ofPB != nil {
			first = ofPB[k]
		}
		var best *try
		if len(tries[k]) > 0 {
			best = slices.MinFunc(tries[k], func(a, b *try) int { return cmp.Compare(a.seconds, b.seconds) })
		}
		if first != nil {
			for _, t := range tries[k] {
				out.Compared = out.Compared || math.Abs(t.seconds-first.seconds) > same // every stage of a run is also saved by itself
			}
			if first.seconds-best.seconds <= same {
				best = first
			}
			lost := 0.0
			if first.before > retried {
				lost = first.before
				out.Compared = true
			}
			s.PB = seen(first, pb)
			s.PB.Time, s.PB.Retried = ms(first.seconds+lost), lost > 0
			if best != first {
				s.Spots = losses(first.path, best.path)
			}
		}
		if best != nil {
			s.Best = seen(best, pb)
			if s.PB != nil {
				s.Gain = s.PB.Time - s.Best.Time
				out.Gain += s.Gain
			}
		}
		if ofWR != nil && ofWR[k] != nil {
			s.WR = seen(ofWR[k], pb)
			s.WR.When = 0
		}
		out.Sections = append(out.Sections, s)
	}
	out.Compared = out.Compared || whole > 1
	return out
}

func seen(t *try, pb *Run) *contract.Try {
	out := &contract.Try{Time: ms(t.seconds), When: t.run.When.Unix(), OfPB: t.run == pb}
	drawn := 0.0
	for i, s := range t.path {
		if i > 0 && i < len(t.path)-1 && !s.Cut && !t.path[i+1].Cut && s.Time-drawn < 0.028 {
			continue
		}
		drawn = s.Time
		cut := float32(0)
		if s.Cut {
			cut = 1
		}
		for _, v := range [5]float32{float32(s.Time), s.Pos[0], s.Pos[1], s.Pos[2], cut} {
			out.Path = binary.LittleEndian.AppendUint32(out.Path, math.Float32bits(v))
		}
	}
	return out
}

func losses(a, b Path) []contract.Spot {
	out := []contract.Spot{}
	if len(a) < 2 || len(b) < 2 {
		return out
	}
	gap := make([]float32, len(a))
	match(a, b, gap)
	add := func(i, j int) {
		i, j = heart(a, gap, i, j)
		if g := float64(gap[j] - gap[i]); g >= worth {
			mid := a[i]
			for k := i; k <= j && a[k].Time <= (a[i].Time+a[j].Time)/2; k++ {
				mid = a[k]
			}
			out = append(out, contract.Spot{Pos: mid.Pos, From: int(a[i].Time * 1000), Lost: ms(g)})
		}
	}
	low, high := 0, 0
	in := false
	for i := range a {
		switch {
		case !in && gap[i] < gap[low]:
			low = i
		case !in && gap[i]-gap[low] > settled:
			in, high = true, i
		case in && gap[i] > gap[high]:
			high = i
		case in && gap[high]-gap[i] > settled:
			add(low, high)
			in, low = false, i
		}
	}
	if in {
		add(low, high)
	}
	slices.SortStableFunc(out, func(x, y contract.Spot) int { return cmp.Compare(y.Lost, x.Lost) })
	return out[:min(len(out), spots)]
}

func heart(a Path, gap []float32, i, j int) (int, int) {
	if a[j].Time-a[i].Time <= narrow {
		return i, j
	}
	want := float32(most) * (gap[j] - gap[i])
	from, to, k := i, j, i
	for e := i; e <= j; e++ {
		for k < e && gap[e]-gap[k+1] >= want {
			k++
		}
		if gap[e]-gap[k] >= want && a[e].Time-a[k].Time < a[to].Time-a[from].Time {
			from, to = k, e
		}
	}
	return from, to
}

func distance(a, b [3]float32) float64 {
	x, y, z := float64(a[0]-b[0]), float64(a[1]-b[1]), float64(a[2]-b[2])
	return x*x + y*y + z*z
}

// match fills in the gap: how many seconds a is behind b at each of its samples. The two ends belong together. Between them, it finds the pairs of places with the smallest
// distance in all, never going back on either path.
func match(a, b Path, gap []float32) {
	step := 1
	for (len(a)/step+2)*(len(b)/step+2) > cells {
		step++
	}
	thin := func(p Path) (at []int) {
		for i := 0; i < len(p)-1; i += step {
			at = append(at, i)
		}
		return append(at, len(p)-1)
	}
	ia, ib := thin(a), thin(b)
	n, m := len(ia), len(ib)
	const both, onlyA, onlyB = 0, 1, 2
	way := make([]byte, n*m)
	above, row := make([]float64, m), make([]float64, m)
	for i := range n {
		for j := range m {
			d := math.Sqrt(distance(a[ia[i]].Pos, b[ib[j]].Pos))
			best, w := math.Inf(1), byte(both)
			if i == 0 && j == 0 {
				best = 0
			}
			if i > 0 && j > 0 {
				best = above[j-1]
			}
			if i > 0 && above[j] < best {
				best, w = above[j], onlyA
			}
			if j > 0 && row[j-1] < best {
				best, w = row[j-1], onlyB
			}
			row[j], way[i*m+j] = best+d, w
		}
		above, row = row, above
	}
	lo, hi := make([]int, n), make([]int, n)
	for i := range lo {
		lo[i] = m
	}
	for i, j := n-1, m-1; ; {
		lo[i], hi[i] = min(lo[i], j), max(hi[i], j)
		if i == 0 && j == 0 {
			break
		}
		switch way[i*m+j] {
		case both:
			i, j = i-1, j-1
		case onlyA:
			i--
		default:
			j--
		}
	}

	raw := make([]float64, len(a))
	t := b[0].Time
	for i := range a {
		k := i / step
		next := min(k+1, n-1)
		t = max(t, nearest(a[i].Pos, b, max(0, ib[lo[k]]-step), min(len(b)-1, ib[hi[next]]+step)))
		raw[i] = a[i].Time - t
	}
	raw[0], raw[len(raw)-1] = a[0].Time-b[0].Time, a[len(a)-1].Time-b[len(b)-1].Time
	for i := range a {
		r := min(smooth, a[i].Time-a[0].Time, a[len(a)-1].Time-a[i].Time)
		sum, count := 0.0, 0.0
		for k := i; k >= 0 && a[i].Time-a[k].Time <= r; k-- {
			sum, count = sum+raw[k], count+1
		}
		for k := i + 1; k < len(a) && a[k].Time-a[i].Time <= r; k++ {
			sum, count = sum+raw[k], count+1
		}
		gap[i] = float32(sum / count)
	}
}

func nearest(p [3]float32, b Path, from, to int) float64 {
	best, t := math.Inf(1), b[from].Time
	for i := from; i <= to; i++ {
		if d := distance(p, b[i].Pos); d < best {
			best, t = d, b[i].Time
		}
		if i == to || b[i+1].Cut {
			continue
		}
		var along, length float64
		for k := range p {
			s := float64(b[i+1].Pos[k] - b[i].Pos[k])
			along, length = along+float64(p[k]-b[i].Pos[k])*s, length+s*s
		}
		if length == 0 {
			continue
		}
		share := min(1, max(0, along/length))
		var q [3]float32
		for k := range q {
			q[k] = b[i].Pos[k] + float32(share)*(b[i+1].Pos[k]-b[i].Pos[k])
		}
		if d := distance(p, q); d < best {
			best, t = d, b[i].Time+share*(b[i+1].Time-b[i].Time)
		}
	}
	return t
}
