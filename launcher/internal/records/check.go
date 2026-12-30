package records

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"surflauncher/internal/bsp"
	"surflauncher/internal/momentum"
	"surflauncher/internal/zones"
)

// A Momentum run was made on Momentum's copy of the map, which is never our file and sometimes another version. So the
// run itself is the test: where the player touches something our map has it, where they fly ours is empty, and
// teleports, boosters and zones are where they were. In doubt the run is refused.
//
// Models count like brushes if the map carries their shapes. The game's own models aren't known here.

type Mismatch struct {
	Tick int
	Why  string
}

func (m *Mismatch) Error() string { return fmt.Sprintf("tick %d: %s", m.Tick, m.Why) }

const (
	inside       = 0.1  // how deep a hull may be in something, for rounding
	touching     = 1.0  // how far a surface may be from a hull that touches it
	stepDown     = 2.05 // the game has a player stand on ground this far below, and puts them down on it a tick later
	speedCap     = 3500 // along each axis; a speed of exactly this was cut off
	gravity      = 800  // sv_gravity
	turnLeeway   = 1.0  // units/s of sideways change that steering doesn't explain
	duckShift    = 8.5  // how far the feet move when ducking in the air
	timeLeeway   = 1.0  // seconds by which the zones may disagree: Momentum's are its own, and often start earlier or end later
	coastFor     = 0.5  // seconds a run that stops before our end zone is taken on
	sweep        = 16.0 // units between the places looked at along a tick
	fallLeeway   = 1.0
	airSpeed     = 30 // the game steers in the air up to this speed
	strafeLeeway = 0.5
	onGround     = 1
	ducking      = 2
	ticksAtATime = 16
)

type fits struct {
	start, finish int
	stages        []momentum.Stage
}

var airy = map[string]bool{
	"func_illusionary": true, "func_areaportal": true, "func_areaportalwindow": true, "func_dustmotes": true, "func_dustcloud": true,
	"func_precipitation": true, "func_respawnroom": true, "func_buyzone": true, "func_bomb_target": true, "func_occluder": true,
	"func_smokevolume": true, "func_ladder": true, "func_hostage_rescue": true, "func_viscluster": true,
}

func isSolid(b *bsp.Brush, e bsp.Entity) bool {
	class := e.Class()
	switch {
	case b.Contents&bsp.PlayerSolid == 0:
		return false
	case b.Entity == 0:
		return true
	case airy[class], strings.HasPrefix(class, "trigger_"):
		return false
	case class == "func_brush":
		return e.Keys["solidity"] == "2" || e.Keys["solidity"] != "1" && e.Keys["startdisabled"] != "1"
	}
	return true
}

type trigger struct {
	*bsp.Brush
	entity   bsp.Entity
	teleport bool
	push     bool
	boost    bool
	gravity  float64 // while in it; NaN if it leaves gravity alone
	after    float64 // once out of it again; NaN if nothing changes then
}

func triggerOf(b *bsp.Brush, e bsp.Entity) (t trigger, ok bool) {
	t = trigger{Brush: b, entity: e, gravity: math.NaN(), after: math.NaN()}
	class := e.Class()
	if b.Entity == 0 || !strings.HasPrefix(class, "trigger_") {
		return t, false
	}
	t.teleport = class == "trigger_teleport" || class == "trigger_teleport_relative"
	t.push = class == "trigger_push"
	if class == "trigger_gravity" {
		t.gravity, _ = strconv.ParseFloat(e.Keys["gravity"], 64)
	}
	for _, k := range slices.Sorted(maps.Keys(e.Keys)) { // always in the same order
		v := strings.ToLower(e.Keys[k])
		if !strings.HasPrefix(v, "!activator") {
			continue
		}
		if strings.Contains(v, "basevelocity") {
			t.boost = true
		}
		if _, rest, found := strings.Cut(v, "gravity "); found {
			n, _, _ := strings.Cut(rest, ",")
			if g, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err != nil {
				continue
			} else if strings.HasPrefix(k, "onendtouch") {
				t.after = g
			} else {
				t.gravity = g
			}
		}
	}
	return t, t.teleport || t.push || t.boost || !math.IsNaN(t.gravity) || !math.IsNaN(t.after)
}

