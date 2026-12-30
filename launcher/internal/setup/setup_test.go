package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"surflauncher/internal/catalog"
	"surflauncher/internal/serverpack"
	"surflauncher/internal/settings"
	"surflauncher/internal/testkit"
	"surflauncher/internal/zones"
)

func TestMain(m *testing.M) {
	testkit.MaybeSteamCMD()
	os.Exit(m.Run())
}

func zipOf(files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, _ := z.Create(n)
		w.Write([]byte(s))
	}
	z.Close()
	return b.Bytes()
}

type world struct {
	dir      string
	pack     *serverpack.Pack
	platform []byte
	hits     int
	web      *httptest.Server
}

func newWorld(t *testing.T) *world {
	w := &world{dir: filepath.Join(t.TempDir(), "Surf Server")}
	w.platform = zipOf(map[string]string{"addons/metamod.vdf": "mm", "addons/sourcemod/bin/sourcemod.dll": "sm 1", "addons/sourcemod/configs/core.cfg": "core 1",
		"addons/sourcemod/plugins/antiflood.smx": "x", "cfg/sourcemod/sourcemod.cfg": "cfg"})
	w.web = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { w.hits++; rw.Write(w.platform) }))
	t.Cleanup(w.web.Close)
	w.pack = &serverpack.Pack{Files: map[string][]byte{"addons/sourcemod/plugins/localsurf.smx": []byte("ls 1"), "cfg/surf_launcher_base.cfg": []byte("base"),
		"addons/tickrate_x86-32.dll": []byte("t"), "addons/tickrate_x86-32.vdf": []byte("tv")}}
	w.version(t, "v1")
	testkit.InstallSteamCMD(t, filepath.Join(w.dir, "steamcmd"))
	return w
}

func (w *world) version(t *testing.T, v string) {
	h := sha256.Sum256(w.platform)
	w.pack.Manifest = serverpack.Manifest{Version: v, Install: []serverpack.Source{{Name: "SourceMod", URL: w.web.URL + "/sm.zip", SHA256: hex.EncodeToString(h[:])}}}
}

func (w *world) installer() *Installer {
	i := New(w.dir, w.pack)
	i.retryWait, i.watch = time.Millisecond, 5*time.Millisecond
	i.steamcmdURL = "http://127.0.0.1:1/" // never Valve's: a test must not fetch the real installer, whatever goes wrong
	return i
}

func (w *world) install(t *testing.T) {
	t.Helper()
	if err := w.installer().Install(context.Background(), maps, settings.Recommended(), nil); err != nil {
		t.Fatal(err)
	}
}

func (w *world) read(name string) string {
	b, err := os.ReadFile(filepath.Join(w.dir, "cstrike", filepath.FromSlash(name)))
	if err != nil {
		return "(missing)"
	}
	return string(b)
}

func (w *world) put(t *testing.T, name, text string) {
	t.Helper()
	p := filepath.Join(w.dir, "cstrike", filepath.FromSlash(name))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *world) runs() int {
	b, _ := os.ReadFile(filepath.Join(w.dir, "steamcmd", "runs.txt"))
	return strings.Count(string(b), "\n")
}

var maps = []catalog.Map{{Name: "surf_004_fix", Tier: 2}, {Name: "surf_apollo", Tier: 1, MaxVelocity: 10000}}

func TestInstall(t *testing.T) {
	w := newWorld(t)
	i := w.installer()
	if i.Done() {
		t.Error("done before it began")
	}
	last := make([]float64, len(PartNames))
	err := i.Install(context.Background(), maps, settings.Recommended(), func(part int, p float64) {
		if p < last[part] || p > 1 {
			t.Errorf("part %d went from %v to %v", part, last[part], p)
		}
		last[part] = p
	})
	if err != nil {
		t.Fatal(err)
	}
	if !i.Done() || !reflect.DeepEqual(last, []float64{1, 1, 1}) {
		t.Errorf("done %v, progress %v", i.Done(), last)
	}
	for n, want := range map[string]string{"addons/sourcemod/bin/sourcemod.dll": "sm 1", "addons/sourcemod/plugins/localsurf.smx": "ls 1", "cfg/surf_launcher_base.cfg": "base",
		"addons/sourcemod/plugins/antiflood.smx": "(missing)", "addons/tickrate_x86-32.vdf": "(missing)", "addons/tickrate_x86-32.dll": "t"} {
		if got := w.read(n); got != want {
			t.Errorf("%s: %q, want %q", n, got, want)
		}
	}
	if !strings.Contains(w.read("cfg/surf_launcher.cfg"), "localsurf_bhop_limit 4") {
		t.Error("settings were not written")
	}
	if best, err := zones.Best(zones.File(w.dir)); err != nil || len(best) != 0 {
		t.Error("no zone database:", err)
	}
	if w.runs() != 1 {
		t.Errorf("SteamCMD ran %d times. It should be waited for while it updates itself", w.runs())
	}
	if v := ServerVersion(w.dir); v != "9540945" {
		t.Errorf("version %q", v)
	}
}

