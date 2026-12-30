package contract

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"surflauncher/internal/catalog"
	"surflauncher/internal/settings"
)

type Options struct {
	Page fs.FS
}

// HostName is what the address bar shows. Browsers send every name that ends in .localhost to this PC, without asking anyone.
const HostName = "mysurf.localhost"

const (
	tokenHeader = "X-Surf-Token"
	tokenMark   = "{{token}}"
	maxBody     = 64 << 10
	maxPicture  = 4 << 20
	sendEvery   = 100 * time.Millisecond
)

// Other sites open in the same browser must not control the app: the Host check stops DNS rebinding, the origin check
// stops cross-site requests, and anything that changes something needs a token only our own page can read.
func Handler(b Backend, cat *catalog.Catalog, o Options) http.Handler {
	token := rand.Text()
	mux := http.NewServeMux()

	get := func(path string, h http.HandlerFunc) { mux.HandleFunc("GET "+path, h) }
	get("/api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, b.State()) })
	get("/api/maps", func(w http.ResponseWriter, r *http.Request) { reply(w, cat.Maps()) })
	get("/api/events", func(w http.ResponseWriter, r *http.Request) { events(w, r, b) })
	get("/api/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		if t, err := b.Diagnostics(); err != nil {
			fail(w, err)
		} else {
			send(w, "text/plain; charset=utf-8", []byte(t))
		}
	})

	about := func(path string, f func(w http.ResponseWriter, name string) error) {
		get(path, func(w http.ResponseWriter, r *http.Request) {
			name := r.URL.Query().Get("map")
			err := error(&Error{Status: http.StatusNotFound, Message: "That map is not in the list."})
			if _, ok := cat.ByName(name); ok {
				err = f(w, name)
			}
			if err != nil {
				fail(w, err)
			}
		})
	}
	about("/api/analysis", func(w http.ResponseWriter, name string) error {
		a, err := b.Analyze(name)
		if err == nil {
			reply(w, a)
		}
		return err
	})
	about("/api/mesh", func(w http.ResponseWriter, name string) error {
		m, err := b.Mesh(name)
		if err == nil {
			send(w, "application/octet-stream", m)
		}
		return err
	})

	act := func(path string, f func(*http.Request) error) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			if err := f(r); err != nil {
				fail(w, err)
				return
			}
			reply(w, b.State())
		})
	}
	plain := func(f func() error) func(*http.Request) error { return func(*http.Request) error { return f() } }
	// onMap only lets names from the catalog through: they end up in file paths and server commands.
	onMap := func(f func(name string, on bool) error) func(*http.Request) error {
		return func(r *http.Request) error {
			var q struct {
				Map string `json:"map"`
				On  bool   `json:"on"`
			}
			if err := read(r, &q); err != nil {
				return err
			}
			if _, ok := cat.ByName(q.Map); !ok {
				return &Error{Status: http.StatusNotFound, Message: "That map is not in the list."}
			}
			return f(q.Map, q.On)
		}
	}
	act("/api/launch", onMap(func(n string, _ bool) error { return b.Launch(n) }))
	act("/api/cancel", plain(b.Cancel))
	act("/api/dismiss", plain(b.Dismiss))
	act("/api/restart", plain(b.Restart))
	act("/api/stop", plain(b.Stop))
	act("/api/seen", onMap(func(n string, _ bool) error { return b.Seen(n) }))
	custom := func(name string) error {
		if m, ok := cat.ByName(name); !ok || m.Kind != catalog.Custom {
			return &Error{Status: http.StatusNotFound, Message: "That isn't a map you imported."}
		}
		return nil
	}
	act("/api/properties", func(r *http.Request) error {
		var q struct {
			Map         string `json:"map"`
			Tier        int    `json:"tier"`
			MaxVelocity int    `json:"maxVelocity"`
		}
		if err := read(r, &q); err != nil {
			return err
		}
		if err := custom(q.Map); err != nil {
			return err
		}
		if q.Tier < 0 || q.Tier > 8 {
			return &Error{Status: http.StatusUnprocessableEntity, Message: "Tiers go from 1 to 8."}
		}
		if q.MaxVelocity != 0 && (q.MaxVelocity < 500 || q.MaxVelocity > 100000) {
			return &Error{Status: http.StatusUnprocessableEntity, Message: "Use a number from 500 to 100000."}
		}
		return b.SetProperties(q.Map, q.Tier, q.MaxVelocity)
	})
	act("/api/picture", func(r *http.Request) error {
		name := r.URL.Query().Get("map")
		if err := custom(name); err != nil {
			return err
		}
		raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxPicture))
		if err != nil {
			return &Error{Status: http.StatusBadRequest, Message: "That picture is too large."}
		}
		if len(raw) > 0 {
			if c, err := jpeg.DecodeConfig(bytes.NewReader(raw)); err != nil || c.Width > 4096 || c.Height > 4096 {
				return &Error{Status: http.StatusUnprocessableEntity, Message: "That picture can't be used."}
			}
		}
		return b.SetPicture(name, raw)
	})
	get("/api/picture", func(w http.ResponseWriter, r *http.Request) {
		p, err := cat.Picture(r.URL.Query().Get("map"))
		if err != nil {
			fail(w, &Error{Status: http.StatusNotFound, Message: "This map has no picture."})
			return
		}
		w.Header().Set("Cache-Control", "max-age=31536000, immutable")
		send(w, "image/jpeg", p)
	})
	act("/api/favorite", onMap(b.SetFavorite))
	act("/api/completed", onMap(b.SetCompleted))
	act("/api/remove", onMap(func(n string, _ bool) error { return b.RemoveMap(n) }))
	act("/api/plugins/update", plain(b.UpdatePlugins))
	act("/api/plugins/undo", plain(b.UndoPlugins))
	act("/api/uninstall", plain(b.Uninstall))
	act("/api/settings", func(r *http.Request) error {
		var s settings.Settings
		if err := read(r, &s); err != nil {
			return err
		}
		return b.SaveSettings(s)
	})
	act("/api/setup/install", func(r *http.Request) error {
		var q struct {
			GameDir   string `json:"gameDir"`
			ServerDir string `json:"serverDir"`
		}
		if err := read(r, &q); err != nil {
			return err
		}
		return b.Install(q.GameDir, q.ServerDir)
	})
	mux.HandleFunc("POST /api/import", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Path string }
		err := read(r, &q)
		var name string
		if err == nil {
			name, err = b.ImportMap(q.Path)
		}
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, map[string]string{"map": name})
	})
	folder := func(path string, f func(kind, path string) (any, error), kinds ...string) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			var q struct{ Kind, Path string }
			err := read(r, &q)
			if err == nil && !slices.Contains(kinds, q.Kind) {
				err = &Error{Status: http.StatusBadRequest, Message: "Unknown kind."}
			}
			var v any
			if err == nil {
				v, err = f(q.Kind, q.Path)
			}
			if err != nil {
				fail(w, err)
				return
			}
			reply(w, v)
		})
	}
	folder("/api/setup/check", func(kind, path string) (any, error) { return b.CheckFolder(kind, path) }, GameFolder, ServerFolder)
	folder("/api/setup/browse", func(kind, _ string) (any, error) {
		p, err := b.Browse(kind)
		return map[string]string{"path": p}, err
	}, GameFolder, ServerFolder, MapFile)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		fail(w, &Error{Status: http.StatusNotFound, Message: "No such request."})
	})

	files := http.FileServerFS(o.Page)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			files.ServeHTTP(w, r)
			return
		}
		page, err := fs.ReadFile(o.Page, "index.html")
		if err != nil {
			fail(w, err)
			return
		}
		send(w, "text/html; charset=utf-8", bytes.Replace(page, []byte(tokenMark), []byte(token), 1))
	})
	return guard(mux, token)
}