type checker struct {
	ctx      context.Context
	run      *momentum.Run
	world    *bsp.Map
	named    map[string][]bsp.Entity
	solid    []*bsp.Brush
	triggers []trigger

	nearSolid    []*bsp.Brush
	nearTerrain  []*bsp.Triangle
	nearTriggers []trigger
}

func at(t momentum.Tick) bsp.Vec { return wide(t.Pos) }

func wide(v [3]float32) bsp.Vec { return bsp.Vec{float64(v[0]), float64(v[1]), float64(v[2])} }

func hull(t momentum.Tick) bsp.Hull {
	if t.Flags&ducking != 0 {
		return bsp.Ducking
	}
	return bsp.Standing
}

func check(ctx context.Context, run *momentum.Run, world *bsp.Map, zs []zones.Zone) (fits, error) {
	c := &checker{ctx: ctx, run: run, world: world, named: map[string][]bsp.Entity{}}
	for _, e := range world.Entities {
		if n := strings.ToLower(e.Keys["targetname"]); n != "" {
			c.named[n] = append(c.named[n], e)
		}
	}
	for i := range world.Brushes {
		b := &world.Brushes[i]
		e := world.Entities[b.Entity]
		if isSolid(b, e) {
			c.solid = append(c.solid, b)
		} else if t, ok := triggerOf(b, e); ok {
			c.triggers = append(c.triggers, t)
		}
	}
	f, err := c.course(zs)
	if err != nil {
		return f, err
	}
	return f, c.path(f)
}

func (c *checker) along(i int) []bsp.Vec {
	b := at(c.run.Ticks[i])
	if i == 0 {
		return []bsp.Vec{b}
	}
	a := at(c.run.Ticks[i-1])
	end := b
	if c.teleported(i) {
		end = a.Add(wide(c.run.Ticks[i-1].Vel).Scale(c.run.Interval))
	}
	n := max(1, int(math.Ceil(end.Sub(a).Len()/sweep)))
	out := make([]bsp.Vec, 0, n+1)
	for k := 1; k <= n; k++ {
		out = append(out, a.Add(end.Sub(a).Scale(float64(k)/float64(n))))
	}
	if end != b {
		out = append(out, b)
	}
	return out
}

func (c *checker) stray(i int) bsp.Vec {
	a, b := c.run.Ticks[i-1], c.run.Ticks[i]
	return at(b).Sub(at(a)).Sub(wide(a.Vel).Add(wide(b.Vel)).Scale(c.run.Interval / 2))
}

func (c *checker) bend(i int) float64 {
	return wide(c.run.Ticks[i].Vel).Sub(wide(c.run.Ticks[i-1].Vel)).Len() * c.run.Interval / 2
}

func (c *checker) teleported(i int) bool {
	return c.stray(i).Len() > 64+c.bend(i)
}

func (c *checker) touches(z zones.Zone, i int) bool {
	lo, hi := corners(z)
	for _, p := range c.along(i) {
		if hull(c.run.Ticks[i]).Reaches(p, lo, hi, 0) {
			return true
		}
	}
	return false
}

func corners(z zones.Zone) (lo, hi bsp.Vec) {
	for k := range 3 {
		lo[k], hi[k] = min(z.Box[k], z.Box[k+3]), max(z.Box[k], z.Box[k+3])
	}
	return lo, hi
}

func (c *checker) reached(zs []zones.Zone, from int) int {
	for i := from; i < len(c.run.Ticks); i++ {
		if i&255 == 0 && c.ctx.Err() != nil {
			return -1
		}
		for _, z := range zs {
			if c.touches(z, i) {
				return i
			}
		}
	}
	return -1
}

