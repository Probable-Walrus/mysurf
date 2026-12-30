package app

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"surflauncher/contract"
	"surflauncher/contract/contracttest"
	"surflauncher/internal/catalog"
	"surflauncher/internal/gameserver"
	"surflauncher/internal/mapstore"
	"surflauncher/internal/records"
	"surflauncher/internal/replay"
	"surflauncher/internal/serverpack"
	"surflauncher/internal/settings"
	"surflauncher/internal/setup"
	"surflauncher/internal/testkit"
	"surflauncher/internal/zones"
)

func TestMain(m *testing.M) {
	testkit.MaybeSrcds()
	testkit.MaybeSteamCMD()
	os.Exit(m.Run())
}

type world struct {
	t      *testing.T
	o      Options
	game   string
	server string
	pack   *serverpack.Pack
	gate   chan struct{}
	slow   time.Duration
	fail   atomic.Bool
	asked  atomic.Int32
	own    string

	mu     sync.Mutex
	opened []string
}

var ports atomic.Int32

const have, missing = "surf_have", "surf_missing_one"

func write(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
}

func zipOf(files map[string][]byte) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, _ := z.CreateHeader(&zip.FileHeader{Name: n}) // not compressed: the pretend SteamCMD is big
		w.Write(s)
	}
	z.Close()
	return b.Bytes()
}

func newWorld(t *testing.T) *world {
	t.Helper()
	packed, err := os.ReadFile("../mapstore/testdata/map.bsp.bz2")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(bzip2.NewReader(bytes.NewReader(packed)))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(plain)
	var list []catalog.Map
	for _, n := range []string{"surf_crash", "surf_gone", have, missing} {
		list = append(list, catalog.Map{Name: n, SHA1: hex.EncodeToString(sum[:]), Size: int64(len(plain)), DownloadSize: int64(len(packed))})
	}
	root := t.TempDir()
	w := &world{t: t, game: filepath.Join(root, "Game"), server: testkit.InstallSrcds(t)}
	write(t, filepath.Join(w.game, "cstrike", "gameinfo.txt"), nil)
	write(t, filepath.Join(w.game, "cstrike", "steam.inf"), []byte("PatchVersion=9540945\n"))
	write(t, filepath.Join(w.game, "hl2.exe"), nil)
	write(t, filepath.Join(w.server, "cstrike", "steam.inf"), []byte("PatchVersion=9540945\n"))
	write(t, filepath.Join(w.server, "cstrike", "maps", have+".bsp"), plain)

	w.own = filepath.Join(root, "Downloads", "Surf_Own.bsp")
	boxes, points := testkit.Course()
	write(t, w.own, testkit.CourseBSP(boxes, points))

	mods := zipOf(map[string][]byte{"addons/metamod.vdf": []byte("mm")})
	modsSum := sha256.Sum256(mods)
	steamcmd := "steamcmd.sh"
	if runtime.GOOS == "windows" {
		steamcmd = "steamcmd.exe"
	}
	web := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mods.zip":
			rw.Write(mods)
		case "/momentum/maps":
			w.asked.Add(1)
			io.WriteString(rw, `{"data":[]}`)
		case "/steamcmd.zip":
			self, _ := os.Executable()
			b, _ := os.ReadFile(self)
			rw.Write(zipOf(map[string][]byte{steamcmd: b}))
		default:
			if w.fail.Swap(false) {
				http.NotFound(rw, r)
				return
			}
			time.Sleep(w.slow)
			if w.gate != nil {
				select {
				case <-w.gate:
				case <-r.Context().Done():
					return
				}
			}
			http.ServeContent(rw, r, "", time.Time{}, bytes.NewReader(packed))
		}
	}))
	t.Cleanup(web.Close)
	w.pack = &serverpack.Pack{Files: map[string][]byte{"addons/sourcemod/plugins/localsurf.smx": []byte("1")},
		Manifest: serverpack.Manifest{Version: "v1", Install: []serverpack.Source{{Name: "Mods", URL: web.URL + "/mods.zip", SHA256: hex.EncodeToString(modsSum[:])}}}}
	port := 28000 + int(ports.Add(1))*10
	w.o = Options{Catalog: catalog.New(list), Dir: filepath.Join(root, "App data"), Pack: w.pack,
		JoinWait: 20 * time.Millisecond, RefreshTimes: 20 * time.Millisecond,
		FindGame:   func() (string, bool) { return w.game, true },
		Browse:     func(string, string) (string, error) { return w.game, nil },
		PickMap:    func(string) (string, error) { return w.own, nil },
		OpenGame:   func(a string) error { w.mu.Lock(); defer w.mu.Unlock(); w.opened = append(w.opened, a); return nil },
		NewMaps:    func(s, g string) *mapstore.Store { return mapstore.New(s, g).UseMirror(web.URL) },
		NewRecords: func(d string) *records.Store { return records.New(d).UseAPI(web.URL + "/momentum") },
		NewServer: func(d string, f func()) *gameserver.Server {
			return gameserver.New(d, f).ForTest("127.0.0.1", port)
		},
		NewInstaller: func(d string, p *serverpack.Pack) *setup.Installer {
			return setup.New(d, p).ForTest(web.URL + "/steamcmd.zip")
		}}
	return w
}

