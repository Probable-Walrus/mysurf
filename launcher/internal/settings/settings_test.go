package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestRecommendedIsKSFStyleAndValid(t *testing.T) {
	s := Recommended()
	want := Settings{Tickrate: 66, AirAccelerate: 150, MaxVelocity: 3500, Gravity: 800, AutoBhop: true, BhopLimit: 4, ReplayBot: true, WorldRecords: true, SaveRuns: true}
	if s != want {
		t.Errorf("got %+v", s)
	}
	if e := s.Validate(); len(e) != 0 {
		t.Errorf("recommended settings are invalid: %v", e)
	}
}

func TestLimits(t *testing.T) {
	for _, c := range []struct {
		field string
		set   func(*Settings, int)
		ok    []int
		bad   []int
	}{
		{"tickrate", func(s *Settings, v int) { s.Tickrate = v }, []int{66, 100}, []int{0, 65, 128, -66}},
		{"airAccelerate", func(s *Settings, v int) { s.AirAccelerate = v }, []int{1, 150, 10000}, []int{0, -1, 10001}},
		{"maxVelocity", func(s *Settings, v int) { s.MaxVelocity = v }, []int{500, 3500, 100000}, []int{0, 499, 100001}},
		{"gravity", func(s *Settings, v int) { s.Gravity = v }, []int{1, 800, 5000}, []int{0, -800, 5001}},
		{"bhopLimit", func(s *Settings, v int) { s.BhopLimit = v }, []int{0, 4, 100}, []int{-1, 101}},
	} {
		for _, v := range c.ok {
			s := Recommended()
			c.set(&s, v)
			if e := s.Validate(); len(e) != 0 {
				t.Errorf("%s=%d should be allowed: %v", c.field, v, e)
			}
		}
		for _, v := range c.bad {
			s := Recommended()
			c.set(&s, v)
			if e := s.Validate(); len(e) != 1 || e[c.field] == "" {
				t.Errorf("%s=%d should be refused with a message for that field, got %v", c.field, v, e)
			}
		}
	}
}

