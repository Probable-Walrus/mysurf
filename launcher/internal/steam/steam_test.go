package steam

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func vdfPath(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }

const game = "steamapps/common/Counter-Strike Source/"

var gameFiles = map[string]string{game + "cstrike/gameinfo.txt": "x", game + "cstrike_win64.exe": "x", "steamapps/appmanifest_240.acf": `"AppState" { "appid" "240" "installdir" "Counter-Strike Source" }`}

func TestFindGameOnAnotherDrive(t *testing.T) {
	steam, other, gone := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "unplugged")
	write(t, other, gameFiles)
	write(t, steam, map[string]string{"steamapps/libraryfolders.vdf": `
"libraryfolders"
{
	"contentstatsid"		"-123"
	"0" { "path" "` + vdfPath(steam) + `" "label" "" "apps" { "228980" "1" } }
	"1" { "path" "` + vdfPath(gone) + `" }
	"2"
	{
		"path"		"` + vdfPath(other) + `"
		"apps" { "240" "4669632334" }
	}
}`})
	got, ok := findIn([]string{steam})
	if want := filepath.Join(other, filepath.FromSlash(game)); !ok || got != want {
		t.Errorf("got %q %v, want %q", got, ok, want)
	}
}

func TestFindGameInTheMainLibrary(t *testing.T) {
	for name, vdf := range map[string]string{
		"no library file": "",
		"old format":      `"LibraryFolders" { "TimeNextStatsReport" "1" "1" "Z:\\Nowhere" }`,
		"damaged":         `"libraryfolders" { "0" { "path" "unfini`,
	} {
		steam := t.TempDir()
		write(t, steam, gameFiles)
		if vdf != "" {
			write(t, steam, map[string]string{"steamapps/libraryfolders.vdf": vdf})
		}
		if _, ok := findIn([]string{filepath.Join(steam, "wrong"), steam}); !ok {
			t.Errorf("%s: not found", name)
		}
	}
}

func TestFindGameOldLibraryFormat(t *testing.T) {
	steam, other := t.TempDir(), t.TempDir()
	write(t, other, gameFiles)
	write(t, steam, map[string]string{"steamapps/libraryfolders.vdf": `"LibraryFolders" { "1" "` + vdfPath(other) + `" }`})
	if _, ok := findIn([]string{steam}); !ok {
		t.Error("not found")
	}
}

func TestGameFolderWithAnotherName(t *testing.T) {
	steam := t.TempDir()
	write(t, steam, map[string]string{"steamapps/appmanifest_240.acf": `"AppState" { "installdir" "css" }`, "steamapps/common/css/cstrike/gameinfo.txt": "x", "steamapps/common/css/hl2.exe": "x"})
	if got, ok := findIn([]string{steam}); !ok || filepath.Base(got) != "css" {
		t.Errorf("%q %v", got, ok)
	}
}

func TestLeftoversAreNotAGame(t *testing.T) {
	manifestOnly, filesOnly := t.TempDir(), t.TempDir()
	write(t, manifestOnly, map[string]string{"steamapps/appmanifest_240.acf": gameFiles["steamapps/appmanifest_240.acf"]})
	write(t, filesOnly, map[string]string{game + "cstrike/maps/surf_a.bsp": "x"})
	if got, ok := findIn([]string{manifestOnly, filesOnly}); ok {
		t.Errorf("found %q", got)
	}
	if _, ok := findIn(nil); ok {
		t.Error("found a game without Steam")
	}
}

func TestManifestCannotPointElsewhere(t *testing.T) {
	steam := t.TempDir()
	write(t, steam, map[string]string{"steamapps/appmanifest_240.acf": `"AppState" { "installdir" "../../other" }`, "other/cstrike/gameinfo.txt": "x", "other/hl2.exe": "x"})
	if got, ok := findIn([]string{steam}); ok {
		t.Errorf("found %q", got)
	}
}

func TestCheckGame(t *testing.T) {
	root := t.TempDir()
	write(t, root, gameFiles)
	write(t, root, map[string]string{"srv/cstrike/gameinfo.txt": "x", "srv/srcds.exe": "x", "empty/readme.txt": "x"})
	good := filepath.Join(root, filepath.FromSlash(game))
	for _, p := range []string{good, good + string(filepath.Separator), `"` + good + `"`, "  " + good + " ", filepath.Join(good, "cstrike"), filepath.Join(good, "cstrike_win64.exe")} {
		if got, ok := CheckGame(p); !ok || got != good {
			t.Errorf("%q: got %q %v", p, got, ok)
		}
	}
	for _, p := range []string{"", "  ", root, filepath.Join(root, "srv"), filepath.Join(root, "empty"), filepath.Join(root, "missing"), "cstrike"} {
		if got, ok := CheckGame(p); ok {
			t.Errorf("%q should be refused, got %q", p, got)
		}
	}
}

func TestRealCase(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"Program Files (x86)/Steam/x": ""})
	want := filepath.Join(root, "Program Files (x86)", "Steam", "gone")
	if got := realCase(filepath.Join(root, "program files (x86)", "steam", "gone")); got != want && os.PathSeparator == '/' {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := realCase(want); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