func (w *world) opens() int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.opened) }

func (w *world) ready() *world {
	w.t.Helper()
	if err := w.o.NewInstaller(w.server, w.pack).Install(context.Background(), w.o.Catalog.Maps(), settings.Recommended(), nil); err != nil {
		w.t.Fatal(err)
	}
	write(w.t, filepath.Join(w.server, "cstrike", "addons", "sourcemod", "data", "localsurf", "wr", "surf_gone.json"), []byte(`{"time":45885,"player":"Somebody"}`))
	write(w.t, filepath.Join(w.o.Dir, "folders.json"), []byte(`{"game":`+quote(w.game)+`,"server":`+quote(w.server)+`}`))
	return w
}

func someoneElses(t *testing.T) string {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "srcds.exe"), nil)
	return dir
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func (w *world) open() *Backend {
	w.t.Helper()
	b, err := New(w.o)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(b.Close)
	return b
}

func TestKeepsTheContract(t *testing.T) {
	contracttest.Run(t, func(t *testing.T, s contracttest.Start) contracttest.Env {
		w := newWorld(t)
		w.fail.Store(s.FailDownload)
		if s.Watch {
			w.slow = 300 * time.Millisecond
		}
		if s.Slow {
			w.gate = make(chan struct{})
		}
		if s.NoGame {
			w.o.FindGame = func() (string, bool) { return "", false }
		}
		if !s.FirstRun {
			w.ready()
		}
		return contracttest.Env{Backend: w.open(), Catalog: w.o.Catalog, Installed: have, Missing: missing, GoodGame: w.game, BadGame: t.TempDir(),
			NewServer: filepath.Join(t.TempDir(), "New"), OldServer: someoneElses(t),
			MapFile: w.own, MapFileName: "surf_own"}
	})
}

func until(t *testing.T, b *Backend, what string, ok func(contract.State) bool) contract.State {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if s := b.State(); ok(s) {
			return s
		}
	}
	s := b.State()
	t.Fatalf("never reached: %s. Job %+v, server %+v, setup %+v", what, s.Job, s.Server, s.Setup)
	return s
}

func on(m string) func(contract.State) bool {
	return func(s contract.State) bool { return s.Job == nil && s.Server != nil && s.Server.Map == m }
}

func failed(s contract.State) bool { return s.Job != nil && s.Job.Error != "" }

func launch(t *testing.T, b *Backend, m string) {
	t.Helper()
	if err := b.Launch(m); err != nil {
		t.Fatal(err)
	}
}

func (w *world) play(b *Backend, m string) {
	w.t.Helper()
	launch(w.t, b, m)
	until(w.t, b, "running", on(m))
}

func (w *world) rcon(b *Backend, cmd string) string {
	w.t.Helper()
	out, err := b.at.server.Command(context.Background(), cmd)
	if err != nil {
		w.t.Fatalf("%s: %v", cmd, err)
	}
	return out
}

func refused(t *testing.T, err error) {
	t.Helper()
	var e *contract.Error
	if !errors.As(err, &e) || e.Message == "" {
		t.Errorf("want a message for the user, got %v", err)
	}
}

