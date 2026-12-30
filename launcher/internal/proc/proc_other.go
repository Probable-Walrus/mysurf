//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
	"time"
)

type Process struct{ cmd *exec.Cmd }

func Start(exe string, args []string, dir string, _ bool) (*Process, error) {
	c := exec.Command(exe, args...)
	c.Dir = dir
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // srcds_run is a script that starts the real server
	return &Process{c}, c.Start()
}

func (p *Process) Wait() { p.cmd.Wait() }

func (p *Process) WaitAll() {
	for p.Running() > 0 {
		time.Sleep(20 * time.Millisecond)
	}
}

func (p *Process) Running() int {
	if syscall.Kill(-p.cmd.Process.Pid, 0) != nil {
		return 0
	}
	return 1
}

func (p *Process) Kill() error { return syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) }