func guard(next http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-cache")
		no := func() {
			fail(w, &Error{Status: http.StatusForbidden, Message: "Open MySurf from the Start menu."})
		}
		if !isLocal(r.Host) {
			no()
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			if u, err := url.Parse(o); err != nil || u.Host != r.Host {
				no()
				return
			}
		}
		// A link from another site may open the page, but nothing else on it.
		if s := r.Header.Get("Sec-Fetch-Site"); (s == "cross-site" || s == "same-site") && !(r.URL.Path == "/" && r.Header.Get("Sec-Fetch-Mode") == "navigate") {
			no()
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && subtle.ConstantTimeCompare([]byte(r.Header.Get(tokenHeader)), []byte(token)) != 1 {
			no()
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocal(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	return host == "127.0.0.1" || host == "localhost" || host == HostName
}

func events(w http.ResponseWriter, r *http.Request, b Backend) {
	changed, stop := b.Subscribe()
	defer stop()
	w.Header().Set("Content-Type", "text/event-stream")
	rc := http.NewResponseController(w)
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		j, err := json.Marshal(b.State())
		if err != nil {
			log.Print("state: ", err)
			return
		}
		if _, err := io.WriteString(w, "data: "+string(j)+"\n\n"); err != nil || rc.Flush() != nil {
			return
		}
		select {
		case <-time.After(sendEvery):
		case <-r.Context().Done():
			return
		}
	wait:
		for {
			select {
			case <-changed:
				break wait
			case <-beat.C:
				if _, err := io.WriteString(w, ":\n\n"); err != nil || rc.Flush() != nil {
					return
				}
			case <-r.Context().Done():
				return
			}
		}
	}
}

func read(r *http.Request, v any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return &Error{Status: http.StatusUnsupportedMediaType, Message: "Send JSON."}
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody)).Decode(v); err != nil {
		return &Error{Status: http.StatusBadRequest, Message: "That request could not be read."}
	}
	return nil
}

func send(w http.ResponseWriter, kind string, b []byte) {
	w.Header().Set("Content-Type", kind)
	w.Write(b)
}

func reply(w http.ResponseWriter, v any) {
	j, err := json.Marshal(v)
	if err != nil {
		fail(w, err)
		return
	}
	send(w, "application/json", j)
}

func fail(w http.ResponseWriter, err error) {
	var e *Error
	var fields settings.FieldErrors
	if errors.As(err, &fields) {
		e = &Error{Status: http.StatusUnprocessableEntity, Message: "Some settings can't be used.", Fields: fields}
	} else if !errors.As(err, &e) {
		log.Print(err)
		e = &Error{Status: http.StatusInternalServerError, Message: "Something went wrong. Copy diagnostics from Settings, Advanced for details."}
	}
	j, _ := json.Marshal(e)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.Status)
	w.Write(j)
}