func TestCrashWhilePlayingIsShownAndCanBeRetried(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	w.play(b, have)
	b.at.server.Command(context.Background(), "stub die")
	if s := until(t, b, "crash shown", failed); s.Server != nil || s.Job.Map != have {
		t.Errorf("%+v %+v", s.Server, s.Job)
	}
	w.play(b, have)
}

func TestFailuresWhileStartingAndChanging(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	launch(t, b, "surf_crash")
	if s := until(t, b, "failure", failed); s.Server != nil || !strings.Contains(s.Job.Error, "start the server") || strings.Contains(s.Job.Detail, "\n") {
		t.Errorf("%+v", s.Job)
	}
	w.play(b, have)
	launch(t, b, "surf_gone")
	if s := until(t, b, "failure", failed); s.Server == nil || s.Server.Map != have {
		t.Errorf("the server should stay where it was: %+v", s.Server)
	}
	launch(t, b, "surf_crash")
	if s := until(t, b, "failure", failed); s.Job.Map != "surf_crash" {
		t.Errorf("%+v", s.Job)
	}
	until(t, b, "server gone", func(s contract.State) bool { return s.Server == nil })
}

func TestCancelWhileChangingKeepsTheServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	w.gate = make(chan struct{})
	b := w.open()
	w.play(b, have)
	launch(t, b, missing)
	b.Cancel()
	if s := b.State(); s.Job != nil || s.Server == nil {
		t.Errorf("%+v %+v", s.Job, s.Server)
	}
	close(w.gate)
	w.play(b, missing)
}

func TestCancelWhileJoiningKeepsTheServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	w.o.JoinWait = time.Minute
	b := w.open()
	launch(t, b, have)
	s := until(t, b, "last step", func(s contract.State) bool { return s.Job != nil && s.Job.Step == contract.StepGame })
	if s.Server == nil {
		t.Error("the connect command should be there while the game opens")
	}
	b.Cancel()
	time.Sleep(50 * time.Millisecond)
	if s := b.State(); s.Server == nil || !b.at.server.Status().Running {
		t.Error("the server stopped")
	}
}

func TestCancelAndStopAtAnyMoment(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	for i := range 12 {
		launch(t, b, have)
		time.Sleep(time.Duration(i*i) * time.Millisecond)
		if i%2 == 0 {
			b.Stop()
		} else {
			b.Cancel()
		}
		s := b.State()
		if s.Job != nil || i%2 == 0 && s.Server != nil {
			t.Fatalf("%d: %+v %+v", i, s.Job, s.Server)
		}
	}
	b.Stop()
	w.play(b, have)
	time.Sleep(100 * time.Millisecond)
	if !b.at.server.Status().Running {
		t.Error("the new server was stopped")
	}
	b.Stop()
	until(t, b, "really stopped", func(contract.State) bool { return !b.InUse() })
	if b.at.server.Status().Running {
		t.Error("still running")
	}
}

func TestJoining(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	w.o.JoinWait = time.Minute
	b := w.open()
	launch(t, b, have)
	until(t, b, "last step", func(s contract.State) bool { return s.Job != nil && s.Job.Step == contract.StepGame })
	w.rcon(b, "stub players 1 1")
	until(t, b, "joined", on(have))
	if s := b.State(); w.opens() != 1 || "connect "+w.opened[0] != s.Server.Connect {
		t.Errorf("opened %v", w.opened)
	}
	w.play(b, missing)
	if w.opens() != 1 {
		t.Error("the game was opened again although the player came along")
	}
	w.play(b, missing)
	if w.opens() != 2 {
		t.Error("Rejoin should open the game")
	}
}

func TestGameDoesNotOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	w.o.OpenGame = func(string) error { return errors.New("no Steam") }
	b := w.open()
	launch(t, b, have)
	if s := until(t, b, "failure", failed); s.Server == nil || !strings.Contains(s.Job.Detail, "connect") {
		t.Errorf("%+v %+v", s.Server, s.Job)
	}
}

