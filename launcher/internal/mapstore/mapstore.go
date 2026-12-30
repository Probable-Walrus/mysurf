// Package mapstore downloads, checks and unpacks maps for the server and shares them with the game: a hard link, so a
// map takes up space once, or a copy on another drive. The game refuses to join with a different version of a map.
package mapstore

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"surflauncher/internal/catalog"
	"surflauncher/internal/jsonfile"
)

const (
	partSuffix  = ".surfpart"  // half-finished files; always safe to delete
	asideSuffix = ".set-aside" // another version the game had; put back by Remove
	placedName  = "surf-launcher-maps.json"
	spare       = int64(200e6)
	mirrorHash  = "https://mainr2.fastdl.me/hashed/"
	mirrorNames = "https://main.fastdl.me/maps/"
)

type Problem struct {
	Detail string
	Err    error
}

func (p *Problem) Error() string {
	if p.Err == nil {
		return p.Detail
	}
	return p.Detail + " (" + p.Err.Error() + ")"
}
func (p *Problem) Unwrap() error { return p.Err }

type Store struct {
	serverDir, gameDir string
	mu                 sync.Mutex

	sources          []func(catalog.Map) string
	client           *http.Client
	link             func(from, to string) error
	free             func(dir string) (int64, error)
	retryWait, stall time.Duration
}

func New(serverDir, gameDir string) *Store {
	return &Store{serverDir: serverDir, gameDir: gameDir,
		sources: []func(catalog.Map) string{
			// By hash is exact. By name is the mirror's main copy, which is another version for about 60 KSF maps; the check catches those.
			func(m catalog.Map) string { return mirrorHash + m.SHA1 + ".bsp.bz2" },
			func(m catalog.Map) string { return mirrorNames + m.Name + ".bsp.bz2" },
		},
		client: &http.Client{}, link: os.Link, free: FreeBytes, retryWait: 2 * time.Second, stall: 30 * time.Second}
}

func (s *Store) UseMirror(url string) *Store {
	s.sources = []func(catalog.Map) string{func(m catalog.Map) string { return url + "/" + m.Name }}
	s.retryWait = time.Millisecond
	return s
}

func (s *Store) File(name string) string { return s.serverFile(name) }

func (s *Store) serverFile(name string) string {
	return filepath.Join(s.serverDir, "cstrike", "maps", name+".bsp")
}

func (s *Store) gameFiles(name string) []string {
	return []string{filepath.Join(s.gameDir, "cstrike", "download", "maps", name+".bsp"), filepath.Join(s.gameDir, "cstrike", "maps", name+".bsp")}
}

var nameRE = regexp.MustCompile(`^[a-z0-9_\-][a-z0-9_.\-]*$`)

func checkName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("not a map name: %q", name)
	}
	return nil
}

func (s *Store) Installed(maps []catalog.Map) map[string]int64 {
	out := map[string]int64{}
	for _, m := range maps {
		if sizeOf(s.serverFile(m.Name)) == m.Size {
			out[m.Name] = m.Size
		}
	}
	return out
}

func (s *Store) Install(ctx context.Context, m catalog.Map, progress func(got, total int64)) error {
	if err := checkName(m.Name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	server, games := s.serverFile(m.Name), s.gameFiles(m.Name)
	if sizeOf(server) != m.Size {
		if err := s.fill(ctx, m, server, games, progress); err != nil {
			return err
		}
	}
	if err := s.share(server, games, m); err != nil {
		return err
	}
	return ctx.Err()
}

func (s *Store) share(server string, games []string, m catalog.Map) error {
	shared := false
	for _, g := range games {
		switch {
		case sizeOf(g) < 0:
		case sameContent(server, g, m):
			shared = true
		default:
			if err := s.setAside(g); err != nil {
				return &Problem{"The game has another version of this map and it can't be moved. Close the game and try again.", err}
			}
		}
	}
	if !shared {
		err := s.place(server, games[0])
		if err == nil {
			err = s.remember(games[0], &placedCopy{games[0], m.Size, m.SHA1})
		}
		if err != nil {
			return &Problem{"Couldn't put the map in the game's folder.", err}
		}
	}
	return nil
}

// setAside moves another version out of the game's way. A copy this app made itself is simply deleted. Anything else is kept,
// and never on top of a file that was set aside before: that one is the user's original.
func (s *Store) setAside(g string) error {
	if s.madeByUs(g) {
		if err := os.Remove(g); err != nil {
			return err
		}
		return s.remember(g, nil)
	}
	aside := g + asideSuffix
	for n := 2; exists(aside); n++ {
		aside = g + asideSuffix + "-" + strconv.Itoa(n)
	}
	return os.Rename(g, aside)
}

// placedCopy is a file in one of the game's folders that this app put there. Only those are ever deleted again: a map the game
// already had, or one the user imported from there, is theirs, also when the server shares the same file.
type placedCopy struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	SHA1 string `json:"sha1"`
}

