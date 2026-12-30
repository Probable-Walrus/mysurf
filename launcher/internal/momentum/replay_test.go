package momentum

import (
	"bytes"
	"context"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"surflauncher/internal/testkit"
)

func TestRead(t *testing.T) {
	want := testkit.CourseRun()
	got, err := Read(want.MTV())
	if err != nil {
		t.Fatal(err)
	}
	if got.Map != want.Map || got.Player != want.Player || got.Time != want.Time || math.Abs(got.Interval-0.015) > 1e-6 || got.Start != want.Start || got.Finish != want.Finish || len(got.Ticks) != len(want.Ticks) {
		t.Errorf("%s by %s in %v, %d to %d of %d", got.Map, got.Player, got.Time, got.Start, got.Finish, len(got.Ticks))
	}
	for i, w := range want.Ticks {
		if g := got.Ticks[i]; g.Pos != w.Pos || g.Vel != w.Vel || g.Wish != w.Wish || g.Flags != w.Flags {
			t.Fatalf("tick %d: %+v, want %+v", i, g, w)
		}
	}
}

func TestWhatIsNotKnownIsRefused(t *testing.T) {
	good := testkit.CourseRun().MTV()
	at := func(i int, v byte) []byte { b := bytes.Clone(good); b[i] = v; return b }
	for name, b := range map[string][]byte{"empty": nil, "another file": []byte(strings.Repeat("VBSP", 100)), "a newer format": at(4, 3), "another compression": at(122, 2), "less than no time": at(176, 0xff)} {
		if _, err := Read(b); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	for _, c := range []func(*testkit.Run){
		func(r *testkit.Run) { r.Ticks[50].Pos[1] = float32(math.NaN()) },
		func(r *testkit.Run) { r.Ticks[50].Vel[1] = float32(math.Inf(1)) },
		func(r *testkit.Run) { r.Ticks[50].Wish[1] = float32(math.NaN()) },
		func(r *testkit.Run) { r.Finish = len(r.Ticks) + 5 },
	} {
		r := testkit.CourseRun()
		c(&r)
		if _, err := Read(r.MTV()); err == nil {
			t.Error("an impossible run was read")
		}
	}
}

// The body is packed, so damage is done before packing.
func TestDamagedReplaysGiveAnError(t *testing.T) {
	good := testkit.CourseRun().MTV()
	for i := 0; i < len(good); i += 1 + i/50 {
		Read(good[:i])
	}
	run, h := &Run{}, header{frames: 1, keyframes: 2, baselines: 1, classes: 1, propBits: 6}
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		b := make([]byte, r.IntN(400))
		for i := range b {
			b[i] = byte(r.IntN(1 + r.IntN(256)))
		}
		if run.body(context.Background(), append([]byte{0, 0, 0, 'C', 'M', 'o', 'm', 'e', 'n', 't', 'u', 'm', 'P', 'l', 'a', 'y', 'e', 'r', 0}, b...), h) == nil {
			t.Fatal("nonsense was read")
		}
	}
}

func TestAReplayMayOnlyBeAsLongAsARealRun(t *testing.T) {
	good := testkit.CourseRun().MTV()
	run, err := Read(good)
	if err != nil {
		t.Fatal(err)
	}
	was := maxTicks
	defer func() { maxTicks = was }()
	maxTicks = len(run.Ticks) - 1
	if _, err := Read(good); err == nil || !strings.Contains(err.Error(), "longer than any real run") {
		t.Errorf("one tick over the limit: %v", err)
	}
	maxTicks = len(run.Ticks)
	if _, err := Read(good); err != nil {
		t.Errorf("exactly at the limit: %v", err)
	}
	for name, change := range map[string]func(b []byte){
		"twice the ticks":    func(b []byte) { b[177], b[178] = byte(2*len(run.Ticks)), byte(2*len(run.Ticks)>>8) },
		"no property bits":   func(b []byte) { b[192] = 0 },
		"too many prop bits": func(b []byte) { b[192] = 40 },
		"no keyframes":       func(b []byte) { b[181], b[182], b[183], b[184] = 0, 0, 0, 0 },
	} {
		b := bytes.Clone(good)
		change(b)
		if _, err := Read(b); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestReadingStopsWhenAsked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadContext(ctx, testkit.CourseRun().MTV()); err != context.Canceled {
		t.Errorf("got %v", err)
	}
}

func TestNamesHaveALength(t *testing.T) {
	s := &sections{b: append(bytes.Repeat([]byte("x"), maxName+1), 0)}
	if got := s.string(); got != "" || !s.bad {
		t.Errorf("a name of %d bytes was read", len(got))
	}
	s = &sections{b: append(bytes.Repeat([]byte("x"), maxName), 0, 'y')}
	if got := s.string(); len(got) != maxName || s.bad {
		t.Errorf("a name of exactly the limit: %d bytes, bad %v", len(got), s.bad)
	}
}