func TestSettingsWhileRunning(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	w.play(b, have)
	sent := func() string { return w.rcon(b, "stub said") }
	want := settings.Recommended()
	want.Gravity = 500
	if err := b.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	until(t, b, "applied", func(contract.State) bool { return strings.Contains(sent(), "localsurf_apply") })
	if cfg, _ := os.ReadFile(filepath.Join(w.server, "cstrike", "cfg", "surf_launcher.cfg")); !strings.Contains(string(cfg), "sv_gravity 500") {
		t.Errorf("%s", cfg)
	}
	if strings.Contains(sent(), "sv_maxvelocity") {
		t.Error("the map's own max velocity was replaced without a reason")
	}
	want.MaxVelocity = 5000
	b.SaveSettings(want)
	until(t, b, "velocity", func(contract.State) bool { return strings.Contains(sent(), "sv_maxvelocity 5000") })
	want.MaxVelocity = 3500
	b.SaveSettings(want)
	until(t, b, "velocity back", func(contract.State) bool { return strings.Contains(sent(), "sv_maxvelocity 3500") })
	want.MaxVelocity = 6000
	b.SaveSettings(want)
	until(t, b, "velocity", func(contract.State) bool { return strings.Contains(sent(), "sv_maxvelocity 6000") })
	w.play(b, missing)
	if n := strings.Count(sent(), "sv_maxvelocity 6000"); n != 2 {
		t.Errorf("after a map change the timer sets the old one again, so it must be sent again: %d", n)
	}
}

func TestServerIsUpdatedToMatchTheGame(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	write(t, filepath.Join(w.server, "cstrike", "steam.inf"), []byte("PatchVersion=1\n"))
	b := w.open()
	w.play(b, have)
	if v := setup.ServerVersion(w.server); v != "9540945" {
		t.Error(v)
	}
	runs := func() int {
		x, _ := os.ReadFile(filepath.Join(w.server, "steamcmd", "runs.txt"))
		return strings.Count(string(x), "\n")
	}
	write(t, filepath.Join(w.game, "cstrike", "steam.inf"), []byte("PatchVersion=9999999\n"))
	before := runs()
	w.play(b, missing)
	w.play(b, have)
	if n := runs() - before; n != 1 {
		t.Errorf("SteamCMD ran %d times", n)
	}
}

func TestPluginUpdateAndUndo(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	next := *w.pack
	next.Manifest.Version = "v2"
	next.Files = map[string][]byte{"addons/sourcemod/plugins/localsurf.smx": []byte("2")}
	w.o.Pack = &next
	b := w.open()
	plugin := func() string {
		x, _ := os.ReadFile(filepath.Join(w.server, "cstrike", "addons", "sourcemod", "plugins", "localsurf.smx"))
		return string(x)
	}
	if s := b.State(); len(s.Updates.Available) != 1 || s.Updates.CanUndo || !s.Setup.Done {
		t.Fatalf("%+v", s.Updates)
	}
	w.play(b, have)
	refused(t, b.UpdatePlugins())
	b.Stop()
	if err := b.UpdatePlugins(); err != nil {
		t.Fatal(err)
	}
	if s := b.State(); plugin() != "2" || len(s.Updates.Available) != 0 || !s.Updates.CanUndo || s.Updates.Busy {
		t.Errorf("%s %+v", plugin(), s.Updates)
	}
	if err := b.UndoPlugins(); err != nil {
		t.Fatal(err)
	}
	if s := b.State(); plugin() != "1" || len(s.Updates.Available) != 1 || s.Updates.CanUndo {
		t.Errorf("%s %+v", plugin(), s.Updates)
	}
}

func TestSetupFailsAndContinuesAfterARestart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	good := w.pack.Manifest.Install[0].SHA256
	w.pack.Manifest.Install[0].SHA256 = "wrong"
	write(t, filepath.Join(w.o.Dir, "folders.json"), []byte(`{"game":`+quote(w.game)+`,"server":`+quote(w.server)+`}`))
	b := w.open()
	if err := b.Install(w.game, w.server); err != nil {
		t.Fatal(err)
	}
	if s := until(t, b, "failed", func(s contract.State) bool { return s.Setup.Error != "" }); s.Setup.Done || s.Setup.Installing {
		t.Errorf("%+v", s.Setup)
	}
	b.Close()
	w.pack.Manifest.Install[0].SHA256 = good
	b = w.open()
	if s := b.State(); s.Setup.Done || s.Setup.ServerDir != w.server {
		t.Errorf("%+v", s.Setup)
	}
	if err := b.Install(w.game, w.server); err != nil {
		t.Fatal(err)
	}
	until(t, b, "done", func(s contract.State) bool { return s.Setup.Done })
	b.Close()
	if s := w.open().State(); !s.Setup.Done || s.Installed[have] == 0 {
		t.Errorf("not remembered: %+v", s.Setup)
	}
}