func (c *checker) course(zs []zones.Zone) (f fits, err error) {
	by := map[[2]int][]zones.Zone{}
	last := map[int]int{}
	for _, z := range zs {
		if z.Track != 0 {
			continue
		}
		n := 0
		if z.Type == zones.Stage || z.Type == zones.Checkpoint {
			n = z.Data
			last[z.Type] = max(last[z.Type], n)
		}
		by[[2]int{z.Type, n}] = append(by[[2]int{z.Type, n}], z)
	}
	for i, t := range c.run.Ticks {
		for _, z := range by[[2]int{zones.Start, 0}] {
			if lo, hi := corners(z); hull(t).Reaches(at(t), lo, hi, 0) {
				f.start = i + 1 // the timer runs from the first tick outside
			}
		}
	}
	if f.start == 0 || f.start >= len(c.run.Ticks) {
		return f, &Mismatch{c.run.Start, "doesn't start in our start zone"}
	}
	after := f.start
	for _, kind := range []int{zones.Stage, zones.Checkpoint} {
		from := f.start
		for n := 1; n <= last[kind]; n++ {
			here := by[[2]int{kind, n}]
			if len(here) == 0 {
				continue
			}
			i := c.reached(here, from)
			if i < 0 {
				return f, &Mismatch{from, fmt.Sprintf("doesn't reach our stage or checkpoint %d after the one before", n)}
			}
			if kind == zones.Stage {
				f.stages = append(f.stages, momentum.Stage{Tick: i, Number: n})
			}
			from = i
		}
		after = max(after, from)
	}
	if f.finish = c.reached(by[[2]int{zones.End, 0}], after); f.finish < 0 {
		if f.finish = c.coast(by[[2]int{zones.End, 0}]); f.finish < 0 {
			return f, &Mismatch{len(c.run.Ticks) - 1, "doesn't reach our end zone"}
		}
	}
	if ours := float64(f.finish-f.start) * c.run.Interval; math.Abs(ours-c.run.Time) > timeLeeway {
		return f, &Mismatch{f.finish, fmt.Sprintf("takes %.2f s between our zones, not %.2f", ours, c.run.Time)}
	}
	return f, nil
}

// coast is for a run that stops before our end zone, because Momentum's can begin earlier. The player is taken on the way
// they were going for at most coastFor seconds, falling and then along the floor. It returns the first tick in our end
// zone, or -1.
func (c *checker) coast(end []zones.Zone) int {
	n := len(c.run.Ticks)
	if n == 0 {
		return -1
	}
	t, dt := c.run.Ticks[n-1], c.run.Interval
	free := func(p bsp.Vec) bool { return c.anywhere(p, hull(t)) >= 0 }
	for range int(coastFor / dt) {
		if t.Flags&onGround == 0 {
			t.Vel[2] -= float32(gravity * dt)
		}
		from := at(t)
		to := from.Add(wide(t.Vel).Scale(dt))
		if !free(to) {
			level := bsp.Vec{to[0], to[1], from[2]}
			if !free(level) {
				break
			}
			lo, hi := to[2], from[2]
			for range 12 {
				if mid := (lo + hi) / 2; free(bsp.Vec{to[0], to[1], mid}) {
					hi = mid
				} else {
					lo = mid
				}
			}
			to[2], t.Vel[2], t.Flags = hi, 0, t.Flags|onGround
		}
		t.Pos, t.Moved = [3]float32{float32(to[0]), float32(to[1]), float32(to[2])}, true
		c.run.Ticks = append(c.run.Ticks, t)
		for _, z := range end {
			if c.touches(z, len(c.run.Ticks)-1) {
				return len(c.run.Ticks) - 1
			}
		}
	}
	c.run.Ticks = c.run.Ticks[:n]
	return -1
}

