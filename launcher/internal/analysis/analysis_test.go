package analysis

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"surflauncher/internal/replay"
	"surflauncher/internal/zones"
)

const rate = 100.0

type leg struct {
	x, y  float32
	speed float64
	jump  bool
	wait  float64
}

func runOf(when int64, stage int, legs ...leg) Run {
	r := &replay.Replay{Map: "surf_x", Stage: stage, Tickrate: rate, When: time.Unix(when, 0)}
	at := [3]float32{}
	if stage > 0 {
		at[0] = float32(stage-1)*1000 + 116
	}
	add := func() { r.Frames = append(r.Frames, replay.Frame{Pos: at}) }
	add()
	for _, l := range legs {
		for range int(l.wait * rate) {
			add()
		}
		to := [3]float32{l.x, l.y, 0}
		if l.jump {
			at = to
			add()
			continue
		}
		if l.speed == 0 {
			continue
		}
		from, n := at, int(math.Round(math.Sqrt(distance(at, to))/l.speed*rate))
		for i := 1; i <= n; i++ {
			for k := range at {
				at[k] = from[k] + (to[k]-from[k])*float32(i)/float32(n)
			}
			add()
		}
	}
	r.Seconds = float32(float64(len(r.Frames)-1) / rate)
	return RunOf(r)
}

func box(kind, n int, x float64) zones.Zone {
	return zones.Zone{Map: "surf_x", Type: kind, Data: n, Box: [9]float64{x, -500, -10, x + 100, 500, 200}}
}

var (
	staged = []zones.Zone{box(zones.Start, 0, -100), box(zones.Stage, 2, 1000), box(zones.Stage, 3, 2000), box(zones.End, 0, 3000)}
	linear = []zones.Zone{box(zones.Start, 0, -100), box(zones.Checkpoint, 1, 1000), box(zones.Checkpoint, 2, 2000), box(zones.End, 0, 3000)}
)

func near(t *testing.T, what string, got, want int) {
	t.Helper()
	if got < want-70 || got > want+70 {
		t.Errorf("%s: got %d ms, want about %d", what, got, want)
	}
}

func TestBestTriesOfAllRunsAreCombined(t *testing.T) {
	for _, c := range []struct {
		name   string
		zs     []zones.Zone
		second int
	}{{"stages", staged, 870}, {"checkpoints", linear, 990}} {
		t.Run(c.name, func(t *testing.T) {
			pb := runOf(100, 0, leg{x: 1000, speed: 1000}, leg{x: 2000, speed: 500}, leg{x: 3000, speed: 1000})    // 1 + 2 + 1
			other := runOf(200, 0, leg{x: 1000, speed: 250}, leg{x: 2000, speed: 1000}, leg{x: 3000, speed: 1000}) // 4 + 1 + 1
			a := Analyze([]Run{other, pb}, nil, c.zs)
			if a.PB != 4000 || !a.Compared || a.Stages != (c.name == "stages") || len(a.Sections) != 3 {
				t.Fatalf("%+v", a)
			}
			s := a.Sections
			if s[0].Number != 1 || s[1].Number != 2 || s[2].Number != 3 {
				t.Errorf("numbers: %+v", s)
			}
			if s[0].Gain != 0 || !s[0].Best.OfPB || s[2].Gain != 0 || !s[2].Best.OfPB {
				t.Errorf("the PB is the best there: %+v %+v", s[0], s[2])
			}
			near(t, "best", s[1].Best.Time, c.second)
			near(t, "gain", s[1].Gain, c.second)
			if s[1].Best.OfPB || s[1].Best.When != 200 || s[1].Gain != s[1].PB.Time-s[1].Best.Time || a.Gain != s[1].Gain {
				t.Errorf("%+v, %d in all", s[1], a.Gain)
			}
			if len(s[1].Spots) == 0 || s[1].Spots[0].Pos[0] < 1000 || s[1].Spots[0].Pos[0] > 2000 {
				t.Errorf("where: %+v", s[1].Spots)
			}
		})
	}
}

func TestOneRun(t *testing.T) {
	pb := runOf(100, 0, leg{x: 1000, speed: 1000}, leg{x: 2000, speed: 500}, leg{x: 3000, speed: 1000})
	second := runOf(100, 2, leg{x: 2000 - 16, speed: 500})
	a := Analyze([]Run{pb, second}, nil, staged)
	if a.Compared || a.Gain != 0 || a.Sections[1].Best == nil || !a.Sections[1].Best.OfPB {
		t.Errorf("%+v", a)
	}
	better := runOf(300, 2, leg{x: 2000 - 16, speed: 1000})
	a = Analyze([]Run{pb, second, better}, nil, staged)
	if b := a.Sections[1].Best; !a.Compared || b.OfPB || b.When != 300 || a.Gain < 800 {
		t.Errorf("%+v", a)
	}
	if a := Analyze([]Run{pb, better}, nil, linear); a.Gain != 0 {
		t.Errorf("%+v", a)
	}
}

