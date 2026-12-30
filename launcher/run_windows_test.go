package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Writes to the Start menu and the registry under a name of its own, so it only runs when asked: MYSURF_SYSTEM_TEST=1.
func TestRegisterAndUnregister(t *testing.T) {
	if os.Getenv("MYSURF_SYSTEM_TEST") == "" {
		t.Skip()
	}
	name := "MySurfTest" + time.Now().Format("150405")
	dir := filepath.Join(t.TempDir(), "data")
	exe := filepath.Join(t.TempDir(), "surf.exe")
	for _, f := range []string{exe, filepath.Join(dir, "app.log"), filepath.Join(dir, "more", "x.json")} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	look := func() string {
		out, err := powershell(`$k = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\' + $env:SURF_NAME
$l = Join-Path ([Environment]::GetFolderPath('Programs')) ($env:SURF_NAME + '.lnk')
$p = Get-ItemProperty $k -ErrorAction SilentlyContinue
'link=' + (Test-Path $l) + ' key=' + (Test-Path $k) + ' name=' + $p.DisplayName + ' cmd=' + $p.UninstallString + ' target=' + $(if (Test-Path $l) { (New-Object -ComObject WScript.Shell).CreateShortcut($l).TargetPath })`, "SURF_NAME="+name)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Cleanup(func() { unregister(name) })
	if err := register(name, exe); err != nil {
		t.Fatal(err)
	}
	if got, want := look(), "link=True key=True name="+name+` cmd="`+exe+`" uninstall target=`+exe; !strings.EqualFold(got, want) {
		t.Fatalf("after register:\n%s\nwant\n%s", got, want)
	}
	// a process that stands in for the app: the program and its folder go once it has ended
	app := exec.Command("ping", "-n", "4", "127.0.0.1")
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	if err := unregister(name); err != nil {
		t.Fatal(err)
	}
	if err := deleteAfter(app.Process.Pid, exe, dir); err != nil {
		t.Fatal(err)
	}
	if got := look(); !strings.HasPrefix(got, "link=False key=False") {
		t.Errorf("after unregister: %s", got)
	}
	if _, err := os.Stat(exe); err != nil {
		t.Error("the program went while the app was still running")
	}
	app.Wait()
	for range 100 {
		_, e1 := os.Stat(exe)
		_, e2 := os.Stat(dir)
		if e1 != nil && e2 != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Error("the program or its folder is still there after the app ended")
}
