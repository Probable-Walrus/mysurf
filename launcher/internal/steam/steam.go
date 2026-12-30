package steam

import (
	"os"
	"path/filepath"
	"strings"

	"surflauncher/internal/vdf"
)

const cssApp = "240"

func FindGame() (string, bool) { return findIn(steamFolders()) }

func findIn(steams []string) (string, bool) {
	for _, s := range steams {
		for _, lib := range libraries(s) {
			b, err := os.ReadFile(filepath.Join(lib, "steamapps", "appmanifest_"+cssApp+".acf"))
			if err != nil {
				continue
			}
			dir := vdf.Parse(string(b)).Child("AppState").Text("installdir")
			if dir == "" || dir == "." || dir == ".." || strings.ContainsAny(dir, `/\:`) {
				continue
			}
			if p, ok := CheckGame(filepath.Join(lib, "steamapps", "common", dir)); ok {
				return p, true
			}
		}
	}
	return "", false
}

func libraries(steam string) []string {
	out := []string{steam}
	b, err := os.ReadFile(filepath.Join(steam, "steamapps", "libraryfolders.vdf"))
	if err != nil {
		return out
	}
	for _, k := range vdf.Parse(string(b)).Child("libraryfolders").All() {
		p := k.Text("path")
		if p == "" {
			p = k.Value // before 2021: "1" "D:\\SteamLibrary"
		}
		if filepath.IsAbs(p) {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

// CheckGame says whether path is the game, and returns it tidied. It also accepts what people paste by mistake:
// quotes around the path, the cstrike folder inside the game, or the game's .exe. A dedicated server is not the game.
func CheckGame(path string) (string, bool) {
	path = strings.TrimSpace(strings.Trim(strings.TrimSpace(path), `"`))
	if !filepath.IsAbs(path) {
		return "", false
	}
	path = filepath.Clean(path)
	if b := filepath.Base(path); strings.EqualFold(b, "cstrike") || strings.EqualFold(filepath.Ext(b), ".exe") {
		path = filepath.Dir(path)
	}
	if !isFile(path, "cstrike", "gameinfo.txt") || isFile(path, "srcds.exe") {
		return "", false
	}
	for _, exe := range []string{"cstrike_win64.exe", "cstrike.exe", "hl2.exe"} {
		if isFile(path, exe) {
			return realCase(path), true
		}
	}
	return "", false
}

// realCase writes a path the way Explorer shows it. Steam keeps its own in small letters.
func realCase(path string) string {
	vol := filepath.VolumeName(path)
	out := strings.ToUpper(vol) + string(filepath.Separator)
	if len(vol) > 2 {
		out = vol + string(filepath.Separator)
	}
	for _, part := range strings.Split(strings.Trim(path[len(vol):], string(filepath.Separator)), string(filepath.Separator)) {
		name := part
		entries, _ := os.ReadDir(out)
		for _, e := range entries {
			if e.Name() == part {
				name = part
				break
			}
			if strings.EqualFold(e.Name(), part) {
				name = e.Name()
			}
		}
		out = filepath.Join(out, name)
	}
	return out
}

func isFile(parts ...string) bool {
	st, err := os.Stat(filepath.Join(parts...))
	return err == nil && st.Mode().IsRegular()
}
