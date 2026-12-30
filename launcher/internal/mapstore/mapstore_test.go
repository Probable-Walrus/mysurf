package mapstore

import (
	"bytes"
	"compress/bzip2"
	"context"
	"crypto/sha1"
	_ "embed"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"surflauncher/internal/catalog"
)

//go:embed testdata/map.bsp.bz2
var packed []byte

var plain = func() []byte {
	b, err := io.ReadAll(bzip2.NewReader(bytes.NewReader(packed)))
	if err != nil {
		panic(err)
	}
	return b
}()

func aMap() catalog.Map {
	h := sha1.Sum(plain)
	return catalog.Map{Name: "surf_test", SHA1: hex.EncodeToString(h[:]), Size: int64(len(plain)), DownloadSize: int64(len(packed))}
}

type mirror struct {
	*httptest.Server
	calls atomic.Int32
}

func newMirror(t *testing.T, answer func(w http.ResponseWriter, r *http.Request, n int)) *mirror {
	m := &mirror{}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { answer(w, r, int(m.calls.Add(1))) }))
	t.Cleanup(m.Close)
	return m
}

func serve(w http.ResponseWriter, r *http.Request, _ int) {
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(packed)) // understands Range
}

func drop(w http.ResponseWriter, bytes int) {
	w.Header().Set("Content-Length", strconv.Itoa(len(packed)))
	w.Write(packed[:bytes])
	w.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

func newStore(t *testing.T, url string) *Store {
	root := t.TempDir()
	s := New(filepath.Join(root, "server"), filepath.Join(root, "game"))
	s.sources = []func(catalog.Map) string{func(m catalog.Map) string { return url + "/" + m.SHA1 }}
	s.retryWait, s.stall = time.Millisecond, 2*time.Second
	if err := os.MkdirAll(s.gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return s
}

func put(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func has(t *testing.T, p string, want []byte) {
	t.Helper()
	if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, want) {
		t.Errorf("%s: wrong content (%d bytes, %v)", p, len(b), err)
	}
}

func missing(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); err == nil {
		t.Errorf("%s should not exist", p)
	}
}

func quiet(int64, int64) {}

func (s *Store) paths() (server, download, maps string) {
	return s.serverFile("surf_test"), s.gameFiles("surf_test")[0], s.gameFiles("surf_test")[1]
}

func clean(t *testing.T, s *Store) {
	t.Helper()
	filepath.Walk(filepath.Dir(s.gameDir), func(p string, _ os.FileInfo, _ error) error {
		if strings.HasSuffix(p, partSuffix) {
			t.Errorf("left behind: %s", p)
		}
		return nil
	})
}

func detail(t *testing.T, err error) string {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Detail == "" {
		t.Fatalf("want a message for the user, got %v", err)
	}
	return p.Detail
}

func TestInstall(t *testing.T) {
	m := newMirror(t, serve)
	s := newStore(t, m.URL)
	var last, total int64
	err := s.Install(t.Context(), aMap(), func(got, of int64) {
		if got < last {
			t.Error("progress went backwards")
		}
		last, total = got, of
	})
	if err != nil {
		t.Fatal(err)
	}
	if last != int64(len(packed)) || total != last {
		t.Errorf("progress ended at %d of %d", last, total)
	}
	server, download, _ := s.paths()
	has(t, server, plain)
	has(t, download, plain)
	a, _ := os.Stat(server)
	b, _ := os.Stat(download)
	if !os.SameFile(a, b) {
		t.Error("on one drive it should be the same file, not a second copy")
	}
	clean(t, s)
	if got := s.Installed([]catalog.Map{aMap(), {Name: "surf_other", Size: 5}}); len(got) != 1 || got["surf_test"] != int64(len(plain)) {
		t.Errorf("%v", got)
	}
	if err := s.Install(t.Context(), aMap(), quiet); err != nil || m.calls.Load() != 1 {
		t.Errorf("a second install should download nothing: %v, %d requests", err, m.calls.Load())
	}
}

func TestDifferentDrives(t *testing.T) {
	s := newStore(t, newMirror(t, serve).URL)
	s.link = func(string, string) error { return errors.New("different drive") }
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
	server, download, _ := s.paths()
	has(t, server, plain)
	has(t, download, plain)
	clean(t, s)
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
}

func TestResumesAfterDrops(t *testing.T) {
	var ranges []string
	m := newMirror(t, func(w http.ResponseWriter, r *http.Request, n int) {
		ranges = append(ranges, r.Header.Get("Range"))
		switch n {
		case 1:
			drop(w, 50000)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			serve(w, r, n)
		}
	})
	s := newStore(t, m.URL)
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 3 || ranges[0] != "" || !strings.HasPrefix(ranges[2], "bytes=") || ranges[2] == "bytes=0-" {
		t.Errorf("should continue where it stopped: %q", ranges)
	}
	server, _, _ := s.paths()
	has(t, server, plain)
}

func TestResumeWhenTheMirrorIgnoresRange(t *testing.T) {
	s := newStore(t, newMirror(t, func(w http.ResponseWriter, r *http.Request, n int) {
		if n == 1 {
			drop(w, 70000)
		}
		w.Write(packed)
	}).URL)
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
}

func TestStallIsRetried(t *testing.T) {
	stop := make(chan struct{})
	defer close(stop)
	s := newStore(t, newMirror(t, func(w http.ResponseWriter, r *http.Request, n int) {
		if n == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(packed)))
			w.Write(packed[:1000])
			w.(http.Flusher).Flush()
			select {
			case <-stop:
			case <-r.Context().Done():
			}
			return
		}
		serve(w, r, n)
	}).URL)
	s.stall = 50 * time.Millisecond
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadsThatMustFail(t *testing.T) {
	other := bytes.Clone(packed)
	other[len(other)/2] ^= 0xff
	for name, c := range map[string]struct {
		m      func(*catalog.Map)
		answer func(http.ResponseWriter, *http.Request, int)
		says   string
	}{
		"not there":         {nil, func(w http.ResponseWriter, r *http.Request, _ int) { http.NotFound(w, r) }, "doesn't have"},
		"mirror down":       {nil, func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(503) }, "didn't answer"},
		"always drops":      {nil, func(w http.ResponseWriter, _ *http.Request, _ int) { drop(w, 0) }, "didn't answer"},
		"damaged":           {nil, func(w http.ResponseWriter, _ *http.Request, _ int) { w.Write(other) }, "damaged"},
		"a web page":        {nil, func(w http.ResponseWriter, _ *http.Request, _ int) { io.WriteString(w, "<html>hello</html>") }, "damaged"},
		"another version":   {func(m *catalog.Map) { m.SHA1 = strings.Repeat("0", 40) }, serve, "damaged"},
		"unpacks too large": {func(m *catalog.Map) { m.Size = 1000 }, serve, "damaged"},
		"unpacks too small": {func(m *catalog.Map) { m.Size++ }, serve, "damaged"},
	} {
		t.Run(name, func(t *testing.T) {
			mp := aMap()
			if c.m != nil {
				c.m(&mp)
			}
			s := newStore(t, newMirror(t, c.answer).URL)
			if d := detail(t, s.Install(t.Context(), mp, quiet)); !strings.Contains(d, c.says) {
				t.Errorf("says %q", d)
			}
			server, download, _ := s.paths()
			missing(t, server)
			missing(t, download)
			clean(t, s)
		})
	}
}