func (c *checker) anywhere(p bsp.Vec, h bsp.Hull) float64 {
	gap := 64.0
	for _, b := range c.solid {
		if h.Reaches(p, b.Min, b.Max, gap) {
			gap = min(gap, b.Gap(p, h))
		}
	}
	for k := range c.world.Terrain {
		if lo, hi := c.world.Terrain[k].Bounds(); h.Reaches(p, lo, hi, gap) {
			gap = min(gap, c.world.Terrain[k].Gap(p, h))
		}
	}
	return gap
}

func (c *checker) gather(i, n int) {
	inf := math.Inf(1)
	lo, hi := bsp.Vec{inf, inf, inf}, bsp.Vec{-inf, -inf, -inf}
	for k := max(i-1, 0); k < min(i+n, len(c.run.Ticks)); k++ {
		for _, p := range append(c.along(k), at(c.run.Ticks[k])) {
			for a := range 3 {
				lo[a], hi[a] = min(lo[a], p[a]-16), max(hi[a], p[a]+16)
			}
		}
	}
	hi[2] += bsp.Standing.High
	const margin = 72
	meets := func(a, b bsp.Vec) bool {
		for k := range 3 {
			if a[k]-margin > hi[k] || b[k]+margin < lo[k] {
				return false
			}
		}
		return true
	}
	c.nearSolid, c.nearTerrain, c.nearTriggers = c.nearSolid[:0], c.nearTerrain[:0], c.nearTriggers[:0]
	for _, b := range c.solid {
		if meets(b.Min, b.Max) {
			c.nearSolid = append(c.nearSolid, b)
		}
	}
	for k := range c.world.Terrain {
		if t := &c.world.Terrain[k]; meets(t.Bounds()) {
			c.nearTerrain = append(c.nearTerrain, t)
		}
	}
	for _, t := range c.triggers {
		if meets(t.Min, t.Max) {
			c.nearTriggers = append(c.nearTriggers, t)
		}
	}
}

func (c *checker) gap(p bsp.Vec, h bsp.Hull) float64 {
	gap := 64.0
	for _, b := range c.nearSolid {
		if h.Reaches(p, b.Min, b.Max, gap) {
			gap = min(gap, b.Gap(p, h))
		}
	}
	for _, t := range c.nearTerrain {
		if lo, hi := t.Bounds(); h.Reaches(p, lo, hi, gap) {
			gap = min(gap, t.Gap(p, h))
		}
	}
	return gap
}

func (c *checker) inTrigger(i int, leeway float64, want func(trigger) bool) *trigger {
	h := hull(c.run.Ticks[i])
	for k := range c.nearTriggers {
		t := &c.nearTriggers[k]
		if !want(*t) {
			continue
		}
		for _, p := range append(c.along(i), at(c.run.Ticks[max(i-1, 0)])) {
			if h.Reaches(p, t.Min, t.Max, leeway) && t.Gap(p, h) <= leeway {
				return t
			}
		}
	}
	return nil
}