func TestInUse(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	if b.InUse() {
		t.Error("nothing is going on")
	}
	_, stop := b.Subscribe()
	if !b.InUse() {
		t.Error("a page is open")
	}
	stop()
	launch(t, b, have)
	if !b.InUse() {
		t.Error("launching")
	}
	until(t, b, "running", on(have))
	if !b.InUse() {
		t.Error("the server runs")
	}
}

func TestDiagnosticsHidesThePassword(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	w.play(b, have)
	d, err := b.Diagnostics()
	folder := w.server
	if home, err := os.UserHomeDir(); err == nil { // the temporary folder is inside the home folder on Windows
		folder = strings.ReplaceAll(folder, home, "~")
	}
	if err != nil || !strings.Contains(d, "+rcon_password (hidden)") || !strings.Contains(d, folder) {
		t.Errorf("%v\n%s", err, d)
	}
}

func TestWorldRecordIsLookedForAfterALaunch(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	w.play(b, have)
	s := until(t, b, "an answer", func(s contract.State) bool { return s.Records[have].Problem != "" })
	if s.Records[have].Problem != records.NoZones || s.Records["surf_gone"].Time != 45885 || w.asked.Load() != 0 {
		t.Errorf("%+v, asked %d times", s.Records, w.asked.Load())
	}

	db, err := sql.Open("sqlite", zones.File(w.server)+"?_pragma=busy_timeout(5000)") // the app is reading it too
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, typ := range []int{zones.Start, zones.End} {
		if _, err := db.Exec("INSERT INTO mapzones (map, type) VALUES (?, ?)", have, typ); err != nil {
			t.Fatal(err)
		}
	}
	off := settings.Recommended()
	off.WorldRecords = false
	if err := b.SaveSettings(off); err != nil {
		t.Fatal(err)
	}
	w.play(b, have)
	if n := w.asked.Load(); n != 0 {
		t.Errorf("asked %d times while it is off", n)
	}
	if err := b.SaveSettings(settings.Recommended()); err != nil {
		t.Fatal(err)
	}
	until(t, b, "another answer", func(s contract.State) bool { return s.Records[have].Problem == records.None })
}

func TestAnalyticsIsSwitchedInGame(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	w.play(b, have)
	note := filepath.Join(w.server, "cstrike", "addons", "sourcemod", "data", "localsurf", "runs.txt")
	write(t, note, []byte("0"))
	until(t, b, "off", func(s contract.State) bool { return !s.Settings.SaveRuns })
	write(t, note, []byte("1"))
	until(t, b, "on", func(s contract.State) bool { return s.Settings.SaveRuns })

	write(t, note, []byte("0"))
	config := filepath.Join(w.server, "cstrike", "cfg", "surf_launcher.cfg")
	until(t, b, "off in the server's settings", func(contract.State) bool {
		c, _ := os.ReadFile(config)
		return strings.Contains(string(c), "localsurf_runs 0")
	})
	write(t, note, []byte("1"))
	until(t, b, "on again", func(s contract.State) bool { return s.Settings.SaveRuns })

	if err := b.Stop(); err != nil {
		t.Fatal(err)
	}
	until(t, b, "a stop", func(s contract.State) bool { return s.Server == nil && !b.InUse() })
	write(t, note, []byte("0"))
	s := settings.Recommended()
	s.Gravity = 700
	if err := b.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if s := b.State().Settings; s.SaveRuns || s.Gravity != 700 {
		t.Errorf("%+v", s)
	}

	write(t, note, []byte("0"))
	if err := b.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	b.look()
	if !b.State().Settings.SaveRuns {
		t.Error("the page's choice was undone")
	}
}