func TestSecondSource(t *testing.T) {
	bad := newMirror(t, func(w http.ResponseWriter, r *http.Request, _ int) { http.NotFound(w, r) })
	good := newMirror(t, serve)
	s := newStore(t, bad.URL)
	s.sources = append(s.sources, func(catalog.Map) string { return good.URL })
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s := newStore(t, newMirror(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Length", strconv.Itoa(len(packed)))
		w.Write(packed[:100000])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}).URL)
	start := time.Now()
	err := s.Install(ctx, aMap(), func(got, _ int64) {
		if got > 1000 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Errorf("%v after %v", err, time.Since(start))
	}
	server, download, _ := s.paths()
	missing(t, server)
	missing(t, download)
	clean(t, s)
}

func TestFullDiskIsNoticedBeforeDownloading(t *testing.T) {
	m := newMirror(t, serve)
	s := newStore(t, m.URL)
	s.free = func(string) (int64, error) { return 1000, nil }
	if d := detail(t, s.Install(t.Context(), aMap(), quiet)); !strings.Contains(d, "space") {
		t.Errorf("says %q", d)
	}
	if m.calls.Load() != 0 {
		t.Error("it should not have started")
	}
}

func TestUsesTheCopyTheGameAlreadyHas(t *testing.T) {
	for _, i := range []int{0, 1} {
		m := newMirror(t, serve)
		s := newStore(t, m.URL)
		put(t, s.gameFiles("surf_test")[i], plain)
		if err := s.Install(t.Context(), aMap(), quiet); err != nil || m.calls.Load() != 0 {
			t.Errorf("%v, %d requests", err, m.calls.Load())
		}
		has(t, s.serverFile("surf_test"), plain)
		missing(t, s.gameFiles("surf_test")[1-i])
	}
}

