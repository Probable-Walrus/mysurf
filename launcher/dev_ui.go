package main

import (
	"flag"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"surflauncher/contract"
	"surflauncher/contract/fake"
	"surflauncher/internal/catalog"
	"surflauncher/web"
)

var situations = []struct {
	path, name string
	o          fake.Options
}{
	{"normal", "Normal use", fake.Options{}},
	{"first-run", "First run", fake.Options{FirstRun: true}},
	{"no-game", "First run, CS:S not found", fake.Options{FirstRun: true, NoGame: true}},
	{"bad-download", "The next download fails once", fake.Options{FailDownload: true}},
	{"addon-off", "After a game update: an add-on waits for its author", fake.Options{Off: []string{"MomSurfFix"}}},
}

func devUI(args []string) error {
	fs := flag.NewFlagSet("dev ui", flag.ExitOnError)
	port := fs.Int("port", 27080, "port on 127.0.0.1")
	fs.Parse(args)
	root, err := os.MkdirTemp("", "surf-dev-ui-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)

	var now atomic.Pointer[http.Handler]
	use := func(o fake.Options) error {
		cat, err := catalog.Load() // a new one, because maps can be imported
		if err != nil {
			return err
		}
		o.Catalog, o.Tick = cat, 60*time.Millisecond
		dir, err := os.MkdirTemp(root, "")
		if err != nil {
			return err
		}
		o.Dir = dir
		b, err := fake.New(o)
		if err != nil {
			return err
		}
		h := contract.Handler(b, cat, contract.Options{Page: web.Page})
		now.Store(&h)
		return nil
	}
	if err := use(situations[0].o); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { (*now.Load()).ServeHTTP(w, r) })
	mux.HandleFunc("GET /dev", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!DOCTYPE html><meta name="viewport" content="width=device-width"><title>Try the page</title><body style="font:18px/1.7 system-ui;margin:40px"><h1>Try the page</h1><p>Each choice starts over with made-up data. Nothing is really downloaded or started.</p><ul>`)
		for _, s := range situations {
			fmt.Fprintf(w, `<li><a href="/dev/%s">%s</a></li>`, s.path, html.EscapeString(s.name))
		}
		fmt.Fprint(w, "</ul>")
	})
	for _, s := range situations {
		mux.HandleFunc("GET /dev/"+s.path, func(w http.ResponseWriter, r *http.Request) {
			if err := use(s.o); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/", http.StatusSeeOther)
		})
	}
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	fmt.Printf("http://%s/ (other situations: /dev)\n", l.Addr())
	return http.Serve(l, mux)
}
