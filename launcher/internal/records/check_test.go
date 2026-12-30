package records

import (
	"math"
	"strings"
	"testing"

	"surflauncher/internal/bsp"
	"surflauncher/internal/momentum"
	"surflauncher/internal/testkit"
	"surflauncher/internal/zones"
)

func courseZones() (zs []zones.Zone) {
	for i, c := range testkit.CourseZones {
		z := zones.Zone{Map: testkit.CourseName, Type: []int{zones.Start, zones.Stage, zones.End}[i]}
		if copy(z.Box[:], c[:]); z.Type == zones.Stage {
			z.Data = 2
		}
		zs = append(zs, z)
	}
	return zs
}

type parts struct {
	boxes  map[string]*testkit.Box
	points []map[string]string
	run    testkit.Run
	zones  []zones.Zone
	props  []testkit.Prop
}

func (p *parts) judge(t *testing.T) (fits, error) {
	t.Helper()
	world, err := bsp.Read(testkit.CourseBSPWithProps(p.boxes, p.points, p.props))
	if err != nil {
		t.Fatal(err)
	}
	run, err := momentum.Read(p.run.MTV())
	if err != nil {
		t.Fatal(err)
	}
	return check(t.Context(), run, world, p.zones)
}

func course() *parts {
	p := &parts{run: testkit.CourseRun(), zones: courseZones()}
	p.boxes, p.points = testkit.Course()
	return p
}

func TestARunOnTheSameMapFits(t *testing.T) {
	p := course()
	f, err := p.judge(t)
	if err != nil {
		t.Fatal(err)
	}
	if f.start != p.run.Start || f.finish != p.run.Finish || len(f.stages) != 1 || f.stages[0].Number != 2 {
		t.Errorf("%+v, not %d to %d", f, p.run.Start, p.run.Finish)
	}
}

func TestARunThatStopsJustBeforeOurEndZoneIsTakenOn(t *testing.T) {
	p := course()
	p.zones[2].Box[0], p.zones[2].Box[3] = 6550, 6650 // 50 units further: 0.2 s at this speed
	f, err := p.judge(t)
	if err != nil {
		t.Fatal(err)
	}
	if more := f.finish - p.run.Finish; more < 10 || more > 16 {
		t.Errorf("finish at tick %d, the run's own at %d: want 0.2 s more", f.finish, p.run.Finish)
	}
}

// A jump off the ground, with the numbers of a real run: 5.85 units up in the first tick, at 284 units a second.
func TestAJumpIsAKnownMove(t *testing.T) {
	p := course()
	k := p.run.Finish - 60
	if p.run.Ticks[k].Flags&1 == 0 {
		t.Fatal("the test needs the player on the ground there")
	}
	z, vz := float64(p.run.Ticks[k].Pos[2])+5.85, 283.99338
	for i := k + 1; z > 0.03; i++ {
		tick := &p.run.Ticks[i]
		tick.Pos[2], tick.Vel[2], tick.Flags = float32(z), float32(vz), 0
		z += (vz - 6) * 0.015
		vz -= 12
		if i >= p.run.Finish-1 {
			t.Fatal("the jump doesn't end before the finish")
		}
	}
	if _, err := p.judge(t); err != nil {
		t.Error(err)
	}
	p.run.Ticks[k+1].Pos[2] += 6 // twice as high in one tick is no jump
	if _, err := p.judge(t); err == nil || !strings.Contains(err.Error(), "speed doesn't explain") {
		t.Errorf("a leap of 12 units in a tick: %v", err)
	}
}

func TestSteeringInTheAirIsKnownWithoutBeingTold(t *testing.T) {
	turn := func(by float32) *parts {
		p := course()
		k := 0
		for i := p.run.Start; i < p.run.Finish; i++ {
			if p.run.Ticks[i].Pos[0] > 4900 && p.run.Ticks[i].Flags&1 == 0 && p.run.Ticks[i-1].Flags&1 == 0 {
				k = i
				break
			}
		}
		if k == 0 {
			t.Fatal("the test needs a fall on the second stage")
		}
		for i := range p.run.Ticks {
			p.run.Ticks[i].Wish = [2]float32{}
			if i >= k && i < k+10 {
				p.run.Ticks[i].Vel[1] = by
				p.run.Ticks[i].Pos[1] = by * 0.015 * (float32(i-k) + 0.5)
			} else if i >= k+10 {
				p.run.Ticks[i].Pos[1] = by * 0.015 * 10
			}
		}
		return p
	}
	if _, err := turn(20).judge(t); err != nil {
		t.Error("a turn that steering gives:", err)
	}
	if _, err := turn(45).judge(t); err == nil || !strings.Contains(err.Error(), "doesn't have") {
		t.Errorf("a turn of 45 units a second in one tick is more than steering gives: %v", err)
	}
}

func TestWhatIsMadeOfModelsIsSeen(t *testing.T) {
	p := course()
	p.boxes["landing"] = nil
	floor := testkit.Prop{Model: "models/course/floor.mdl", Origin: [3]float64{1250, 0, -332}, Angles: [3]float64{0, 90, 0},
		Shape: []testkit.Box{{Min: [3]float64{-200, -750, -32}, Max: [3]float64{200, 750, 32}}, {Min: [3]float64{-10, -10, -900}, Max: [3]float64{10, 10, -800}}}}
	p.props = []testkit.Prop{floor}
	if _, err := p.judge(t); err != nil {
		t.Error("the floor is a model:", err)
	}

	floor.Origin[2] -= 4
	p.props = []testkit.Prop{floor}
	if _, err := p.judge(t); err == nil || !strings.Contains(err.Error(), "doesn't have") {
		t.Errorf("the model is 4 units lower: %v", err)
	}
	floor.Origin[2] += 6
	p.props = []testkit.Prop{floor}
	if _, err := p.judge(t); err == nil || !strings.Contains(err.Error(), "solid") {
		t.Errorf("the model is 2 units higher: %v", err)
	}
	floor.Shape = nil
	p.props = []testkit.Prop{floor}
	if _, err := p.judge(t); err == nil || !strings.Contains(err.Error(), "doesn't have") {
		t.Errorf("the map doesn't carry the model's shape: %v", err)
	}
}