func TestSecondRunChangesNothingAndRepairs(t *testing.T) {
	w := newWorld(t)
	w.install(t)
	runs, hits := w.runs(), w.hits
	info := func() time.Time {
		f, _ := os.Stat(filepath.Join(w.dir, "cstrike", "addons", "metamod.vdf"))
		return f.ModTime()
	}
	before := info()
	w.install(t)
	if w.runs() != runs || w.hits != hits || info() != before {
		t.Error("the second run did things again")
	}
	os.Remove(filepath.Join(w.dir, "cstrike", "addons", "metamod.vdf"))
	if w.installer().Done() {
		t.Error("a missing file was not noticed")
	}
	w.install(t)
	if w.read("addons/metamod.vdf") != "mm" {
		t.Error("the missing file was not put back")
	}
}

func TestResumeAfterFailure(t *testing.T) {
	w := newWorld(t)
	good := w.platform
	w.platform = []byte("damaged")
	err := w.installer().Install(context.Background(), maps, settings.Recommended(), nil)
	var p *Problem
	if !errors.As(err, &p) || !strings.Contains(err.Error(), "SourceMod") {
		t.Fatalf("got %v", err)
	}
	if w.installer().Done() || w.read("addons/metamod.vdf") != "(missing)" {
		t.Error("a damaged download was used")
	}
	runs := w.runs()
	w.platform = good
	w.install(t)
	if w.runs() != runs {
		t.Error("the server was downloaded again")
	}
}

func TestSteamCMDFails(t *testing.T) {
	w := newWorld(t)
	os.WriteFile(filepath.Join(w.dir, "steamcmd", "fail"), nil, 0o644)
	err := w.installer().Install(context.Background(), maps, settings.Recommended(), nil)
	var p *Problem
	if !errors.As(err, &p) || !strings.Contains(err.Error(), "No subscription") || strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(SteamCMDLog(w.dir)); !strings.Contains(string(b), "No subscription") {
		t.Errorf("SteamCMD's output was not kept: %q", b)
	}
}

