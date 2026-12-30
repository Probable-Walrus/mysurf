package records

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"surflauncher/internal/catalog"
	"surflauncher/internal/replay"
	"surflauncher/internal/testkit"
	"surflauncher/internal/zones"
)

type world struct {
	t     *testing.T
	s     *Store
	m     catalog.Map
	file  string
	clock time.Time

	mu       sync.Mutex
	asked    int
	got      int
	down     bool
	unknown  bool
	runs     map[string][]byte
	best     string
	seconds  float64
	points   string
	theirs   string
	searched []string
}

func newWorld(t *testing.T) *world {
	dir := t.TempDir()
	w := &world{t: t, m: catalog.Map{Name: testkit.CourseName, SHA1: "aa"}, file: filepath.Join(dir, "course.bsp"), clock: time.Unix(1800000000, 0),
		runs: map[string][]byte{"one": testkit.CourseRun().MTV()}, best: "one", seconds: testkit.CourseRun().Time}
	w.write(testkit.Course())
	db := zones.File(dir)
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := zones.Import(db, nil, 3500); err != nil {
		t.Fatal(err)
	}
	for _, z := range courseZones() {
		w.sql(dir, "INSERT INTO mapzones (map, type, corner1_x, corner1_y, corner1_z, corner2_x, corner2_y, corner2_z, data) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			z.Map, z.Type, z.Box[0], z.Box[1], z.Box[2], z.Box[3], z.Box[4], z.Box[5], z.Data)
	}
	srv := httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(srv.Close)
	w.s = New(dir).UseAPI(srv.URL)
	w.s.now = func() time.Time { return w.clock }
	return w
}

func (w *world) write(boxes map[string]*testkit.Box, points []map[string]string) {
	if err := os.WriteFile(w.file, testkit.CourseBSP(boxes, points), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) sql(dir, q string, args ...any) {
	w.t.Helper()
	db, err := sql.Open("sqlite", zones.File(dir))
	if err != nil {
		w.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(q, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) serve(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()
	run, isRun := strings.CutPrefix(r.URL.Path, "/runs/")
	switch {
	case w.down:
		http.Error(rw, "down", 503)
	case isRun:
		w.got++
		rw.Write(w.runs[run])
	case r.URL.Path == "/maps":
		w.asked++
		name := w.m.Name
		if w.theirs != "" {
			name = w.theirs
		}
		if w.unknown {
			name += "other"
		}
		w.searched = append(w.searched, r.URL.Query().Get("search"))
		if !strings.Contains(name, r.URL.Query().Get("search")) { // it only finds names that have what was asked for in them
			fmt.Fprint(rw, `{"data":[{"id":6,"name":"surf_course2"}]}`)
			return
		}
		fmt.Fprintf(rw, `{"data":[{"id":6,"name":"surf_course2"},{"id":7,"name":%q}]}`, name)
	case r.URL.Path == "/maps/7/leaderboard" && r.URL.Query().Get("gamemode") == "1":
		if w.best == "" {
			fmt.Fprint(rw, `{"data":[]}`)
			return
		}
		to := w.points
		if to == "" {
			to = "http://" + r.Host + "/runs/" + w.best
		}
		fmt.Fprintf(rw, `{"data":[{"time":%v,"replayHash":%q,"downloadURL":%q,"user":{"alias":"Somebody"}}]}`, w.seconds, w.best, to)
	default:
		http.NotFound(rw, r)
	}
}

func (w *world) update() Record {
	w.t.Helper()
	if err := w.s.Update(context.Background(), w.m, w.file); err != nil {
		w.t.Log(err)
	}
	return w.s.All()[w.m.Name]
}

func (w *world) bot(tick int) *replay.Replay {
	b, err := os.ReadFile(w.s.file(w.m.Name, fmt.Sprintf("-%d.replay", tick)))
	if err != nil {
		return nil
	}
	r, err := replay.Read(b)
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}

func (w *world) says() string {
	b, _ := os.ReadFile(w.s.file(w.m.Name, ".txt"))
	return strings.TrimSpace(string(b))
}

func TestARunThatFitsIsSavedForTheBot(t *testing.T) {
	w := newWorld(t)
	ms := int(testkit.CourseRun().Time*1000 + 0.5)
	if r := w.update(); r != (Record{Time: ms, Player: "Somebody"}) {
		t.Fatalf("%+v, want %d", r, ms)
	}
	a, b := w.bot(66), w.bot(100)
	if a == nil || b == nil || w.says() != "" {
		t.Fatal("files are missing, or there is a reason with them")
	}
	run := testkit.CourseRun()
	if a.Map != w.m.Name || len(a.Frames)-a.Pre-a.Post != run.Finish-run.Start || a.Frames[a.Pre].Pos != run.Ticks[run.Start].Pos || a.Seconds != b.Seconds || b.Tickrate != 100 {
		t.Errorf("%d frames, %d before, %d after, run %d to %d, %v %v, %v s and %v s, tick %v", len(a.Frames), a.Pre, a.Post, run.Start, run.Finish, a.Frames[a.Pre].Pos, run.Ticks[run.Start].Pos, a.Seconds, b.Seconds, b.Tickrate)
	}
	if first, last := a.Frames[0].Stage, a.Frames[len(a.Frames)-1].Stage; first != 1 || last != 2 {
		t.Errorf("stages %d to %d", first, last)
	}
}

func TestAMapUnderANameWithOnePartLessOrMoreIsFound(t *testing.T) {
	for ours, theirs := range map[string]string{testkit.CourseName + "_njv": testkit.CourseName, testkit.CourseName: testkit.CourseName + "_ez"} {
		w := newWorld(t)
		w.sql(w.s.server, "UPDATE mapzones SET map = ?", ours)
		run := testkit.CourseRun()
		run.Map = theirs
		w.m.Name, w.theirs, w.runs["one"] = ours, theirs, run.MTV()
		if r := w.update(); r.Time == 0 || r.Problem != "" {
			t.Errorf("ours %s, theirs %s: %+v, asked for %q", ours, theirs, r, w.searched)
		}
	}

	w := newWorld(t)
	w.theirs = w.m.Name + "2"
	if r := w.update(); r.Problem != None {
		t.Errorf("another map's run was taken: %+v", r)
	}
	if shorter("surf_beginner") != "" || shorter("surf_utopia_njv") != "surf_utopia" {
		t.Error("shorter:", shorter("surf_beginner"), shorter("surf_utopia_njv"))
	}
}

func TestMomentumIsAskedOnceADay(t *testing.T) {
	w := newWorld(t)
	for range 3 {
		w.update()
	}
	if w.asked != 1 || w.got != 1 {
		t.Errorf("asked %d times, downloaded %d", w.asked, w.got)
	}
	w.clock = w.clock.Add(25 * time.Hour)
	w.update()
	if w.asked != 2 || w.got != 1 {
		t.Errorf("a day later: asked %d times, downloaded %d", w.asked, w.got)
	}
	os.Remove(w.s.file(w.m.Name, "-100.replay"))
	if w.update(); w.bot(100) == nil {
		t.Error("a file that went missing doesn't come back")
	}
}

func TestReasonsForNoRun(t *testing.T) {
	for want, c := range map[string]func(*world){
		None:       func(w *world) { w.best = "" },
		Unreadable: func(w *world) { w.runs["one"] = w.runs["one"][:900] },
		NotNow:     func(w *world) { w.down = true },
		DoesntFit: func(w *world) {
			boxes, points := testkit.Course()
			boxes["landing"].Max[2] += 8
			w.write(boxes, points)
		},
		NoZones: func(w *world) { w.sql(w.s.server, "DELETE FROM mapzones WHERE type = 1") },
	} {
		t.Run(want, func(t *testing.T) {
			w := newWorld(t)
			c(w)
			if r := w.update(); r != (Record{Problem: want}) || w.says() != want || w.bot(66) != nil {
				t.Errorf("%+v, and the server says %q", r, w.says())
			}
		})
	}
	w := newWorld(t)
	w.unknown = true
	if r := w.update(); r.Problem != None {
		t.Errorf("a map Momentum doesn't have: %+v", r)
	}
	w = newWorld(t)
	w.seconds = 3
	if r := w.update(); r.Problem != Unreadable {
		t.Errorf("%+v", r)
	}
	w = newWorld(t)
	w.points = "https://example.com/run"
	if r := w.update(); r.Problem != NotNow || w.got != 0 {
		t.Errorf("sent to another site: %+v", r)
	}
}

func TestAFailedDownloadIsTriedAgainAtOnce(t *testing.T) {
	w := newWorld(t)
	w.down = true
	w.update()
	w.down = false
	if r := w.update(); r.Time == 0 || w.says() != "" {
		t.Errorf("%+v %q", r, w.says())
	}
	w.down, w.clock = true, w.clock.Add(48*time.Hour)
	if r := w.update(); r.Time == 0 || w.bot(66) == nil {
		t.Errorf("the saved run should work offline: %+v", r)
	}
}

func TestARefusedRunIsNotDownloadedAgain(t *testing.T) {
	w := newWorld(t)
	w.runs["two"] = []byte("damaged")
	w.best = "two"
	w.update()
	w.clock = w.clock.Add(25 * time.Hour)
	if r := w.update(); r.Problem != Unreadable || w.got != 1 {
		t.Errorf("%+v, downloaded %d times", r, w.got)
	}
	w.best, w.clock = "one", w.clock.Add(25*time.Hour)
	if r := w.update(); r.Time == 0 {
		t.Errorf("a new record was not looked at: %+v", r)
	}
	w.best, w.clock = "two", w.clock.Add(25*time.Hour)
	w.runs["two"] = []byte("damaged")
	if r := w.update(); r.Time == 0 || w.bot(66) == nil {
		t.Errorf("the one we had still fits: %+v", r)
	}
}

func TestAnotherMapOrOtherZonesAreJudgedAgain(t *testing.T) {
	w := newWorld(t)
	w.update()
	boxes, points := testkit.Course()
	boxes["landing"].Max[2] += 8
	w.write(boxes, points)
	w.m.SHA1 = "bb"
	if r := w.update(); r.Problem != DoesntFit || w.bot(66) != nil {
		t.Errorf("a new version of the map: %+v", r)
	}
	w.write(testkit.Course())
	w.m.SHA1 = "cc"
	before := w.update().Time
	w.sql(w.s.server, "UPDATE mapzones SET corner1_x = 6450 WHERE type = 1")
	if r := w.update(); r.Time == 0 || r.Time >= before {
		t.Errorf("the end zone is nearer, so the time is shorter: %d, was %d", r.Time, before)
	}
}

func TestStoppingLeavesEverythingAsItWas(t *testing.T) {
	w := newWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.s.Update(ctx, w.m, w.file); err == nil || len(w.s.All()) != 0 {
		t.Errorf("%v %v", err, w.s.All())
	}
}

func TestOnlyALittleAfterTheFinishIsKept(t *testing.T) {
	w := newWorld(t)
	run := testkit.CourseRun()
	still := run.Ticks[len(run.Ticks)-1]
	still.Vel = [3]float32{}
	for range 5000 { // 75 seconds of standing in the end zone
		run.Ticks = append(run.Ticks, still)
	}
	w.runs["one"] = run.MTV()
	if r := w.update(); r.Time == 0 {
		t.Fatalf("the run should still fit: %+v, %s", r, w.says())
	}
	a, interval := w.bot(66), 0.015
	if after := int(lead / interval); a == nil || a.Post > after || a.Post < after-1 || len(a.Frames) > run.Finish+after {
		t.Errorf("%d frames after the finish, %d in all", a.Post, len(a.Frames))
	}
}

func TestOnlyMomentumsServersAreAsked(t *testing.T) {
	s := New(t.TempDir())
	for address, want := range map[string]bool{
		"https://api.momentum-mod.org/v1/maps": true, "https://cdn.momentum-mod.org/runs/abc": true,
		"http://api.momentum-mod.org/v1/maps": false, "http://cdn.momentum-mod.org/runs/abc": false,
		"https://momentum-mod.org.example.com/x": false, "https://examplemomentum-mod.org/x": false, "https://api.momentum-mod.org@example.com/x": false,
		"https://cdn.momentum-mod.org:8443/x": false, "https://127.0.0.1/x": false, "http://192.168.1.1/x": false, "file:///c:/x": false,
	} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.allowed(u) == nil; got != want {
			t.Errorf("%s: allowed %v", address, got)
		}
	}
	w := newWorld(t)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { t.Error("another server was asked") }))
	defer elsewhere.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, elsewhere.URL+"/x", http.StatusFound)
	}))
	defer redirect.Close()
	w.s.api = redirect.URL
	if _, err := w.s.get(context.Background(), redirect.URL+"/maps", 1000); err == nil || !strings.Contains(err.Error(), "not Momentum's") {
		t.Errorf("a redirect to another server: %v", err)
	}
}

func TestNamesFromOutsideAreTidied(t *testing.T) {
	for in, want := range map[string]string{"Somebody": "Somebody", "a\nb\x00c": "abc", "x\u202egnp.exe": "xgnp.exe", strings.Repeat("\u00e9", 100): strings.Repeat("\u00e9", 64)} {
		if got := tidy(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}