func TestWhatATriggerDoesToGravityIsAlwaysReadTheSame(t *testing.T) {
	e := bsp.Entity{Keys: map[string]string{"classname": "trigger_multiple", "onstarttouch": "!activator,AddOutput,gravity 0.5,0,-1",
		"onendtouch": "!activator,AddOutput,gravity 1,0,-1", "wait": "1", "spawnflags": "1", "targetname": "low"}}
	for range 200 {
		tr, ok := triggerOf(&bsp.Brush{Entity: 3}, e)
		if !ok || tr.gravity != 0.5 || tr.after != 1 {
			t.Fatalf("inside %v, after %v, used %v", tr.gravity, tr.after, ok)
		}
	}
}

func TestWhatTheRunNeverMeetsDoesNotMatter(t *testing.T) {
	p := course()
	p.boxes["far"] = nil
	p.boxes["extra"] = &testkit.Box{Min: [3]float64{700, -200, 100}, Max: [3]float64{900, 200, 120}, Keys: map[string]string{"classname": "func_illusionary"}}
	p.boxes["landing"].Max[0] = 1700
	if _, err := p.judge(t); err != nil {
		t.Error(err)
	}
}

func TestRunsFromAnotherMapAreRefused(t *testing.T) {
	wall := func(x0, x1 float64) *testkit.Box {
		return &testkit.Box{Min: [3]float64{x0, -200, -300}, Max: [3]float64{x1, 200, 300}}
	}
	for name, c := range map[string]struct {
		change func(*parts)
		why    string
	}{
		"a wall in the way":           {func(p *parts) { p.boxes["extra"] = wall(800, 840) }, "solid"},
		"a thin wall":                 {func(p *parts) { p.boxes["extra"] = wall(800, 801) }, "solid"},
		"nothing to land on":          {func(p *parts) { p.boxes["landing"] = nil }, "doesn't have"},
		"the floor is 4 units lower":  {func(p *parts) { p.boxes["landing"].Max[2] -= 4 }, "doesn't have"},
		"the floor is 2 units higher": {func(p *parts) { p.boxes["landing"].Max[2] += 2 }, "solid"},
		"no teleport":                 {func(p *parts) { p.boxes["teleport"] = nil }, "no teleport"},
		"the teleport goes elsewhere": {func(p *parts) { p.points[0]["origin"] = "5000 0 80" }, "away from where"},
		"a teleport before the landing": {func(p *parts) {
			*p.boxes["teleport"] = testkit.Box{Min: [3]float64{650, -200, -300}, Max: [3]float64{1600, 200, 300}, Keys: p.boxes["teleport"].Keys}
		}, "flies through"},
		"it starts somewhere else": {func(p *parts) { p.zones[0].Box[1], p.zones[0].Box[4] = 900, 1000 }, "start zone"},
		"a stage is skipped":       {func(p *parts) { p.zones[1].Box[1], p.zones[1].Box[4] = 900, 1000 }, "stage"},
		"stages in another order": {func(p *parts) {
			z := p.zones[1]
			z.Data, z.Box = 3, [9]float64{700, -200, -300, 900, 200, 0}
			p.zones = append(p.zones, z)
		}, "stage"},
		"the end is further":       {func(p *parts) { p.zones[2].Box[0], p.zones[2].Box[3] = 6800, 6900 }, "end zone"},
		"the end is much earlier":  {func(p *parts) { p.zones[2].Box[0], p.zones[2].Box[3] = 5500, 5600 }, "between our zones"},
		"it jumps ahead":           {func(p *parts) { p.run.Ticks = append(p.run.Ticks[:200:200], p.run.Ticks[202:]...); p.run.Finish -= 2 }, "speed doesn't explain"},
		"it bounces in mid-air":    {func(p *parts) { p.run.Ticks[220].Vel[2] += 100 }, "doesn't have"},
		"it turns against nothing": {func(p *parts) { p.run.Ticks[220].Vel[1] += 60 }, "doesn't have"},
	} {
		t.Run(name, func(t *testing.T) {
			p := course()
			c.change(p)
			if _, err := p.judge(t); err == nil || !strings.Contains(err.Error(), c.why) {
				t.Errorf("want %q, got %v", c.why, err)
			}
		})
	}
}

func TestHullAgainstTerrain(t *testing.T) {
	ramp := bsp.Triangle{A: bsp.Vec{0, 0, 0}, B: bsp.Vec{100, 0, 0}, C: bsp.Vec{0, 100, 0}}
	for _, c := range []struct {
		at   bsp.Vec
		want float64
	}{{bsp.Vec{20, 20, 5}, 5}, {bsp.Vec{20, 20, 0}, 0}, {bsp.Vec{20, 20, -1}, -1}, {bsp.Vec{-30, 20, -10}, 14}, {bsp.Vec{20, 20, -70}, 8}} {
		if got := ramp.Gap(c.at, bsp.Standing); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%v: %v, want %v", c.at, got, c.want)
		}
	}
}
