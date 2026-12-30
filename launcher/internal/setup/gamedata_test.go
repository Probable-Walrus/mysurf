package setup

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"surflauncher/internal/serverpack"
)

func dataFile(move, trace, other string) string {
	return `"Games"
{
	"#default"
	{
		"Signatures"
		{
			"CreateInterface" { "library" "server" "windows" "@CreateInterface" }
			"Move" { "library" "server" "windows" "` + move + `" "linux" "\x01\x02" }
		}
		"Offsets" { "OS" { "windows" "1" } }
	}
	"cstrike"
	{
		"Signatures"
		{
			"Trace"
			{
				"library"	"engine"
				"windows"	"` + trace + `"
			}
		}
	}
	"csgo"
	{
		"Signatures" { "Move" { "library" "server" "windows" "` + other + `" } }
	}
}
`
}

const (
	moveNow  = `\x55\x8B\xEC\x2A\x10\x20`
	traceNow = `\x40\x41\x42\x43`
	moveOld  = `\x55\x8B\xEC\x2A\x99\x98`
	csgo     = `\xAA\xBB\xCC\xDD` // in no library here: another game's patterns are not ours to judge
)

type dataWorld struct {
	*Installer
	dir    string
	served string
	asked  int
}

func newDataWorld(t *testing.T, installed string) *dataWorld {
	w := &dataWorld{dir: t.TempDir()}
	web := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.asked++
		if w.served == "" {
			http.NotFound(rw, r)
			return
		}
		rw.Write([]byte(w.served))
	}))
	t.Cleanup(web.Close)
	const name = gamedataDir + "fix.games.txt"
	pack := &serverpack.Pack{Files: map[string][]byte{name: []byte(dataFile(moveOld, traceNow, csgo))}}
	pack.Manifest.Bundled = []serverpack.Source{{Name: "Fix: game data", Use: "data", Path: name, Latest: []string{web.URL + "/fix.games.txt"}}}
	w.Installer = New(w.dir, pack)
	put := func(p string, b []byte) {
		t.Helper()
		if err := writeFile(filepath.Join(w.dir, filepath.FromSlash(p)), b); err != nil {
			t.Fatal(err)
		}
	}
	put("cstrike/bin/server.dll", append(bytes.Repeat([]byte{0x90}, 300), 0x55, 0x8B, 0xEC, 0x77, 0x10, 0x20, 0xC3))
	put("bin/engine.dll", []byte{0, 0, 0x40, 0x41, 0x42, 0x43, 0, 0})
	put("cstrike/"+name, []byte(installed))
	return w
}

func (w *dataWorld) file(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(w.path(gamedataDir + "fix.games.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDataThatFitsIsLeftAlone(t *testing.T) {
	good := dataFile(moveNow, traceNow, csgo)
	w := newDataWorld(t, good)
	if off := w.CheckData(context.Background()); len(off) != 0 || w.file(t) != good || w.asked != 0 {
		t.Errorf("off %v, asked the authors %d times, file changed: %v", off, w.asked, w.file(t) != good)
	}
}

func TestDataThatNoLongerFitsIsFetched(t *testing.T) {
	w := newDataWorld(t, dataFile(moveOld, traceNow, csgo))
	w.served = dataFile(moveNow, traceNow, csgo)
	if off := w.CheckData(context.Background()); len(off) != 0 || w.file(t) != w.served {
		t.Errorf("off %v, took the authors' file: %v", off, w.file(t) == w.served)
	}
	w = newDataWorld(t, dataFile(moveOld, traceNow, csgo))
	if off := w.CheckData(context.Background()); !reflect.DeepEqual(off, []string{"Fix"}) {
		t.Errorf("off %v", off)
	}
	w.served = dataFile(moveNow, traceNow, csgo)
	if off := w.CheckData(context.Background()); len(off) != 0 || w.file(t) != w.served {
		t.Errorf("at a later start: off %v, took the authors' file: %v", off, w.file(t) == w.served)
	}
}

func TestWhatTheAuthorsPublishMustFitAndBeComplete(t *testing.T) {
	old := dataFile(moveOld, traceNow, csgo)
	for what, served := range map[string]string{
		"doesn't fit either":        dataFile(`\x55\x8B\xEC\x2A\x11\x11`, traceNow, csgo),
		"has lost an entry":         strings.Replace(dataFile(moveNow, traceNow, csgo), `"Offsets" { "OS" { "windows" "1" } }`, "", 1),
		"is not text":               "\"Games\"\x00{}",
		"is a page, not a file":     "<html><body>Not here</body></html>",
		"is far too long":           dataFile(moveNow, traceNow, csgo) + strings.Repeat("// more\n", dataLimit/8+1),
		"fits two places":           dataFile(`\x90\x90\x2A`, traceNow, csgo),
		"only fits for other games": dataFile(moveOld, traceNow, moveNow),
	} {
		w := newDataWorld(t, old)
		w.served = served
		if off := w.CheckData(context.Background()); !reflect.DeepEqual(off, []string{"Fix"}) || w.file(t) != old {
			t.Errorf("a file that %s: off %v, file changed: %v", what, off, w.file(t) != old)
		}
	}
}

func TestAPatternThatFitsTwoPlacesIsTakenOut(t *testing.T) {
	twice := `\x90\x90\x90\x2A\x90`
	w := newDataWorld(t, dataFile(twice, traceNow, csgo))
	if off := w.CheckData(context.Background()); !reflect.DeepEqual(off, []string{"Fix"}) {
		t.Errorf("off %v", off)
	}
	now := w.file(t)
	if strings.Contains(now, twice+`" "linux"`) || !strings.Contains(now, notFound+`" "linux" "\x01\x02"`) || !strings.Contains(now, traceNow) || !strings.Contains(now, csgo) {
		t.Errorf("only that one pattern should be replaced:\n%s", now)
	}
	lib := func(name string) []byte {
		b, _ := os.ReadFile(filepath.Join(w.dir, filepath.FromSlash(libraries[name])))
		return b
	}
	if bad := misfits([]byte(now), lib); len(bad) != 1 || bad[0].name != "Move" || places(lib("server"), bad[0]) != 0 {
		t.Errorf("what was taken out should now fit nowhere: %+v", bad)
	}
}

func TestTheTimerIsNeverOff(t *testing.T) {
	w := newDataWorld(t, dataFile(moveOld, traceNow, csgo))
	w.pack.Manifest.Bundled[0].Optional = true
	if off := w.CheckData(context.Background()); len(off) != 0 {
		t.Errorf("off %v", off)
	}
}

func TestPatternsOfTheRealPack(t *testing.T) {
	pack, err := serverpack.Load()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for name, b := range pack.Files {
		if strings.HasPrefix(name, gamedataDir) {
			got[strings.TrimPrefix(name, gamedataDir)] = len(patterns(b))
		}
	}
	want := map[string]int{"shavit.games.txt": 8, "momsurffix2.games.txt": 5, "eventfix.games.txt": 3, "eventfix2.games.txt": 3, "rngfix.games.txt": 0}
	for name, n := range want {
		if got[name] != n {
			t.Errorf("%s: %d patterns read, want %d", name, got[name], n)
		}
	}
}
