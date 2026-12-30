package testkit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func steamcmdName() string {
	if runtime.GOOS == "windows" {
		return "steamcmd.exe"
	}
	return "steamcmd.sh"
}

// InstallSteamCMD puts a pretend SteamCMD in dir. Like the real one it restarts itself once and only writes to its log.
// Files next to it change it: fail, astray (ignores the folder), half, hang.
func InstallSteamCMD(t testing.TB, dir string) {
	t.Helper()
	self, err := os.Executable()
	if err == nil {
		var b []byte
		if b, err = os.ReadFile(self); err == nil {
			os.MkdirAll(dir, 0o755)
			err = os.WriteFile(filepath.Join(dir, steamcmdName()), b, 0o755)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

func MaybeSteamCMD() {
	if !strings.EqualFold(filepath.Base(os.Args[0]), steamcmdName()) {
		return
	}
	self := filepath.Dir(os.Args[0])
	has := func(n string) bool { _, err := os.Stat(filepath.Join(self, n)); return err == nil }
	open := func(n string) *os.File {
		p := filepath.Join(self, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		f, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		return f
	}
	if os.Getenv("SURF_TEST_COPY") == "" {
		fmt.Fprintln(open("runs.txt"), strings.Join(os.Args[1:], " "))
		if !has("updated") {
			os.WriteFile(filepath.Join(self, "updated"), nil, 0o644)
			c := exec.Command(os.Args[0], os.Args[1:]...)
			c.Env = append(os.Environ(), "SURF_TEST_COPY=1")
			c.Start()
			os.Exit(0)
		}
	} else {
		time.Sleep(150 * time.Millisecond)
	}
	say := func(f string, a ...any) {
		fmt.Fprintf(open("logs/console_log.txt"), "[2026-12-11 21:04:05] "+f+"\n", a...)
	}
	say("Loading Steam API...")
	if has("fail") {
		say("ERROR! Failed to install app '232330' (No subscription)")
		os.Exit(8)
	}
	if !slices.Contains(os.Args, "+app_update") {
		os.Exit(0)
	}
	if !slices.Contains(os.Args, "+app_info_print") { // the real one does this about half the time
		say("ERROR! Failed to install app '232330' (Missing configuration)")
		os.Exit(8)
	}
	dir, recordIn := "", ""
	for i, a := range os.Args {
		if a == "+force_install_dir" {
			dir = os.Args[i+1]
			recordIn = dir
		}
	}
	if has("astray") { // it has ignored the folder on Windows
		lib := self
		dir = filepath.Join(lib, "steamapps", "common", "Counter-Strike Source Dedicated Server")
		recordIn = lib
	}
	record := func(flags int) {
		os.MkdirAll(filepath.Join(recordIn, "steamapps"), 0o755)
		os.WriteFile(filepath.Join(recordIn, "steamapps", "appmanifest_232330.acf"), fmt.Appendf(nil, `"AppState" { "appid" "232330" "StateFlags" "%d" }`, flags), 0o644)
	}
	files := func() {
		os.MkdirAll(filepath.Join(dir, "cstrike"), 0o755)
		if b, err := os.ReadFile(os.Args[0]); err == nil {
			os.WriteFile(filepath.Join(dir, exeName()), b, 0o755)
		}
		os.WriteFile(filepath.Join(dir, "cstrike", "steam.inf"), []byte("PatchVersion=9540945\r\nProductName=cstrike\r\n"), 0o644)
	}
	record(1026)
	for p := 25; p <= 100; p += 25 {
		say(" Update state (0x61) downloading, progress: %d.00 (%d / 2000)", p, p*20)
		time.Sleep(10 * time.Millisecond)
		if p == 50 && has("hang") {
			time.Sleep(time.Hour)
		}
		if p == 50 && has("half") {
			files()
			say("Error! App '232330' state is 0x202 after update job.")
			os.Exit(8)
		}
	}
	files()
	record(4)
	say("Success! App '232330' fully installed.")
	os.Exit(0)
}
