package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"surflauncher/contract"
	"surflauncher/internal/app"
	"surflauncher/internal/catalog"
	"surflauncher/internal/steam"
	"surflauncher/web"
)

// firstPort is always tried first, so an open page finds the app again after a restart.
const firstPort = 27080

const (
	waitForPage  = 90 * time.Second
	waitForOther = 15 * time.Second
)

const dataDir = "SurfLauncher" // under %LOCALAPPDATA%

type runOptions struct {
	open      string // what to add to the page's address, such as #uninstall
	dir       string
	port      int
	pack      string
	game      string
	noBrowser bool
	stay      bool
}

func appDir() (string, error) {
	base, err := os.UserCacheDir()
	return filepath.Join(base, dataDir), err
}

func devApp(args []string) error {
	dir, err := appDir()
	if err != nil {
		return err
	}
	var o runOptions
	fs := flag.NewFlagSet("dev app", flag.ExitOnError)
	fs.StringVar(&o.dir, "dir", dir, "folder for the app's own files")
	fs.IntVar(&o.port, "port", firstPort, "port on 127.0.0.1")
	fs.StringVar(&o.pack, "pack", "", "another pack from build-serverpack")
	fs.StringVar(&o.game, "game", "", "game folder, if it isn't found by itself")
	fs.BoolVar(&o.noBrowser, "no-browser", false, "only print the address")
	fs.BoolVar(&o.stay, "stay", false, "keep running without a page")
	fs.Parse(args)
	return runApp(o)
}

func startApp(open string) error {
	dir, err := appDir()
	if err == nil {
		err = os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "app.log")
	if st, err := os.Stat(file); err == nil && st.Size() > 1e6 {
		os.Rename(file, file+".old")
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	log.SetOutput(f)
	log.SetFlags(log.LstdFlags)
	if err := runApp(runOptions{dir: dir, port: firstPort, open: open}); err != nil {
		log.Print("could not start: ", err)
		return err
	}
	return nil
}

func runApp(o runOptions) error {
	l, running, err := claim(o.port)
	if err != nil {
		return err
	}
	if running != "" {
		log.Print("already running at ", running)
		if o.noBrowser {
			return nil
		}
		return openLink(nicest(running) + o.open)
	}
	defer l.Close()
	own := "http://" + l.Addr().String() + "/"
	more := alsoListen(l.Addr().(*net.TCPAddr).Port, o.port == firstPort)

	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	pack, err := loadPack(o.pack)
	if err != nil {
		return err
	}
	ao := app.Options{Catalog: cat, Dir: o.dir, Pack: pack, Browse: pickFolder, PickMap: pickMap,
		OpenGame: func(a string) error { return openLink("steam://connect/" + a) }}
	if o.game != "" {
		ao.FindGame = func() (string, bool) { return steam.CheckGame(o.game) }
	}
	b, err := app.New(ao)
	if err != nil {
		return err
	}
	defer b.Close()

	srv := &http.Server{Handler: contract.Handler(b, cat, contract.Options{Page: web.Page}), ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	for _, m := range more {
		go srv.Serve(m)
	}
	go func() { served <- srv.Serve(l) }()
	defer srv.Close()
	address := nicest(own)
	log.Print("MySurf is at ", address, ", also ", own)
	if !o.noBrowser {
		if err := openLink(address + o.open); err != nil {
			return fmt.Errorf("the browser could not be opened. Open %s yourself within a minute: %w", address, err)
		}
	}
	go func() {
		if err := addShortcut(); err != nil {
			log.Print("Start menu shortcut: ", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	unused := make(chan struct{})
	if !o.stay {
		go func() { waitUntilUnused(b.InUse, time.Second, waitForPage, waitForOther); close(unused) }()
	}
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	case <-unused:
		log.Print("closing: no page is open and the server is off")
	case <-b.Gone():
		time.Sleep(2 * time.Second) // the page hears of it first
		log.Print("uninstalled")
		removeSelf(o.dir)
	}
	return nil
}

// waitUntilUnused returns when nothing has used the app for a while: first at the start, later after that. It counts its own
// steps and doesn't look at the clock, so waking up from sleep doesn't end the app.
func waitUntilUnused(inUse func() bool, step, first, later time.Duration) {
	for left := first; left > 0; left -= step {
		time.Sleep(step)
		if inUse() {
			left = later + step
		}
	}
}

// claim takes a port, or returns the address of the app if that is already running. Only one may run: two would use the same
// server folder.
func claim(port int) (l net.Listener, running string, err error) {
	for p := port; p < port+10; p++ {
		addr := fmt.Sprintf("127.0.0.1:%d", p)
		if l, err = net.Listen("tcp", addr); err == nil {
			return l, "", nil
		}
		if isApp("http://" + addr + "/") {
			return nil, "http://" + addr + "/", nil
		}
	}
	return nil, "", errors.New("no free port: " + err.Error())
}

// alsoListen makes the page's name work well. Browsers may try ::1 first for it, and waiting for that to fail is slow on Windows.
// On port 80 the address needs no number. Only claim's port decides whether the app is running, so all of these may fail.
func alsoListen(port int, web bool) (all []net.Listener) {
	try := []string{fmt.Sprintf("[::1]:%d", port)}
	if web {
		// Windows can let us take a port from a program that listens on every address, so ask first.
		if c, err := net.DialTimeout("tcp", "127.0.0.1:80", 300*time.Millisecond); err == nil {
			c.Close()
		} else {
			try = append(try, "127.0.0.1:80", "[::1]:80")
		}
	}
	for _, a := range try {
		if l, err := net.Listen("tcp", a); err == nil {
			all = append(all, l)
		}
	}
	return all
}

func nicest(own string) string {
	u, err := url.Parse(own)
	if err != nil {
		return own
	}
	if run := runOf(own); run != "" && run == runOf("http://127.0.0.1:80/") {
		return "http://" + contract.HostName + "/"
	}
	return "http://" + net.JoinHostPort(contract.HostName, u.Port()) + "/"
}

func isApp(address string) bool { return runOf(address) != "" }

func runOf(address string) string {
	c := http.Client{Timeout: 5 * time.Second}
	r, err := c.Get(address + "api/state")
	if err != nil {
		return ""
	}
	defer r.Body.Close()
	var s contract.State
	if json.NewDecoder(r.Body).Decode(&s) != nil {
		return ""
	}
	return s.Run
}