func (c *checker) path(f fits) error {
	pull := 1.0
	var within *trigger
	for i := f.start; i <= f.finish; i++ {
		if (i-f.start)%ticksAtATime == 0 {
			if err := c.ctx.Err(); err != nil {
				return err
			}
			c.gather(i, ticksAtATime)
		}
		now := c.run.Ticks[i]
		h := hull(now)
		if g := c.gap(at(now), h); g < -inside {
			return &Mismatch{i, fmt.Sprintf("%.2f units inside something solid", -g)}
		}
		if i == f.start {
			continue
		}
		before := c.run.Ticks[i-1]
		if c.teleported(i) {
			if i < f.finish {
				if err := c.landing(i); err != nil {
					return err
				}
			}
			continue
		}
		if i < f.finish && !c.teleported(i+1) {
			if t := c.blocking(i); t != nil {
				return &Mismatch{i, "flies through a teleport of our map"}
			}
		}
		bend := c.bend(i)
		places := c.along(i)
		nearest := 64.0
		for _, p := range places {
			g := c.gap(p, h)
			if g < -inside-bend {
				return &Mismatch{i, fmt.Sprintf("goes %.2f units into something solid on the way", -g)}
			}
			nearest = min(nearest, g)
		}

		stray := c.stray(i)
		if before.Flags&ducking != now.Flags&ducking || before.Flags&4 != now.Flags&4 {
			stray[2] -= math.Copysign(min(math.Abs(stray[2]), duckShift+0.5), stray[2])
		}
		stood := (before.Flags|now.Flags)&onGround != 0
		if stood && stray[2] < 0 {
			stray[2] = min(0, stray[2]+stepDown)
		}
		// A jump: the game gives the speed first and then moves with all of it, so the first tick rises more than the middle
		// between no speed and that speed.
		if before.Flags&onGround != 0 && now.Flags&onGround == 0 && now.Vel[2] > before.Vel[2] && stray[2] > 0 {
			stray[2] = max(0, stray[2]-float64(now.Vel[2])*c.run.Interval)
		}
		pushes := func(t trigger) bool { return t.push || t.boost }
		pushed := c.inTrigger(i, 2, pushes) != nil || c.inTrigger(i-1, 2, pushes) != nil ||
			c.onConveyor(before) || c.onConveyor(now) || c.onConveyor(c.run.Ticks[max(i-2, 0)])
		fall := float64(now.Vel[2]-before.Vel[2]) + gravity*pull*c.run.Interval
		fell := math.Abs(fall) <= fallLeeway || capped(now.Vel[2])
		steered := unsteered(before, now) <= turnLeeway || capped(now.Vel[0]) || capped(now.Vel[1]) || strafed(before, now)
		if !(fell && steered) {
			bend = max(bend, c.detour(before, now))
		}
		if stray.Len() > 1+bend && !pushed {
			return &Mismatch{i, fmt.Sprintf("moves %.1f units that its speed doesn't explain", stray.Len())}
		}

		if t := c.inTrigger(i, 2, func(t trigger) bool { return !math.IsNaN(t.gravity) || !math.IsNaN(t.after) }); t != nil {
			if within = t; !math.IsNaN(t.gravity) {
				pull = t.gravity
				continue
			}
		} else if within != nil {
			if !math.IsNaN(within.after) {
				pull = within.after
				within = nil
				continue
			}
			within = nil
		}
		if !(fell && steered) && !pushed {
			for _, v := range []bsp.Vec{wide(before.Vel), wide(now.Vel)} {
				for _, s := range []float64{0.25, 0.5, 0.75, 1} {
					nearest = min(nearest, c.gap(at(before).Add(v.Scale(c.run.Interval*s)), h), c.gap(at(now).Sub(v.Scale(c.run.Interval*s)), h))
				}
			}
			limit := touching
			if stood {
				limit = stepDown
			}
			if nearest > limit {
				return &Mismatch{i, fmt.Sprintf("touches something that our map doesn't have (nearest %.1f units away)", nearest)}
			}
		}
	}
	return nil
}

// detour is how far a player who touches something can be from the middle between the speeds before and after: the game first
// steers, then moves with that speed, and only then slides along what is in the way.
func (c *checker) detour(before, now momentum.Tick) float64 {
	a, b := wide(before.Vel), wide(now.Vel)
	wish := bsp.Vec{float64(before.Wish[0]), float64(before.Wish[1])}
	if now.Wish != ([2]float32{}) {
		wish = bsp.Vec{float64(now.Wish[0]), float64(now.Wish[1])}
	}
	if wish.Len() < 1 {
		return 0
	}
	wish = wish.Scale(1 / wish.Len())
	steered := a.Add(wish.Scale(max(0, airSpeed-a.Dot(wish))))
	return steered.Sub(a.Add(b).Scale(0.5)).Len() * c.run.Interval
}

func capped(v float32) bool { return v == speedCap || v == -speedCap }