func TestExtraCommands(t *testing.T) {
	for _, ok := range []string{"", "sv_friction 4", "sv_friction 4\r\n\r\n// a note\nsv_staminamax 0", `hostname "My server"`} {
		s := Recommended()
		s.ExtraCommands = ok
		if e := s.Validate(); len(e) != 0 {
			t.Errorf("%q should be allowed: %v", ok, e)
		}
	}
	for _, bad := range []string{
		"sv_lan 0", "SV_LAN 0", "  sv_lan 0", `"sv_lan" 0`, "sv_friction 4; sv_lan 0", "sv_friction 4;;rcon_password x", "sv_friction 4;\"sv_lan\" 0",
		"rcon_password hi", "quit", "exit", "exec other.cfg", "alias x quit", "map surf_a", "changelevel surf_a", "sm_cvar sv_lan 0", "sm_rcon quit", "rcon quit",
		"sv_gravity 1", "sv_airaccelerate 1", "sv_maxvelocity 1", "localsurf_bhop_limit 0", "plugin_load x", "ip 0.0.0.0", "meta load x", "sv_cheats\t1\x00", "sv_friction ‮4",
		"sv_friction " + strings.Repeat("4", 300), strings.Repeat("sv_friction 4\n", 60),
	} {
		s := Recommended()
		s.ExtraCommands = bad
		if e := s.Validate(); e["extraCommands"] == "" {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestNeedsRestart(t *testing.T) {
	a, b := Recommended(), Recommended()
	b.Gravity, b.AutoBhop, b.ExtraCommands = 600, false, "sv_friction 4"
	if NeedsRestart(a, b) {
		t.Error("these apply while the server runs")
	}
	b.Tickrate = 100
	if !NeedsRestart(a, b) {
		t.Error("tickrate needs a restart")
	}
}

func TestServerConfig(t *testing.T) {
	s := Recommended()
	s.ExtraCommands = "sv_friction 4\r\nsv_staminamax 0"
	got := s.ServerConfig()
	for _, line := range []string{"sv_gravity 800", "localsurf_airaccelerate 150", "localsurf_autobhop 1", "localsurf_bhop_limit 4", "localsurf_bhop_speed 270", "localsurf_bhop_cooldown 0.5", "shavit_replay_bot_enabled 1", "sv_friction 4", "sv_staminamax 0"} {
		if !strings.Contains(got, "\n"+line+"\n") {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
	if strings.Contains(got, "maxvelocity") {
		t.Error("the timer sets max velocity per map from its database; a line here could undo that")
	}
	if strings.Contains(got, "\r") {
		t.Error("line endings should be plain")
	}
	if strings.Index(got, "sv_friction") < strings.Index(got, "sv_gravity") {
		t.Error("extra commands must come last")
	}
}

func TestSwitchesOff(t *testing.T) {
	s := Recommended()
	s.AutoBhop, s.ReplayBot = false, false
	if c := s.ServerConfig(); !strings.Contains(c, "localsurf_bhop_limit 4\n") || !strings.Contains(c, "shavit_replay_bot_enabled 0\n") {
		t.Error(c)
	}
	if c := s.ServerConfig(); !strings.Contains(c, "localsurf_autobhop 0\n") {
		t.Error(c)
	}
}

func TestLaunchArgs(t *testing.T) {
	s := Recommended()
	if got := s.LaunchArgs(); len(got) != 0 {
		t.Errorf("66 is the game's own tickrate, so nothing should be added: %v", got)
	}
	s.Tickrate = 100
	if got := s.LaunchArgs(); !reflect.DeepEqual(got, []string{"-tickrate", "100"}) {
		t.Error(got)
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not", "there", "yet")
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Get() != Recommended() {
		t.Error("first run should use the recommended settings")
	}
	s := Recommended()
	s.Tickrate, s.ExtraCommands = 100, "sv_friction 4"
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil || again.Get() != s {
		t.Errorf("got %+v, %v", again.Get(), err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestStoreRefusesInvalid(t *testing.T) {
	st, _ := Open(t.TempDir())
	s := Recommended()
	s.Gravity = -1
	err := st.Save(s)
	if fe, ok := err.(FieldErrors); !ok || fe["gravity"] == "" {
		t.Errorf("got %v", err)
	}
	if st.Get() != Recommended() {
		t.Error("a refused save must change nothing")
	}
}

func TestStoreSurvivesDamage(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte(`{"tickrate":100,"gravity":-5,"unknown":1}`), 0o644)
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s := st.Get(); s.Tickrate != 100 || s.Gravity != 800 || s.AirAccelerate != 150 || !s.AutoBhop {
		t.Errorf("want the good value kept and the rest recommended, got %+v", s)
	}
	os.WriteFile(file, []byte(`{"tickrate":`), 0o644)
	st, err = Open(dir)
	if err != nil || st.Get() != Recommended() {
		t.Errorf("got %+v, %v", st.Get(), err)
	}
	if b, _ := os.ReadFile(file + ".damaged"); string(b) != `{"tickrate":` {
		t.Error("the damaged file should be kept beside it")
	}
}

func TestLibrary(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenLibrary(dir)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(l.SetFavorite("surf_a", true))
	must(l.SetFavorite("surf_b", true))
	must(l.SetFavorite("surf_a", true))
	must(l.SetFavorite("surf_b", false))
	must(l.SetCompleted("surf_c", true))
	must(l.Played("surf_a"))
	must(l.Played("surf_b"))
	must(l.Played("surf_a"))
	again, err := OpenLibrary(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := LibraryData{Favorites: []string{"surf_a"}, Recent: []string{"surf_a", "surf_b"}, Completed: []string{"surf_c"}}
	if got := again.Get(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	for i := range 40 {
		must(l.Played("surf_" + strings.Repeat("x", i+1)))
	}
	if n := len(l.Get().Recent); n != 20 {
		t.Errorf("recent list should stop at 20, got %d", n)
	}
	l.Get().Favorites[0] = "changed"
	if l.Get().Favorites[0] != "surf_a" {
		t.Error("Get must return a copy")
	}
}

func TestEmptyLibraryHasEmptyLists(t *testing.T) {
	l, _ := OpenLibrary(t.TempDir())
	if d := l.Get(); d.Favorites == nil || d.Recent == nil || d.Completed == nil {
		t.Error("the page expects [] and not null")
	}
}

func TestLibraryKeepsChangesMadeAtTheSameTime(t *testing.T) {
	l, _ := OpenLibrary(t.TempDir())
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() { l.SetFavorite(strings.Repeat("a", i+1), true) })
	}
	wg.Wait()
	if n := len(l.Get().Favorites); n != 20 {
		t.Errorf("got %d of 20", n)
	}
}

func TestExtraCommandsCantOpenTheServer(t *testing.T) {
	for _, line := range []string{"sv_password x", `sv_password ""`, "sv_lan:0", "sv_lan(0", "quit{", "exec'other.cfg", "SV_LAN\t0", `"rcon_password"x`,
		"sv_friction 4; sv_password:", "rcon_password=x", "plugin_load(x", "localsurf_wr:0"} {
		s := Recommended()
		s.ExtraCommands = line
		if s.Validate()["extraCommands"] == "" {
			t.Errorf("%q should be refused", line)
		}
	}
	for _, line := range []string{"sv_friction 4", "mp_roundtime 5; sv_friction 4", "// sv_lan 0", "sv_lanparty 1"} {
		s := Recommended()
		s.ExtraCommands = line
		if e := s.Validate(); len(e) != 0 {
			t.Errorf("%q should be fine: %v", line, e)
		}
	}
}
