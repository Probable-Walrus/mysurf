package gameserver

import (
	"context"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"surflauncher/internal/testkit"
)

// The app crashes while the server runs: Windows must end the server too.
func TestServerDiesWithTheApp(t *testing.T) {
	if dir := os.Getenv("SURF_TEST_APP"); dir != "" {
		s := New(dir, nil)
		s.host = func() string { return "127.0.0.1" } // not the network address: Windows Firewall would ask about a test
		if err := s.Start(context.Background(), "surf_a", nil); err != nil {
			os.Stdout.WriteString("failed: " + err.Error())
			os.Exit(1)
		}
		os.Stdout.WriteString("at " + s.Status().Connect + " ")
		os.Exit(7)
	}
	dir := testkit.InstallSrcds(t)
	c := exec.Command(os.Args[0], "-test.run=TestServerDiesWithTheApp$")
	c.Env = append(os.Environ(), "SURF_TEST_APP="+dir)
	out, _ := c.Output()
	f := strings.Fields(string(out))
	if len(f) < 2 || f[0] != "at" {
		t.Fatalf("the app did not start a server: %s", out)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		c, err := net.DialTimeout("tcp", f[1], time.Second)
		if err != nil {
			return
		}
		c.Close()
	}
	t.Error("the server is still running")
}
