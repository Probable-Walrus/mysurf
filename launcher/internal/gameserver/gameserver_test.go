package gameserver

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"surflauncher/internal/testkit"
)

func TestMain(m *testing.M) {
	testkit.MaybeSrcds()
	os.Exit(m.Run())
}

func server(t *testing.T) *Server {
	t.Helper()
	s := New(testkit.InstallSrcds(t), nil)
	s.host = func() string { return "127.0.0.1" } // the pretend server does answer there
	s.startTimeout, s.wrongMap, s.poll, s.quitWait = 5*time.Second, 500*time.Millisecond, 20*time.Millisecond, 3*time.Second
	s.check, s.idle = 20*time.Millisecond, time.Hour
	t.Cleanup(func() { s.Stop() })
	return s
}

func start(t *testing.T, s *Server, m string) {
	t.Helper()
	if err := s.Start(context.Background(), m, []string{"-tickrate", "100"}); err != nil {
		t.Fatal(err)
	}
}

func rcon(t *testing.T, s *Server, cmd string) string {
	t.Helper()
	out, err := s.Command(context.Background(), cmd)
	if err != nil {
		t.Fatalf("%s: %v", cmd, err)
	}
	return out
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never happened: " + what)
}

func problem(t *testing.T, err error, want string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || !strings.Contains(p.Error(), want) {
		t.Fatalf("want a problem about %q, got %v", want, err)
	}
}

func TestStartCommandStop(t *testing.T) {
	s := server(t)
	if st := s.Status(); st != (Status{}) {
		t.Errorf("before: %+v", st)
	}
	start(t, s, "surf_slow")
	st := s.Status()
	if !st.Running || st.Map != "surf_slow" || !strings.HasPrefix(st.Connect, "127.0.0.1:270") {
		t.Errorf("running: %+v", st)
	}
	log, _ := os.ReadFile(filepath.Join(s.dir, "cstrike", "console.log"))
	for _, want := range []string{"-game cstrike", "-ip 127.0.0.1", "+sv_lan 1", "-tickrate 100", "-strictportbind", "+clientport 271", "+map surf_slow"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("not started with %s: %s", want, log)
		}
	}
	if out := rcon(t, s, "echo hello"); out != "hello\n" {
		t.Errorf("answer: %q", out)
	}
	if out := rcon(t, s, "stub big"); len(out) != 10000 {
		t.Errorf("a long answer came back as %d bytes", len(out))
	}
	if err := s.Start(context.Background(), "surf_b", nil); err == nil {
		t.Error("started twice")
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Running || st.Stopped != Asked || st.Map != "" {
		t.Errorf("after stop: %+v", st)
	}
	if _, err := s.Command(context.Background(), "echo x"); err == nil {
		t.Error("a stopped server took a command")
	}
	if err := s.Stop(); err != nil {
		t.Error("stopping a stopped server is fine:", err)
	}
	start(t, s, "surf_a")
}

func TestStartFailures(t *testing.T) {
	for m, want := range map[string]string{"surf_crash": "Engine error: something broke", "surf_missing": "de_dust2", "surf_hang": "didn't answer", "surf_a; quit": "name"} {
		t.Run(m, func(t *testing.T) {
			s := server(t)
			if m == "surf_hang" {
				s.startTimeout = 300 * time.Millisecond
			}
			err := s.Start(context.Background(), m, nil)
			problem(t, err, want)
			if s.Status().Running {
				t.Error("still running")
			}
			if m == "surf_hang" && !strings.Contains(err.Error(), "+rcon_password (hidden)") {
				t.Errorf("the log goes into reports, so it must not show the password: %v", err)
			}
			s.startTimeout = 5 * time.Second
			start(t, s, "surf_a")
		})
	}
	problem(t, New(t.TempDir(), nil).Start(context.Background(), "surf_a", nil), "isn't installed")
}

func TestCancelAndStopDuringStart(t *testing.T) {
	s := server(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := s.Start(ctx, "surf_hang", nil); !errors.Is(err, context.DeadlineExceeded) || s.Status().Running {
		t.Errorf("cancelled: %v %+v", err, s.Status())
	}
	failed := make(chan error)
	go func() { failed <- s.Start(context.Background(), "surf_hang", nil) }()
	until(t, "starting", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.run != nil })
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := <-failed; !errors.Is(err, context.Canceled) {
		t.Errorf("Start after Stop: %v", err)
	}
}

