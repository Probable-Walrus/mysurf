package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSecondStartFindsTheFirst(t *testing.T) {
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	go http.Serve(other, http.NotFoundHandler())
	port := other.Addr().(*net.TCPAddr).Port
	l, running, err := claim(port)
	if err != nil || running != "" {
		t.Fatal(running, err)
	}
	defer l.Close()
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"run":"abc"}`) }))
	if _, running, err := claim(port); err != nil || !strings.Contains(running, l.Addr().String()) {
		t.Errorf("%q %v", running, err)
	} else if got, want := nicest(running), fmt.Sprintf("http://mysurf.localhost:%d/", l.Addr().(*net.TCPAddr).Port); got != want {
		t.Errorf("opens %q, want %q", got, want)
	}
}

func TestClosesWhenUnused(t *testing.T) {
	const step = time.Millisecond
	count := func(used func(n int) bool) (n int) {
		waitUntilUnused(func() bool { n++; return used(n) }, step, 20*step, 5*step)
		return n
	}
	if n := count(func(int) bool { return false }); n != 20 {
		t.Errorf("without a page: %d steps", n)
	}
	if n := count(func(n int) bool { return n == 3 || n == 6 }); n != 6+5 { // closed, reloaded, closed
		t.Errorf("after the last page: %d steps", n)
	}
}
