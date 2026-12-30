package runs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func put(t *testing.T, s *Store, name string) {
	t.Helper()
	f := filepath.Join(s.data, name)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListIsNewestFirstAndIgnoresOtherFiles(t *testing.T) {
	s := New(t.TempDir())
	if l, err := s.List("surf_a"); len(l) != 0 || err != nil {
		t.Errorf("%v %v", l, err)
	}
	for _, n := range []string{"1700000000_0_0_45885.replay", "1700000000_0_3_5000.replay", "1800000000_2_0_9000.replay", "notes.txt", "x_0_0_1.replay", "1_0_0_1.replay.tmp"} {
		put(t, s, "runs/surf_a/"+n)
	}
	l, err := s.List("surf_a")
	if err != nil || len(l) != 3 {
		t.Fatalf("%v %v", l, err)
	}
	if r := l[0]; r.Track != 2 || r.Time != 9000 || r.When.Unix() != 1800000000 || filepath.Base(r.File) != "1800000000_2_0_9000.replay" {
		t.Errorf("%+v", r)
	}
	if l[1].Stage != 0 || l[2].Stage != 3 {
		t.Errorf("%+v", l[1:])
	}
}

func TestTidyKeepsTheLatestAndTheFastestOfEach(t *testing.T) {
	s := New(t.TempDir())
	put(t, s, "runs/surf_a/100_0_0_1000.replay")
	for i := range 30 {
		put(t, s, fmt.Sprintf("runs/surf_a/%d_0_0_%d.replay", 200+i, 5000+i))
		put(t, s, fmt.Sprintf("runs/surf_b/%d_0_0_%d.replay", 200+i, 5000+i))
	}
	for i := range 5 {
		put(t, s, fmt.Sprintf("runs/surf_a/%d_0_2_%d.replay", 10+i, 700))
	}
	if err := s.Tidy("surf_a"); err != nil {
		t.Fatal(err)
	}
	l, _ := s.List("surf_a")
	whole, stage := 0, 0
	fastest := false
	for _, r := range l {
		if r.Stage == 2 {
			stage++
			continue
		}
		whole++
		fastest = fastest || r.Time == 1000
		if r.Time != 1000 && r.When.Unix() < 210 {
			t.Errorf("too old: %+v", r)
		}
	}
	if whole != Keep+1 || stage != 5 || !fastest {
		t.Errorf("%d of the course, %d of the stage, fastest: %v", whole, stage, fastest)
	}
	if l, _ := s.List("surf_b"); len(l) != 30 {
		t.Errorf("another map lost runs: %d", len(l))
	}
}

func TestSwitched(t *testing.T) {
	s := New(t.TempDir())
	if _, yes := s.Switched(); yes {
		t.Error("nothing was switched")
	}
	put(t, s, "runs.txt") // empty: the plugin is still writing
	if _, yes := s.Switched(); yes {
		t.Error("that isn't an answer yet")
	}
	for _, v := range []string{"0", "1"} {
		os.WriteFile(filepath.Join(s.data, "runs.txt"), []byte(v), 0o644)
		if on, yes := s.Switched(); !yes || on != (v == "1") {
			t.Errorf("%s: %v %v", v, on, yes)
		}
		if _, yes := s.Switched(); yes {
			t.Error("told twice")
		}
	}
}

func TestTimersOwn(t *testing.T) {
	s := New(t.TempDir())
	if l := s.TimersOwn("surf_a"); len(l) != 0 {
		t.Errorf("%v", l)
	}
	for _, n := range []string{"surf_a.replay", "surf_a_s2.replay", "surf_a_1.replay", "surf_b.replay"} {
		put(t, s, "../replaybot/0/"+n)
	}
	if l := s.TimersOwn("surf_a"); len(l) != 2 {
		t.Errorf("%v", l)
	}
}