func TestChangeMap(t *testing.T) {
	s := server(t)
	if err := s.ChangeMap(context.Background(), "surf_b"); err == nil {
		t.Error("changed the map of a stopped server")
	}
	start(t, s, "surf_a")
	if err := s.ChangeMap(context.Background(), "surf_b"); err != nil || s.Status().Map != "surf_b" {
		t.Fatalf("%v %+v", err, s.Status())
	}
	problem(t, s.ChangeMap(context.Background(), "surf_gone"), "not found")
	problem(t, s.ChangeMap(context.Background(), "surf_stuck"), "surf_b")
	problem(t, s.ChangeMap(context.Background(), "surf_b; quit"), "name")
	if st := s.Status(); !st.Running || st.Map != "surf_b" {
		t.Errorf("a failed change should leave it as it was: %+v", st)
	}
	problem(t, s.ChangeMap(context.Background(), "surf_crash"), "stopped")
	if st := s.Status(); st.Running || st.Stopped != Crashed {
		t.Errorf("after the crash: %+v", st)
	}
}

func TestPortInUse(t *testing.T) {
	first := server(t)
	start(t, first, "surf_a")
	second := server(t)
	start(t, second, "surf_b")
	if a, b := first.Status(), second.Status(); a.Connect == b.Connect || b.Map != "surf_b" {
		t.Errorf("%+v and %+v", a, b)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	third := server(t)
	third.ports = []int{l.Addr().(*net.TCPAddr).Port}
	problem(t, third.Start(context.Background(), "surf_a", nil), "port")
}

func TestIdleStop(t *testing.T) {
	s := server(t)
	s.idle = 400 * time.Millisecond
	start(t, s, "surf_a")
	rcon(t, s, "stub players 1 2")
	until(t, "the player shows up", func() bool { return s.Status().Players == 1 })
	time.Sleep(600 * time.Millisecond)
	if !s.Status().Running {
		t.Fatal("stopped while someone was playing")
	}
	rcon(t, s, "stub players 0 2")
	left := time.Now()
	until(t, "idle stop", func() bool { return !s.Status().Running })
	if d := time.Since(left); d < 300*time.Millisecond || s.Status().Stopped != Idle {
		t.Errorf("stopped after %v: %+v", d, s.Status())
	}
}

func TestIdleStopWhenNobodyEverJoinsOrItHangs(t *testing.T) {
	for _, cmd := range []string{"echo", "stub mute"} {
		s := server(t)
		s.idle = 200 * time.Millisecond
		start(t, s, "surf_a")
		s.Command(context.Background(), cmd)
		until(t, "idle stop", func() bool { return s.Status().Stopped == Idle })
	}
}

func TestComingBackResetsTheCount(t *testing.T) {
	var i idleCount
	i.limit = 10 * time.Minute
	for range 9 {
		if i.add(time.Minute, false) {
			t.Fatal("too early")
		}
	}
	i.add(time.Minute, true)
	for range 9 {
		if i.add(time.Minute, false) {
			t.Fatal("the count was not reset")
		}
	}
	if !i.add(time.Minute, false) {
		t.Error("never stops")
	}
}

func TestCrashWhilePlaying(t *testing.T) {
	changed := make(chan struct{}, 100)
	s := server(t)
	s.changed = func() { changed <- struct{}{} }
	start(t, s, "surf_a")
	for len(changed) > 0 {
		<-changed
	}
	s.Command(context.Background(), "stub die")
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was told")
	}
	if st := s.Status(); st.Running || st.Stopped != Crashed {
		t.Errorf("%+v", st)
	}
}

func TestStopForcesAServerThatIgnoresQuit(t *testing.T) {
	s := server(t)
	s.quitWait = 200 * time.Millisecond
	start(t, s, "surf_a")
	addr := s.Status().Connect
	rcon(t, s, "stub deaf")
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if c, err := net.Dial("tcp", addr); err == nil {
		c.Close()
		t.Error("the process is still there")
	}
}

func TestWrongPasswordAndOddCommands(t *testing.T) {
	s := server(t)
	start(t, s, "surf_a")
	if _, err := sendRCON(context.Background(), s.Status().Connect, "wrong", "echo x"); !errors.Is(err, errPassword) {
		t.Errorf("got %v", err)
	}
	for _, cmd := range []string{"", "echo a\nquit", strings.Repeat("x", 600)} {
		if _, err := s.Command(context.Background(), cmd); err == nil {
			t.Errorf("sent %q", cmd)
		}
	}
}