// With another version of the map in the game, it would refuse to join: "your map differs from the server's".
func TestAnotherVersionIsSetAsideAndComesBack(t *testing.T) {
	s := newStore(t, newMirror(t, serve).URL)
	server, download, maps := s.paths()
	same := bytes.Repeat([]byte("x"), len(plain))
	put(t, download, same)
	put(t, maps, []byte("older"))
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
	has(t, download, plain)
	missing(t, maps)
	has(t, download+asideSuffix, same)
	if err := s.Remove("surf_test"); err != nil {
		t.Fatal(err)
	}
	has(t, download, same)
	has(t, maps, []byte("older"))
	missing(t, server)
}

func TestRemove(t *testing.T) {
	s := newStore(t, newMirror(t, serve).URL)
	s.link = func(string, string) error { return errors.New("different drive") }
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("surf_test"); err != nil {
		t.Fatal(err)
	}
	server, download, _ := s.paths()
	missing(t, server)
	missing(t, download)
	if err := s.Remove("surf_test"); err != nil {
		t.Errorf("removing twice is harmless: %v", err)
	}
}

func TestRemoveLeavesYourOwnCopy(t *testing.T) {
	s := newStore(t, newMirror(t, serve).URL)
	_, _, maps := s.paths()
	put(t, maps, plain)
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("surf_test"); err != nil {
		t.Fatal(err)
	}
	has(t, maps, plain)
}

func TestRemoveLeavesWhatTheGameHad(t *testing.T) {
	m := newMirror(t, serve)
	s := newStore(t, m.URL)
	server, download, _ := s.paths()
	put(t, download, plain)
	if err := s.Install(t.Context(), aMap(), quiet); err != nil || m.calls.Load() != 0 {
		t.Fatal(err, m.calls.Load())
	}
	if err := s.Remove("surf_test"); err != nil {
		t.Fatal(err)
	}
	missing(t, server)
	has(t, download, plain)
}

func TestSetAsideIsNeverOverwritten(t *testing.T) {
	s := newStore(t, newMirror(t, serve).URL)
	server, download, _ := s.paths()
	put(t, download, []byte("the user's own"))
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
	change := func(to []byte) {
		t.Helper()
		os.Remove(server) // not written in place: the game's copy is the same file
		put(t, server, to)
		if err := s.share(server, s.gameFiles("surf_test"), catalog.Map{Name: "surf_test", Size: int64(len(to)), SHA1: hashOf(server)}); err != nil {
			t.Fatal(err)
		}
		has(t, download, to)
		has(t, download+asideSuffix, []byte("the user's own"))
	}
	change([]byte("a newer version from the list"))
	missing(t, download+asideSuffix+"-2")

	os.Remove(download)
	put(t, download, []byte("another of the user's"))
	change([]byte("newer still"))
	has(t, download+asideSuffix+"-2", []byte("another of the user's"))
}

func TestBadNames(t *testing.T) {
	s := newStore(t, "http://127.0.0.1:1")
	for _, n := range []string{"", "..", "../surf_a", `a\b`, "a/b", "C:x", "surf_a\x00"} {
		if s.Install(t.Context(), catalog.Map{Name: n, Size: 1}, quiet) == nil || s.Remove(n) == nil {
			t.Errorf("%q should be refused", n)
		}
	}
}

func TestHalfFinishedAndWrongSizedFilesDontCount(t *testing.T) {
	s := newStore(t, newMirror(t, serve).URL)
	server, _, _ := s.paths()
	put(t, server, plain[:5000])
	put(t, server+partSuffix, []byte("from a crash"))
	if len(s.Installed([]catalog.Map{aMap()})) != 0 {
		t.Error("a file of the wrong size is not installed")
	}
	if err := s.Install(t.Context(), aMap(), quiet); err != nil {
		t.Fatal(err)
	}
	has(t, server, plain)
	clean(t, s)
}

func TestFreeBytes(t *testing.T) {
	if n, err := FreeBytes(filepath.Join(t.TempDir(), "not", "made", "yet")); err != nil || n <= 0 {
		t.Errorf("%d %v", n, err)
	}
}

func TestRealSources(t *testing.T) {
	m := catalog.Map{Name: "surf_kitsune", SHA1: "41ff"}
	got := []string{}
	for _, f := range New("s", "g").sources {
		got = append(got, f(m))
	}
	if strings.Join(got, " ") != "https://mainr2.fastdl.me/hashed/41ff.bsp.bz2 https://main.fastdl.me/maps/surf_kitsune.bsp.bz2" {
		t.Error(got)
	}
}