func TestOldRunsGo(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	dir := filepath.Join(w.server, "cstrike", "addons", "sourcemod", "data", "localsurf", "runs", have)
	for i := range 30 {
		write(t, filepath.Join(dir, fmt.Sprintf("%d_0_0_%d.replay", 1000+i, 9000-i)), nil)
	}
	w.play(w.open(), have)
	for range 500 {
		if l, _ := filepath.Glob(filepath.Join(dir, "*")); len(l) == 20 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("they are all still there")
}

func TestImportedMaps(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	if n, err := b.ImportMap(w.own); n != "surf_own" || err != nil {
		t.Fatal(n, err)
	}
	if _, err := os.Stat(w.own); err != nil {
		t.Error("the user's own file should stay: ", err)
	}

	w.play(b, "surf_own")
	list := b.State().List
	db, err := sql.Open("sqlite", zones.File(w.server)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, kind := range []int{zones.Start, zones.End} {
		if _, err := db.Exec("INSERT INTO mapzones (map, type) VALUES ('surf_own', ?)", kind); err != nil {
			t.Fatal(err)
		}
	}
	until(t, b, "zones", func(s contract.State) bool { return s.List != list })
	if m, _ := w.o.Catalog.ByName("surf_own"); !m.Zones {
		t.Errorf("%+v", m)
	}
	b.Close()

	w.o.Catalog = catalog.New(nil)
	b = w.open()
	if m, ok := w.o.Catalog.ByName("surf_own"); !ok || !m.Zones || b.State().Installed["surf_own"] != m.Size {
		t.Errorf("%+v %v", m, b.State().Installed)
	}
	for _, f := range []string{filepath.Join(w.server, "cstrike", "maps"), filepath.Join(w.game, "cstrike", "download", "maps")} {
		if err := os.Remove(filepath.Join(f, "surf_own.bsp")); err != nil {
			t.Fatal(err)
		}
	}
	launch(t, b, "surf_own")
	if s := until(t, b, "failed", failed); !strings.Contains(s.Job.Detail, "import it again") {
		t.Errorf("%+v", s.Job)
	}
	b.Dismiss()
	if err := b.RemoveMap("surf_own"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ImportMap(w.own); err != nil {
		t.Error("after removing it, it can come back: ", err)
	}
}

func TestAnalyticsReadsTheSavedRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	db, err := sql.Open("sqlite", zones.File(w.server)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, z := range []struct{ kind, track, data, x int }{{zones.Start, 0, 0, -100}, {zones.Stage, 0, 2, 1000}, {zones.End, 0, 0, 2000}, {zones.Start, 1, 0, 0}, {zones.End, 1, 0, 500}} {
		if _, err := db.Exec("INSERT INTO mapzones (map, type, track, data, corner1_x, corner1_y, corner1_z, corner2_x, corner2_y, corner2_z) VALUES (?, ?, ?, ?, ?, -100, 0, ?, 100, 100)", have, z.kind, z.track, z.data, z.x, z.x+100); err != nil {
			t.Fatal(err)
		}
	}
	data := filepath.Join(w.server, "cstrike", "addons", "sourcemod", "data")
	save := func(file, name string, track int, speeds ...float32) {
		r := replay.Replay{Map: name, Track: track, Tickrate: 100, When: time.Unix(1700000000, 0)}
		for x := float32(0); x < 2000; x += speeds[min(len(speeds)-1, int(x/1000))] / 100 {
			r.Frames = append(r.Frames, replay.Frame{Pos: [3]float32{x, 0, 0}})
		}
		r.Seconds = float32(len(r.Frames)-1) / 100
		var out bytes.Buffer
		if err := r.Write(&out); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(data, file), out.Bytes())
	}
	runs := "localsurf/runs/" + have + "/"
	save(runs+"1700000100_0_0_3000.replay", have, 0, 1000, 500)
	save(runs+"1700000200_1_0_200.replay", have, 1, 9000)
	save("replaybot/0/"+have+".replay", have, 0, 500, 1000)
	save("replaybot/0/"+have+"_s2.replay", "surf_other_map_s2", 0, 9000)
	write(t, filepath.Join(data, runs+"1700000300_0_0_10.replay"), []byte("damaged"))
	save("localsurf/wr/"+have+"-66.replay", have, 0, 3000)
	write(t, filepath.Join(data, "localsurf/wr", have+".json"), []byte(`{"time":700,"player":"Somebody"}`))

	a, err := b.Analyze(have)
	if err != nil || len(a.Sections) != 2 || !a.Stages || !a.Compared || a.PB < 2900 || a.PB > 3000 || a.Gain < 700 || a.Gain > 1000 {
		t.Fatalf("%+v %v", a, err)
	}
	if a.Sections[0].WR == nil {
		t.Error("the WR is missing")
	}
	off := settings.Recommended()
	off.WorldRecords = false
	if err := b.SaveSettings(off); err != nil {
		t.Fatal(err)
	}
	if a, _ := b.Analyze(have); a.Sections[0].WR != nil {
		t.Error("the WR is turned off")
	}
	if a, err := b.Analyze(missing); err != nil || a.Sections == nil || len(a.Sections) != 0 {
		t.Errorf("no zones: %+v %v", a, err)
	}
}

func TestNewRunsShowUntilAnalyticsAreOpened(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	if n := b.State().NewRuns; n == nil || len(n) != 0 {
		t.Errorf("%v", n)
	}
	w.play(b, have)
	save := func(name string) {
		write(t, filepath.Join(w.server, "cstrike", "addons", "sourcemod", "data", "localsurf", "runs", have, name), nil)
	}
	save("1700000100_1_0_5000.replay")
	save("1700000000_0_2_5000.replay")
	is := func(want ...string) func(contract.State) bool {
		return func(s contract.State) bool { return slices.Equal(s.NewRuns, want) }
	}
	until(t, b, "a new stage", is(have))
	if err := b.Seen(have); err != nil || !is()(b.State()) {
		t.Errorf("%v %v", b.State().NewRuns, err)
	}
	save("1700000200_0_0_9000.replay")
	until(t, b, "a new run", is(have))
	b.Close()
	b = w.open()
	if !is(have)(b.State()) || b.Seen(have) != nil {
		t.Errorf("%v", b.State().NewRuns)
	}
	b.Close()
	if n := w.open().State().NewRuns; len(n) != 0 {
		t.Errorf("%v", n)
	}
}

func TestMaxVelocityOfAnImportedMap(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	if _, err := b.ImportMap(w.own); err != nil {
		t.Fatal(err)
	}
	w.play(b, have)
	if err := b.SetProperties("surf_own", 3, 9000); err != nil {
		t.Fatal(err)
	}
	velocity := func(want string) {
		t.Helper()
		until(t, b, "max velocity "+want, func(contract.State) bool { return strings.Contains(w.rcon(b, "stub said"), "sv_maxvelocity "+want) })
	}
	w.play(b, "surf_own")
	velocity("9000")
	if err := b.SetProperties("surf_own", 3, 12000); err != nil {
		t.Fatal(err)
	}
	velocity("12000")
}

func gone(t *testing.T, b *Backend) contract.State {
	t.Helper()
	select {
	case <-b.Gone():
	case <-time.After(30 * time.Second):
		t.Fatal("uninstalling never finished")
	}
	return b.State()
}

func there(p string) bool { _, err := os.Stat(p); return err == nil }

func TestUninstall(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	b := w.open()
	launch(t, b, have)
	until(t, b, "running", on(have))
	inGame := filepath.Join(w.game, "cstrike", "download", "maps", have+".bsp")
	if !there(inGame) || !there(filepath.Join(w.o.Dir, "folders.json")) {
		t.Fatal("the game should have the map, and the app its own files")
	}
	if err := b.Uninstall(); err != nil {
		t.Fatal(err)
	}
	refused(t, b.Uninstall())
	if s := gone(t, b); !s.Removed || len(s.Left) != 0 || s.Server != nil || s.Job != nil {
		t.Errorf("%+v", s)
	}
	for _, p := range []string{w.server, inGame, filepath.Join(w.o.Dir, "folders.json"), filepath.Join(w.o.Dir, "library.json")} {
		if there(p) {
			t.Errorf("%s is still there", p)
		}
	}
	if !there(w.game) {
		t.Error("the game itself is not ours to remove")
	}
}

func TestUninstallLeavesWhatIsNotOurs(t *testing.T) {
	t.Parallel()
	w := newWorld(t).ready()
	os.Remove(filepath.Join(w.server, "surf-launcher.json"))
	b := w.open()
	if err := b.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if s := gone(t, b); !s.Removed || len(s.Left) != 1 || s.Left[0] != w.server || !there(filepath.Join(w.server, "cstrike")) {
		t.Errorf("left %v, folder there: %v", s.Left, there(w.server))
	}
}
