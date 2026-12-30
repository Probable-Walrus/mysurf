package settings

import (
	"maps"
	"path/filepath"
	"slices"
	"sync"

	"surflauncher/internal/jsonfile"
)

const maxRecent = 20

type LibraryData struct {
	Favorites []string `json:"favorites"`
	Recent    []string `json:"recent"`
	Completed []string `json:"completed"`
	// The latest run of each map that was there when its analytics were opened, in seconds since 1970.
	Analyzed map[string]int64 `json:"analyzed"`
}

type Library struct {
	mu   sync.Mutex
	file string
	now  LibraryData
}

func OpenLibrary(dir string) (*Library, error) {
	l := &Library{file: filepath.Join(dir, "library.json")}
	err := jsonfile.Read(l.file, &l.now)
	return l, err
}

func (l *Library) Get() LibraryData {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now.copy()
}

func (d LibraryData) copy() LibraryData {
	c := func(s []string) []string { return append([]string{}, s...) }
	return LibraryData{c(d.Favorites), c(d.Recent), c(d.Completed), maps.Clone(d.Analyzed)}
}

func (l *Library) SetFavorite(name string, on bool) error {
	return l.change(func(d *LibraryData) { d.Favorites = with(d.Favorites, name, on) })
}

func (l *Library) SetCompleted(name string, on bool) error {
	return l.change(func(d *LibraryData) { d.Completed = with(d.Completed, name, on) })
}

func (l *Library) Played(name string) error {
	return l.change(func(d *LibraryData) {
		d.Recent = append([]string{name}, with(d.Recent, name, false)...)
		d.Recent = d.Recent[:min(len(d.Recent), maxRecent)]
	})
}

func (l *Library) SetAnalyzed(name string, latest int64) error {
	return l.change(func(d *LibraryData) {
		if d.Analyzed == nil {
			d.Analyzed = map[string]int64{}
		}
		d.Analyzed[name] = latest
	})
}

func (l *Library) change(f func(*LibraryData)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.now.copy()
	f(&next)
	if err := jsonfile.Write(l.file, next); err != nil {
		return err
	}
	l.now = next
	return nil
}

func with(list []string, name string, on bool) []string {
	if !on {
		return slices.DeleteFunc(slices.Clone(list), func(s string) bool { return s == name })
	}
	if slices.Contains(list, name) {
		return list
	}
	return append(slices.Clone(list), name)
}
