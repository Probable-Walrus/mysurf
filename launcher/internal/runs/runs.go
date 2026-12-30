package runs

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Keep is how many of the latest runs stay for each course and each stage of a map. The fastest one stays too.
const Keep = 20

type Run struct {
	File  string
	When  time.Time
	Track int
	Stage int
	Time  int
}

type Store struct{ data string }

func New(serverDir string) *Store {
	return &Store{filepath.Join(serverDir, "cstrike", "addons", "sourcemod", "data", "localsurf")}
}

var name = regexp.MustCompile(`^(\d{1,12})_(\d{1,3})_(\d{1,3})_(\d{1,9})\.replay$`)

func (s *Store) List(mapName string) ([]Run, error) {
	dir := filepath.Join(s.data, "runs", mapName)
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out []Run
	for _, f := range files {
		p := name.FindStringSubmatch(f.Name())
		if p == nil {
			continue
		}
		var n [4]int
		for i := range n {
			n[i], _ = strconv.Atoi(p[i+1])
		}
		out = append(out, Run{filepath.Join(dir, f.Name()), time.Unix(int64(n[0]), 0), n[1], n[2], n[3]})
	}
	slices.SortFunc(out, func(a, b Run) int {
		return cmp.Or(b.When.Compare(a.When), cmp.Compare(a.Track, b.Track), cmp.Compare(a.Stage, b.Stage), cmp.Compare(a.Time, b.Time))
	})
	return out, err
}

func (s *Store) Latest(mapName string) int64 {
	all, _ := s.List(mapName)
	if i := slices.IndexFunc(all, func(r Run) bool { return r.Track == 0 }); i >= 0 {
		return all[i].When.Unix()
	}
	return 0
}

func (s *Store) Maps() (names []string) {
	dirs, _ := os.ReadDir(filepath.Join(s.data, "runs"))
	for _, d := range dirs {
		names = append(names, d.Name())
	}
	return names
}

// TimersOwn returns the files the timer keeps for its bots: the best run of the main course, and of each stage. Those are from
// before runs were saved, too. Look inside: another map's name can look like a stage.
func (s *Store) TimersOwn(mapName string) []string {
	dir := filepath.Join(filepath.Dir(s.data), "replaybot", "0")
	files, _ := filepath.Glob(filepath.Join(dir, mapName+"_s*.replay"))
	if f := filepath.Join(dir, mapName+".replay"); exists(f) {
		files = append(files, f)
	}
	return files
}

func exists(file string) bool { _, err := os.Stat(file); return err == nil }

func (s *Store) Tidy(mapName string) error {
	all, err := s.List(mapName)
	type course struct{ track, stage int }
	count, best := map[course]int{}, map[course]int{}
	for i, r := range all {
		c := course{r.Track, r.Stage}
		if b, ok := best[c]; !ok || r.Time < all[b].Time {
			best[c] = i
		}
	}
	for i, r := range all {
		c := course{r.Track, r.Stage}
		if count[c]++; count[c] > Keep && best[c] != i {
			err = errors.Join(err, os.Remove(r.File))
		}
	}
	return err
}

func (s *Store) Switched() (on, yes bool) {
	file := filepath.Join(s.data, "runs.txt")
	b, err := os.ReadFile(file)
	if err != nil {
		return false, false
	}
	v := strings.TrimSpace(string(b))
	if v != "0" && v != "1" { // being written right now
		return false, false
	}
	return v == "1", os.Remove(file) == nil
}