// strafed says whether a sideways change of speed in the air is one that steering gives. The game adds speed along the
// way steered while the speed in that direction is under airSpeed. Many replays don't say which way that was.
func strafed(before, now momentum.Tick) bool {
	if (before.Flags|now.Flags)&onGround != 0 {
		return false
	}
	x, y := float64(now.Vel[0]-before.Vel[0]), float64(now.Vel[1]-before.Vel[1])
	change := math.Hypot(x, y)
	if change < 1e-6 {
		return true
	}
	already := (float64(before.Vel[0])*x + float64(before.Vel[1])*y) / change
	return change <= airSpeed-already+strafeLeeway
}

func (c *checker) onConveyor(t momentum.Tick) bool {
	for _, b := range c.nearSolid {
		if b.Entity > 0 && c.world.Entities[b.Entity].Class() == "func_conveyor" && b.Gap(at(t), hull(t)) <= stepDown {
			return true
		}
	}
	return false
}

// unsteered is the sideways change of speed that doesn't go where the player steers. In the air there is none: whatever else
// turns or slows a player down is something they touch.
func unsteered(before, now momentum.Tick) float64 {
	x, y := float64(now.Vel[0]-before.Vel[0]), float64(now.Vel[1]-before.Vel[1])
	l := math.Hypot(float64(now.Wish[0]), float64(now.Wish[1]))
	if l < 1 {
		return math.Hypot(x, y)
	}
	return math.Abs(x*float64(now.Wish[1])-y*float64(now.Wish[0])) / l
}

func (c *checker) blocking(i int) *trigger {
	h, p := hull(c.run.Ticks[i]), at(c.run.Ticks[i])
	for k := range c.nearTriggers {
		t := &c.nearTriggers[k]
		flags, _ := strconv.Atoi(t.entity.Keys["spawnflags"])
		always := t.teleport && flags&1 != 0 && t.entity.Keys["filtername"] == "" && t.entity.Keys["startdisabled"] != "1"
		if always && (t.entity.Class() != "trigger_teleport" || len(c.named[strings.ToLower(t.entity.Keys["target"])]) > 0) && t.Gap(p, h) < -1 {
			return t
		}
	}
	return nil
}

func (c *checker) landing(i int) error {
	before, end := c.run.Ticks[i-1], at(c.run.Ticks[i])
	h, from := hull(before), at(before)
	step := wide(before.Vel).Scale(c.run.Interval)
	off := math.Inf(1)
	for _, t := range c.nearTriggers {
		if !t.teleport || t.Gap(from, h) > 1 && t.Gap(from.Add(step), h) > 1 {
			continue
		}
		if t.entity.Class() == "trigger_teleport_relative" {
			lo, hi := c.size(t.Entity)
			off = min(off, end.Sub(lo.Add(hi).Scale(0.5)).Sub(bsp.ParseVec(t.entity.Keys["teleportoffset"])).Len())
			continue
		}
		marks := c.named[strings.ToLower(t.entity.Keys["landmark"])]
		for _, d := range c.named[strings.ToLower(t.entity.Keys["target"])] {
			if len(marks) > 0 { // keeps the place relative to the landmark, at some moment within the tick
				off = min(off, end.Sub(d.Origin).Sub(from.Sub(marks[0].Origin)).Len()-step.Len())
			} else {
				off = min(off, end.Sub(d.Origin).Len())
			}
		}
	}
	if math.IsInf(off, 1) {
		return &Mismatch{i, "is teleported where our map has no teleport"}
	}
	if off > 1 {
		return &Mismatch{i, fmt.Sprintf("is teleported %.0f units away from where our map would", off)}
	}
	return nil
}

func (c *checker) size(entity int) (lo, hi bsp.Vec) {
	inf := math.Inf(1)
	lo, hi = bsp.Vec{inf, inf, inf}, bsp.Vec{-inf, -inf, -inf}
	for _, b := range c.world.Brushes {
		if b.Entity == entity {
			for k := range 3 {
				lo[k], hi[k] = min(lo[k], b.Min[k]), max(hi[k], b.Max[k])
			}
		}
	}
	return lo, hi
}
