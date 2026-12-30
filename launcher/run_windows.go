package main

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func openLink(address string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED) == nil {
		defer windows.CoUninitialize()
	}
	a, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), a, nil, nil, windows.SW_SHOWNORMAL)
}

func showError(text string) {
	t, err := windows.UTF16PtrFromString(strings.ReplaceAll(text, "\x00", ""))
	if err == nil {
		windows.MessageBox(0, t, windows.StringToUTF16Ptr("MySurf"), windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
	}
}

// powershell runs a script without a window. Values go in through the environment, never into the script.
func powershell(script string, env ...string) (string, error) {
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	c := exec.Command(exe, "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; [Console]::OutputEncoding=[Text.Encoding]::UTF8; "+script)
	c.Env = append(os.Environ(), env...)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := c.Output()
	var e *exec.ExitError
	if errors.As(err, &e) {
		err = errors.New(strings.TrimSpace(string(e.Stderr)))
	}
	return strings.TrimSpace(strings.TrimPrefix(string(out), "\ufeff")), err
}

const product = "MySurf" // in the Start menu and in Windows' list of installed apps

func addShortcut() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if gui == "" || strings.HasPrefix(strings.ToLower(exe), strings.ToLower(os.TempDir())) { // dev builds, and opened from inside a .zip
		return nil
	}
	return register(product, exe)
}

// register follows the program when it is moved: both entries point to where it is now.
func register(name, exe string) error {
	_, err := powershell(`$file = Join-Path ([Environment]::GetFolderPath('Programs')) ($env:SURF_NAME + '.lnk')
Remove-Item (Join-Path ([Environment]::GetFolderPath('Programs')) 'Surf Launcher.lnk') -ErrorAction SilentlyContinue
$s = (New-Object -ComObject WScript.Shell).CreateShortcut($file)
if ($s.TargetPath -ne $env:SURF_EXE) {
  $s.TargetPath = $env:SURF_EXE; $s.WorkingDirectory = Split-Path $env:SURF_EXE
  $s.Description = 'Surf on your own Counter-Strike: Source server'; $s.Save()
}
$k = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\' + $env:SURF_NAME
if (-not (Test-Path $k)) { New-Item $k -Force | Out-Null }
Set-ItemProperty $k DisplayName $env:SURF_NAME
Set-ItemProperty $k DisplayIcon $env:SURF_EXE
Set-ItemProperty $k InstallLocation (Split-Path $env:SURF_EXE)
Set-ItemProperty $k UninstallString ('"' + $env:SURF_EXE + '" uninstall')
Set-ItemProperty $k NoModify 1 -Type DWord
Set-ItemProperty $k NoRepair 1 -Type DWord`, "SURF_NAME="+name, "SURF_EXE="+exe)
	return err
}

func removeSelf(dir string) {
	exe, err := os.Executable()
	if err != nil || gui == "" || filepath.Base(dir) != dataDir {
		return
	}
	if err := unregister(product); err != nil {
		log.Print("uninstall: ", err)
	}
	if err := deleteAfter(os.Getpid(), exe, dir); err != nil {
		log.Print("uninstall: ", err)
	}
}

func unregister(name string) error {
	_, err := powershell(`Remove-Item (Join-Path ([Environment]::GetFolderPath('Programs')) ($env:SURF_NAME + '.lnk')) -ErrorAction SilentlyContinue
Remove-Item ('HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\' + $env:SURF_NAME) -Recurse -ErrorAction SilentlyContinue`, "SURF_NAME="+name)
	return err
}

// A running program cannot delete itself, so a hidden helper does it once the process has ended.
func deleteAfter(pid int, exe, dir string) error {
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	c := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command",
		`Wait-Process -Id $env:SURF_PID -Timeout 60 -ErrorAction SilentlyContinue; Start-Sleep 1; Remove-Item -LiteralPath $env:SURF_EXE -Force; Remove-Item -LiteralPath $env:SURF_DIR -Recurse -Force`)
	c.Env = append(os.Environ(), "SURF_PID="+strconv.Itoa(pid), "SURF_EXE="+exe, "SURF_DIR="+dir)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return c.Start()
}