func (s *Store) placed() []placedCopy {
	var list []placedCopy
	if jsonfile.Read(filepath.Join(s.serverDir, placedName), &list) != nil {
		return nil
	}
	return list
}

func (s *Store) madeByUs(game string) bool {
	for _, c := range s.placed() {
		if strings.EqualFold(c.Path, game) {
			return c.SHA1 != "" && sizeOf(game) == c.Size && hashOf(game) == c.SHA1
		}
	}
	return false
}

func (s *Store) remember(game string, c *placedCopy) error {
	old := s.placed()
	list := slices.DeleteFunc(slices.Clone(old), func(c placedCopy) bool { return strings.EqualFold(c.Path, game) })
	if c == nil && len(list) == len(old) {
		return nil
	}
	if c != nil {
		list = append(list, *c)
	}
	return jsonfile.Write(filepath.Join(s.serverDir, placedName), list)
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func (s *Store) fill(ctx context.Context, m catalog.Map, server string, games []string, progress func(got, total int64)) error {
	if err := os.MkdirAll(filepath.Dir(server), 0o755); err != nil {
		return &Problem{"Couldn't create the server's map folder.", err}
	}
	for _, g := range games {
		if sizeOf(g) == m.Size && hashOf(g) == m.SHA1 {
			if err := s.place(g, server); err != nil {
				return &Problem{"Couldn't put the map in the server's folder.", err}
			}
			return nil
		}
	}
	if m.Kind == catalog.Custom {
		return &Problem{Detail: "Its file is gone, and MySurf can't download a map you imported. Remove it under Settings, Storage, and import it again."}
	}
	if err := s.checkSpace(m.Size); err != nil {
		return err
	}
	part := server + partSuffix
	defer os.Remove(part) // does nothing once renamed
	var first error
	for _, url := range s.sources {
		err := s.download(ctx, url(m), m, part, progress)
		if err == nil {
			if err := os.Rename(part, server); err != nil {
				return &Problem{"Couldn't save the map. Stop the server and try again.", err}
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if first == nil {
			first = err
		}
	}
	return first
}

func (s *Store) checkSpace(size int64) error {
	dirs := []string{s.serverDir}
	if !strings.EqualFold(filepath.VolumeName(s.serverDir), filepath.VolumeName(s.gameDir)) {
		dirs = append(dirs, s.gameDir)
	}
	for _, d := range dirs {
		// When the free space can't be read, go on: writing will fail if it really is full.
		if n, err := s.free(d); err == nil && n < size+spare {
			return &Problem{Detail: fmt.Sprintf("There isn't enough space in %s. This map needs %d MB, plus some to spare.", d, (size+999999)/1e6)}
		}
	}
	return nil
}

func (s *Store) Remove(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	server, games := s.serverFile(name), s.gameFiles(name)
	inUse := func(err error) error {
		return &Problem{"The map is in use. Close the game and stop the server, then try again.", err}
	}
	if s.madeByUs(games[0]) {
		if err := os.Remove(games[0]); err != nil {
			return inUse(err)
		}
	}
	if err := s.remember(games[0], nil); err != nil {
		return &Problem{"The server folder can't be written to.", err}
	}
	if err := os.Remove(server); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return inUse(err)
	}
	for _, g := range games {
		if sizeOf(g) < 0 && sizeOf(g+asideSuffix) >= 0 {
			if err := os.Rename(g+asideSuffix, g); err != nil {
				return inUse(err)
			}
		}
	}
	return nil
}

func (s *Store) place(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	part := to + partSuffix
	os.Remove(part)
	defer os.Remove(part)
	if s.link(from, part) != nil {
		if err := copyFile(from, part); err != nil {
			return err
		}
	}
	return os.Rename(part, to)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); err == nil {
		err = e
	}
	return err
}

func sameContent(server, game string, m catalog.Map) bool {
	a, err1 := os.Stat(server)
	b, err2 := os.Stat(game)
	if err1 != nil || err2 != nil || b.Size() != m.Size {
		return false
	}
	if os.SameFile(a, b) {
		return true
	}
	want := m.SHA1
	if want == "" {
		want = hashOf(server)
	}
	return want != "" && hashOf(game) == want
}

func sizeOf(p string) int64 {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return -1
	}
	return st.Size()
}

func hashOf(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func FreeBytes(dir string) (int64, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	for {
		if _, err := os.Stat(dir); err == nil {
			return freeBytes(dir)
		}
		up := filepath.Dir(dir)
		if up == dir {
			return 0, fmt.Errorf("no such drive: %s", dir)
		}
		dir = up
	}
}