func TestEarlierTriesInThePBCount(t *testing.T) {
	pb := runOf(100, 0, leg{x: 1050, speed: 1000}, leg{x: 1800, speed: 200}, leg{x: 1050, jump: true}, leg{x: 2000, speed: 1000}, leg{x: 3000, speed: 1000})
	a := Analyze([]Run{pb}, nil, staged)
	s := a.Sections[1]
	if !a.Compared || s.PB == nil || !s.PB.Retried || s.Best.Retried || !s.Best.OfPB || s.Gain < 3000 {
		t.Fatalf("%+v %+v", s.PB, s.Best)
	}
	near(t, "the last try", s.Best.Time, 870)
	if p := points(s.PB.Path); p[0][1] < 1000 {
		t.Errorf("only the last try is drawn: %v", p[0])
	}
}

func TestSomeoneWhoNeverFinished(t *testing.T) {
	a := Analyze([]Run{runOf(5, 2, leg{x: 1984, speed: 500})}, nil, staged)
	if a.PB != 0 || a.Gain != 0 || len(a.Sections) != 3 || a.Sections[0].Best != nil || a.Sections[1].Best == nil || a.Sections[1].PB != nil {
		t.Errorf("%+v", a)
	}
	if a := Analyze(nil, nil, staged); a.PB != 0 || len(a.Sections) != 3 {
		t.Errorf("%+v", a)
	}
	if a := Analyze([]Run{{}, {Stage: 2}, {Stage: 9}}, &Run{}, nil); len(a.Sections) != 1 {
		t.Errorf("empty files: %+v", a)
	}
}

func TestTheWRIsOnlyShown(t *testing.T) {
	pb := runOf(100, 0, leg{x: 1000, speed: 500}, leg{x: 2000, speed: 500}, leg{x: 3000, speed: 500})
	wr := runOf(9, 0, leg{x: 1000, speed: 2000}, leg{x: 2000, speed: 2000}, leg{x: 3000, speed: 2000})
	a := Analyze([]Run{pb}, &wr, staged)
	for _, s := range a.Sections {
		if s.WR == nil || s.WR.Time >= s.PB.Time || s.WR.When != 0 || s.Gain != 0 || len(s.Spots) != 0 {
			t.Errorf("%+v", s)
		}
	}
}

func TestACheckpointThatThePBWentAround(t *testing.T) {
	pb := runOf(1, 0, leg{x: 900, speed: 1000}, leg{x: 900, y: 900, speed: 1000}, leg{x: 1300, y: 900, speed: 1000}, leg{x: 1300, speed: 1000}, leg{x: 3000, speed: 1000})
	a := Analyze([]Run{pb}, nil, linear)
	if len(a.Sections) != 2 || a.Sections[1].Number != 2 || a.Sections[0].PB == nil || a.Sections[1].PB == nil {
		t.Errorf("%+v", a.Sections)
	}
}

func TestDrawnPaths(t *testing.T) {
	pb := runOf(1, 0, leg{x: 900, speed: 1000}, leg{x: 1050, y: 400, jump: true}, leg{x: 2000, speed: 1000}, leg{x: 3000, speed: 1000})
	a := Analyze([]Run{pb}, nil, staged)
	first, second := points(a.Sections[0].PB.Path), points(a.Sections[1].PB.Path)
	if end := first[len(first)-1]; end[1] != 900 || end[4] != 0 {
		t.Errorf("the first stage ends before the teleport: %v", end)
	}
	if second[0][0] != 0 || second[0][2] < 1 {
		t.Errorf("the second starts after it: %v", second[0])
	}
	if n := len(first); n < 25 || n > 50 {
		t.Errorf("%d points for 0.9 s", n)
	}
}

func points(b []byte) (out [][5]float32) {
	for ; len(b) >= 20; b = b[20:] {
		var p [5]float32
		for k := range p {
			p[k] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*k:]))
		}
		out = append(out, p)
	}
	return out
}

func TestWhatTheTimerLeftOutCounts(t *testing.T) {
	r := &replay.Replay{Tickrate: 100, Frames: make([]replay.Frame, 30), Skipped: []replay.Skip{{}, {Frames: 500}}, Pre: 10}
	for i := 20; i < 30; i++ {
		r.Frames[i].Stage = 2
	}
	p := PathOf(r)
	if len(p) != 20 || p[9].Time != 0.09 || p[10].Time != 5.1 {
		t.Errorf("%v %v", p[9], p[10])
	}
}