func TestCancel(t *testing.T) {
	w := newWorld(t)
	os.WriteFile(filepath.Join(w.dir, "steamcmd", "hang"), nil, 0o644)
	os.WriteFile(filepath.Join(w.dir, "steamcmd", "updated"), nil, 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := w.installer().Install(ctx, maps, settings.Recommended(), func(part int, p float64) {
		if p >= 0.5 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestDownloadsSteamCMD(t *testing.T) {
	w := newWorld(t)
	exe, err := os.ReadFile(filepath.Join(w.dir, "steamcmd", steamcmdName))
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(w.dir, "steamcmd"))
	web := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Write(zipOf(map[string]string{steamcmdName: string(exe)}))
	}))
	defer web.Close()
	i := w.installer()
	i.steamcmdURL = web.URL + "/steamcmd.zip"
	if err := i.Install(context.Background(), maps, settings.Recommended(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateAndUndo(t *testing.T) {
	w := newWorld(t)
	w.install(t)
	w.put(t, "addons/sourcemod/configs/core.cfg", "my core")
	w.put(t, "addons/sourcemod/data/sqlite/other.sq3", "times")
	if w.installer().CanUndo() {
		t.Error("nothing to undo yet")
	}

	w.platform = zipOf(map[string]string{"addons/metamod.vdf": "mm", "addons/sourcemod/bin/sourcemod.dll": "sm 2", "addons/sourcemod/configs/core.cfg": "core 2", "addons/sourcemod/new.txt": "new"})
	w.pack.Files["addons/sourcemod/plugins/localsurf.smx"] = []byte("ls 2")
	delete(w.pack.Files, "cfg/surf_launcher_base.cfg")
	w.version(t, "v2")
	if i := w.installer(); !i.UpdateAvailable() || !i.Done() {
		t.Error("an older pack still works, with an update available")
	}
	w.install(t)
	check := func(when string, want map[string]string) {
		t.Helper()
		for n, s := range want {
			if got := w.read(n); got != s {
				t.Errorf("%s, %s: %q, want %q", when, n, got, s)
			}
		}
	}
	mine := "my core"
	check("updated", map[string]string{"addons/sourcemod/bin/sourcemod.dll": "sm 2", "addons/sourcemod/plugins/localsurf.smx": "ls 2", "addons/sourcemod/new.txt": "new",
		"cfg/surf_launcher_base.cfg": "(missing)", "addons/sourcemod/configs/core.cfg": mine, "addons/sourcemod/data/sqlite/other.sq3": "times"})
	i := w.installer()
	if i.UpdateAvailable() || !i.CanUndo() {
		t.Error("after the update:", i.UpdateAvailable(), i.CanUndo())
	}
	if err := i.Undo(); err != nil {
		t.Fatal(err)
	}
	check("undone", map[string]string{"addons/sourcemod/bin/sourcemod.dll": "sm 1", "addons/sourcemod/plugins/localsurf.smx": "ls 1", "addons/sourcemod/new.txt": "(missing)",
		"cfg/surf_launcher_base.cfg": "base", "addons/sourcemod/configs/core.cfg": mine, "addons/sourcemod/data/sqlite/other.sq3": "times"})
	if i := w.installer(); !i.UpdateAvailable() || i.CanUndo() || !i.Done() {
		t.Error("after undo:", i.UpdateAvailable(), i.CanUndo(), i.Done())
	}
}

func TestUpdateKeepsWhatSourceModFetched(t *testing.T) {
	const own, timer = "addons/sourcemod/gamedata/sm-cstrike.games/game.css.txt", "addons/sourcemod/gamedata/shavit.games.txt"
	w := newWorld(t)
	w.platform = zipOf(map[string]string{"addons/sourcemod/bin/sourcemod.dll": "sm 1", own: "came with it"})
	w.pack.Files[timer] = []byte("timer 1")
	w.version(t, "v1")
	w.install(t)
	w.put(t, own, "fetched after the game changed")
	w.put(t, timer, "something else")

	w.pack.Files[timer] = []byte("timer 2")
	w.version(t, "v2")
	w.install(t)
	if got := w.read(own); got != "fetched after the game changed" {
		t.Errorf("SourceMod's own data: %q", got)
	}
	if got := w.read(timer); got != "timer 2" {
		t.Errorf("the timer's data comes with the pack and must be the new one: %q", got)
	}
	if err := w.installer().Undo(); err != nil {
		t.Fatal(err)
	}
	if got := w.read(own); got != "fetched after the game changed" {
		t.Errorf("after undo, SourceMod's own data: %q", got)
	}
}

func TestInstallKeepsFilesThatAreNotThePacks(t *testing.T) {
	w := newWorld(t)
	w.put(t, "cfg/server.cfg", "mine")
	w.put(t, "addons/sourcemod/configs/core.cfg", "mine")
	w.put(t, "addons/sourcemod/plugins/other.smx", "mine")
	w.install(t)
	for _, n := range []string{"cfg/server.cfg", "addons/sourcemod/configs/core.cfg", "addons/sourcemod/plugins/other.smx"} {
		if w.read(n) != "mine" {
			t.Errorf("%s was replaced", n)
		}
	}
}

func TestConfigure(t *testing.T) {
	w := newWorld(t)
	w.install(t)
	s := settings.Recommended()
	s.Tickrate, s.MaxVelocity = 100, 5000
	i := w.installer()
	if err := i.Configure(maps, s); err != nil {
		t.Fatal(err)
	}
	if w.read("addons/tickrate_x86-32.vdf") != "tv" {
		t.Error("the tickrate add-on is needed at 100")
	}
	if !i.Done() {
		t.Error("a different tickrate is not damage")
	}
	s.Tickrate = 66
	if err := i.Configure(maps, s); err != nil || w.read("addons/tickrate_x86-32.vdf") != "(missing)" {
		t.Error("the tickrate add-on should not load at 66", err)
	}
}

func TestCheckDir(t *testing.T) {
	game := t.TempDir()
	free := t.TempDir()
	existing := t.TempDir()
	os.WriteFile(filepath.Join(existing, serverExe), nil, 0o755)
	ours := newWorld(t)
	ours.install(t)
	file := filepath.Join(free, "file")
	os.WriteFile(file, nil, 0o644)
	for _, c := range []struct {
		path string
		ok   bool
	}{
		{free, false},
		{filepath.VolumeName(free) + string(filepath.Separator), false},
		{filepath.Join(free, "SurfServer"), true},
		{`"` + filepath.Join(free, "SurfServer") + `" `, true},
		{existing, false}, // someone else's server
		{ours.dir, true},
		{filepath.Join(game, "server"), false},
		{game, false},
		{filepath.Join(free, "Sürf"), false},
		{"SurfServer", false},
		{"", false},
		{file, false},
	} {
		if dir, err := CheckDir(c.path, game, ours.dir); (err == nil) != c.ok {
			t.Errorf("%q: %q %v", c.path, dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(free, "SurfServer")); err == nil {
		t.Error("checking left a folder behind")
	}
	if _, err := CheckDir(ours.dir, game, ""); err != nil {
		t.Error("a server this app set up is taken back when the app has forgotten it: ", err)
	}
	if filepath.Separator == '\\' {
		if _, err := CheckDir(`\\127.0.0.1\nowhere\SurfServer`, game, ""); err == nil {
			t.Error("a folder on another computer was accepted")
		}
	}
}

func TestInterruptedInstallIsOursAndContinues(t *testing.T) {
	w := newWorld(t)
	half := filepath.Join(w.dir, "steamcmd", "half")
	os.WriteFile(half, nil, 0o644)
	err := w.installer().Install(context.Background(), maps, settings.Recommended(), nil)
	if err == nil || !strings.Contains(err.Error(), "state is 0x202") {
		t.Fatalf("SteamCMD's reason is missing: %v", err)
	}
	if _, err := CheckDir(w.dir, "", w.dir); err != nil {
		t.Error("trying again in the same folder: ", err)
	}
	os.Remove(half)
	w.install(t)
	if !w.installer().Done() {
		t.Error("not finished")
	}
}

func TestServerInTheWrongPlaceIsMoved(t *testing.T) {
	w := newWorld(t)
	os.WriteFile(filepath.Join(w.dir, "steamcmd", "astray"), nil, 0o644)
	w.install(t)
	if i := w.installer(); !i.Done() || Locate(w.dir) != w.dir {
		t.Error("not where it belongs")
	}
}

func TestCheckDirNeedsOnlyAFolder(t *testing.T) {
	up := t.TempDir()
	if _, err := CheckDir(filepath.Join(up, "SurfServer"), "", ""); err != nil {
		t.Error(err)
	}
	if left, _ := os.ReadDir(up); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestStateFileCantReachOutsideTheServer(t *testing.T) {
	w := newWorld(t)
	w.install(t)
	precious := filepath.Join(filepath.Dir(w.dir), "precious.txt")
	os.WriteFile(precious, []byte("mine"), 0o644)
	planted := `{"pack":"v0","files":{"../../precious.txt":"x","addons/metamod.vdf":"y"},"undo":{"pack":"old","files":{"../../precious.txt":"x"}}}`
	os.WriteFile(filepath.Join(w.dir, stateFile), []byte(planted), 0o644)
	i := w.installer()
	if i.CanUndo() || i.Undo() == nil {
		t.Error("an undo from a state file that leads outside was offered or done")
	}
	w.install(t)
	if b, _ := os.ReadFile(precious); string(b) != "mine" {
		t.Errorf("a file outside the server folder was changed: %q", b)
	}
	if !w.installer().Done() || w.read("addons/metamod.vdf") != "mm" {
		t.Error("the server should simply have been set up again")
	}
}
