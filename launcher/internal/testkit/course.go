package testkit

import "math"

// A made-up course of two stages: run off a platform, land, run into a teleport, fall onto the second stage, run to the end.
const CourseName = "surf_course"

type xyz = [3]float64

func Course() (boxes map[string]*Box, points []map[string]string) {
	return map[string]*Box{
		"start":   {Min: xyz{-400, -200, -64}, Max: xyz{600, 200, 0}},
		"landing": {Min: xyz{500, -200, -364}, Max: xyz{2000, 200, -300}},
		"second":  {Min: xyz{4900, -200, -64}, Max: xyz{7000, 200, 0}},
		"far":     {Min: xyz{0, 3000, 0}, Max: xyz{100, 3100, 100}},
		"teleport": {Min: xyz{1500, -200, -300}, Max: xyz{1600, 200, -100},
			Keys: map[string]string{"classname": "trigger_teleport", "spawnflags": "1", "target": "to_2"}},
	}, []map[string]string{
		{"classname": "info_teleport_destination", "targetname": "to_2", "origin": "5000 0 60"},
		{"classname": "info_player_terrorist", "origin": "-100 0 10"},
	}
}

func CourseBSP(boxes map[string]*Box, points []map[string]string) []byte {
	return CourseBSPWithProps(boxes, points, nil)
}

func CourseBSPWithProps(boxes map[string]*Box, points []map[string]string, props []Prop) []byte {
	var list []Box
	for _, n := range []string{"start", "landing", "second", "far", "teleport", "extra"} {
		if b := boxes[n]; b != nil {
			list = append(list, *b)
		}
	}
	return BSPWithProps(list, points, props)
}

var CourseZones = [3][6]float64{{-400, -200, 0, 0, 200, 100}, {4900, -200, 0, 5100, 200, 100}, {6500, -200, 0, 6600, 200, 200}}

func CourseRun() Run {
	const dt, speed = 0.015, 250.0
	r := Run{Map: CourseName, Player: "Somebody"}
	pos, vz, ground := xyz{-100, 0, 0.03}, 0.0, true
	for i := 0; ; i++ {
		f := func(v float64) float32 { return float32(v) }
		t := Tick{Pos: [3]float32{f(pos[0]), f(pos[1]), f(pos[2])}, Vel: [3]float32{speed, 0, f(vz)}, Wish: [2]float32{260, 0}}
		if ground {
			t.Flags = 1
		}
		r.Ticks = append(r.Ticks, t)
		if r.Start == 0 && pos[0]-16 > 0 {
			r.Start = i
		}
		if pos[0]+16 >= 6500 {
			r.Finish = i
			r.Time = float64(r.Finish-r.Start) * dt
			return r
		}
		if pos[0] > 1400 && pos[0] < 4000 && pos[0]+16+speed*dt >= 1500 {
			pos, ground = xyz{5000, 0, 60}, false
			continue
		}
		floor := math.Inf(-1)
		switch x := pos[0] + speed*dt; {
		case x-16 < 600:
			floor = 0
		case x < 2000:
			floor = -300
		case x > 4900:
			floor = 0
		}
		pos[0] += speed * dt
		if ground && pos[2] > floor+1 {
			ground = false
		}
		if !ground {
			pos[2] += (vz - 6) * dt
			vz -= 12
			if pos[2] <= floor+0.03 {
				pos[2], vz, ground = floor+0.03, 0, true
			}
		}
	}
}