func TestReadInfoSurvivesJunk(t *testing.T) {
	good := "\xff\xff\xff\xffI\x11Name\x00surf_a\x00cstrike\x00CS\x00\xf0\x00\x03\x10\x02dw"
	if i, err := readInfo([]byte(good)); err != nil || i != (info{"surf_a", 1}) {
		t.Errorf("%+v %v", i, err)
	}
	for n := range len(good) - 2 {
		if _, err := readInfo([]byte(good[:n])); err == nil {
			t.Errorf("accepted only %d bytes", n)
		}
	}
}

func TestOnlyThisPCStaysOnTheServer(t *testing.T) {
	s := server(t)
	s.guardEvery = 10 * time.Millisecond
	start(t, s, "surf_a")
	ask := func(cmd string) string {
		t.Helper()
		out, err := s.Command(context.Background(), cmd)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ask("stub client 127.0.0.1:27005")
	ask("stub client 192.168.7.7:27005")
	for end := time.Now().Add(3 * time.Second); strings.Contains(ask("status"), "192.168.7.7"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("someone from another device is still on the server")
		}
	}
	if said := ask("stub said"); !strings.Contains(said, "kickid 3 ") || !strings.Contains(said, "addip 0 192.168.7.7") || strings.Contains(said, "kickid 2 ") {
		t.Errorf("the server was told: %s", said)
	}
	if st := ask("status"); !strings.Contains(st, "127.0.0.1:27005") {
		t.Errorf("the player on this PC was removed too: %s", st)
	}
	log, _ := os.ReadFile(filepath.Join(s.dir, "cstrike", "console.log"))
	for _, want := range []string{"+sv_allowupload 0", "+sv_rcon_log 0"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("the server was started without %s", want)
		}
	}
	if strings.Contains(string(log), "sv_password") {
		t.Error("a password makes Steam ask before joining")
	}
}

// What a real server answered, with one visitor added whose name tries to look like part of the line.
func TestWhoIsNotFromThisPC(t *testing.T) {
	status := `hostname: Counter-Strike: Source
version : 11345315/24 11345315 insecure
udp/ip  : 192.168.2.62:27015
map     : surf_utopia_njv at: 0 x, 0 y, 0 z
players : 3 humans, 1 bots (16 max)
edicts  : 182 used of 2048 max
# userid name                uniqueid            connected ping loss state  adr
#      2 "kpk"               STEAM_ID_LAN        00:21        5    0 active 192.168.2.62:27005
#      3 "Replay bot"        BOT                                     active
#      4 "x active 192.168.2.62:27005" STEAM_ID_LAN 00:02 9 0 spawning 192.168.2.77:27005
#      5 "loop"              STEAM_ID_LAN        00:05        5    0 active 127.0.0.1:27005
#      6 "# 2 far"           STEAM_ID_LAN        00:01       40    0 connecting 10.0.0.9:51000`
	got := others(status, "192.168.2.62")
	if len(got) != 2 || got[0] != (other{4, "192.168.2.77"}) || got[1] != (other{6, "10.0.0.9"}) {
		t.Errorf("got %+v", got)
	}
	if got := others("", "192.168.2.62"); len(got) != 0 {
		t.Errorf("an empty answer gave %+v", got)
	}
}

func TestStartsOnceMoreWhenSourceModFetchedDataForThisGame(t *testing.T) {
	s := server(t)
	starts := func() int {
		b, _ := os.ReadFile(filepath.Join(s.dir, "cstrike", "starts"))
		return strings.Count(string(b), "\n")
	}
	var stops atomic.Int32
	s.changed = func() {
		if s.Status().Stopped != "" {
			stops.Add(1)
		}
	}
	start(t, s, "surf_fetch")
	if st := s.Status(); starts() != 2 || !st.Running || st.Map != "surf_fetch" || stops.Load() != 0 {
		t.Errorf("new data for this game: %d starts, %d stops told, %+v", starts(), stops.Load(), st)
	}
	if out := rcon(t, s, "echo hello"); out != "hello\n" {
		t.Errorf("answer: %q", out)
	}
	s.Stop()
	start(t, s, "surf_fetch")
	if starts() != 3 {
		t.Errorf("new data for another game: %d starts in all, want 3", starts())
	}
}
