package proc

import (
	"fmt"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Process is a program inside a Windows job, together with whatever it starts. When the job's last handle closes, which also happens if the app crashes,
// Windows ends everything in it.
type Process struct{ handle, job windows.Handle }

// Start doesn't use os/exec, because that always replaces the standard handles. srcds reads its console directly and gives up
// without a real one, and SteamCMD loses messages. So they get a console of their own, shown only when visible is set.
func Start(exe string, args []string, dir string, visible bool) (*Process, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	fail := func(err error) (*Process, error) {
		windows.CloseHandle(job)
		return nil, err
	}
	exe16, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return fail(err)
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return fail(err)
	}
	dir16, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return fail(err)
	}
	// Hidden, and far off the screen for the moment before hide gets to it.
	const usePosition = 0x4
	si := windows.StartupInfo{Flags: windows.STARTF_USESHOWWINDOW | usePosition, ShowWindow: windows.SW_HIDE, X: 30000, Y: 30000}
	if visible {
		si.Flags, si.ShowWindow = windows.STARTF_USESHOWWINDOW, windows.SW_SHOWNORMAL
	}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	// It starts paused, so it can't start anything of its own before it is in the job.
	if err := windows.CreateProcess(exe16, line, nil, nil, false, windows.CREATE_NEW_CONSOLE|windows.CREATE_SUSPENDED, nil, dir16, &si, &pi); err != nil {
		return fail(err)
	}
	defer windows.CloseHandle(pi.Thread)
	if err = windows.AssignProcessToJobObject(job, pi.Process); err == nil {
		_, err = windows.ResumeThread(pi.Thread)
	}
	if err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		return fail(fmt.Errorf("job: %w", err))
	}
	p := &Process{pi.Process, job}
	if !visible {
		go p.hide()
	}
	return p, nil
}

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	findWindowEx    = user32.NewProc("FindWindowExW")
	windowProcess   = user32.NewProc("GetWindowThreadProcessId")
	isWindowVisible = user32.NewProc("IsWindowVisible")
	showWindow      = user32.NewProc("ShowWindow")
	consoleClass    = windows.StringToUTF16Ptr("ConsoleWindowClass")
)

// hide keeps the console off the screen. srcds opens one by itself whatever was asked at the start, so any console window
// of the job is hidden as soon as it shows up.
func (p *Process) hide() {
	for wait := 15 * time.Millisecond; ; time.Sleep(wait) {
		ids := p.ids()
		if len(ids) == 0 {
			return
		}
		for h := nextConsole(0); h != 0; h = nextConsole(h) {
			var id uint32
			windowProcess.Call(h, uintptr(unsafe.Pointer(&id)))
			if shown, _, _ := isWindowVisible.Call(h); shown != 0 && slices.Contains(ids, id) {
				showWindow.Call(h, windows.SW_HIDE)
			}
		}
		if wait < 500*time.Millisecond {
			wait += wait / 8
		}
	}
}

func nextConsole(after uintptr) uintptr {
	h, _, _ := findWindowEx.Call(0, after, uintptr(unsafe.Pointer(consoleClass)), 0)
	return h
}

func (p *Process) ids() []uint32 {
	var list struct {
		Assigned, Listed uint32
		IDs              [64]uintptr
	}
	const processIDList = 3
	if windows.QueryInformationJobObject(p.job, processIDList, uintptr(unsafe.Pointer(&list)), uint32(unsafe.Sizeof(list)), nil) != nil {
		return nil
	}
	out := make([]uint32, 0, len(list.IDs))
	for _, id := range list.IDs[:min(int(list.Listed), len(list.IDs))] {
		out = append(out, uint32(id))
	}
	return out
}

func (p *Process) Wait() { windows.WaitForSingleObject(p.handle, windows.INFINITE) }

func (p *Process) WaitAll() {
	for p.Running() > 0 {
		time.Sleep(200 * time.Millisecond)
	}
}

func (p *Process) Running() int {
	var info struct {
		UserTime, KernelTime, PeriodUserTime, PeriodKernelTime int64
		PageFaults, Total, Active, Terminated                  uint32
	}
	if windows.QueryInformationJobObject(p.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil) != nil {
		return 0
	}
	return int(info.Active)
}

func (p *Process) Kill() error { return windows.TerminateJobObject(p.job, 1) }
