// Package records gets a map's best published run from Momentum Mod for the WR bot. A run is only used if it fits our
// version of the map (check.go).
//
// Files in the server's data/localsurf/wr: <map>.json for the app, <map>-66.replay and <map>-100.replay for the bot,
// <map>.txt with the reason if there is no run.
package records

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"surflauncher/contract"
	"surflauncher/internal/bsp"
	"surflauncher/internal/catalog"
	"surflauncher/internal/momentum"
	"surflauncher/internal/replay"
	"surflauncher/internal/zones"
)

const (
	DoesntFit  = "No WR demo: the only one available doesn't fit our version of this map."
	None       = "No WR demo: nobody has published one for this map."
	Unreadable = "No WR demo: it couldn't be read."
	NotNow     = "No WR demo: it couldn't be downloaded. MySurf tries again next launch."
	NoZones    = "No WR demo: this map has no timer zones."
)

const (
	judge     = 3 // raise it when check or momentum.Read changes, so that all runs are judged again
	again     = 24 * time.Hour
	maxAnswer = 4 << 20
	maxRun    = 64 << 20
)

var tickrates = []int{66, 100}

type Record = contract.Record

type saved struct {
	Record
	Source  string    `json:"source"`
	Run     string    `json:"run"`
	Refused string    `json:"refused"`
	Date    time.Time `json:"date"`
	Map     string    `json:"map"`
	Zones   string    `json:"zones"`
	Checker int       `json:"checker"`
	Looked  time.Time `json:"looked"`
}

type Store struct {
	server string

	api    string
	client *http.Client
	now    func() time.Time
}

func New(serverDir string) *Store {
	s := &Store{server: serverDir, api: "https://api.momentum-mod.org/v1", now: time.Now}
	s.client = &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New("too many redirects")
		}
		return s.allowed(next.URL)
	}}
	return s
}

func (s *Store) UseAPI(url string) *Store {
	s.api = url
	return s
}

func (s *Store) dir() string {
	return filepath.Join(s.server, "cstrike", "addons", "sourcemod", "data", "localsurf", "wr")
}

func (s *Store) file(name, end string) string { return filepath.Join(s.dir(), name+end) }

func (s *Store) Run(name string) string {
	if f := s.file(name, "-66.replay"); s.read(name).Time > 0 {
		return f
	}
	return ""
}

func (s *Store) All() map[string]Record {
	out := map[string]Record{}
	list, _ := filepath.Glob(filepath.Join(s.dir(), "*.json"))
	for _, f := range list {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		if r := s.read(name); r.Time > 0 || r.Problem != "" {
			out[name] = r.Record
		}
	}
	return out
}

func (s *Store) read(name string) (r saved) {
	b, err := os.ReadFile(s.file(name, ".json"))
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Print("saved record: ", err)
		}
		return saved{}
	}
	return r
}

// Update gets a map's best run if there is a newer one than we have. Momentum is asked at most once a day for a map.
// The map must be installed, and its zones in the timer's database. An error is only for the log: what the user should know is saved.
func (s *Store) Update(ctx context.Context, m catalog.Map, mapFile string) error {
	zs, zoneHash, err := zones.Of(zones.File(s.server), m.Name)
	if err != nil {
		return err
	}
	old := s.read(m.Name)
	if old.Map != m.SHA1 || old.Zones != zoneHash || old.Checker != judge {
		old = saved{Map: m.SHA1, Zones: zoneHash, Checker: judge}
	} else if since := s.now().Sub(old.Looked); since >= 0 && since < again && s.complete(m.Name, old) {
		return nil
	}
	if old.Time > 0 && !s.complete(m.Name, old) {
		old.Record, old.Run = Record{}, ""
	}
	if !zones.Complete(zs)[m.Name] {
		old.Record, old.Looked = Record{Problem: NoZones}, s.now()
		return s.save(m.Name, old, nil)
	}

	best, theirName, err := s.best(ctx, m.Name)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.Join(err, s.failed(m.Name, old, NotNow))
	}
	if best == nil {
		old.Looked, old.Refused = s.now(), ""
		return s.failed(m.Name, old, None)
	}
	if best.ReplayHash == old.Run || best.ReplayHash == old.Refused {
		old.Looked = s.now()
		return s.save(m.Name, old, nil)
	}
	b, err := s.get(ctx, best.DownloadURL, maxRun)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.Join(err, s.failed(m.Name, old, NotNow))
	}
	refuse := func(why string, err error) error {
		old.Looked, old.Refused = s.now(), best.ReplayHash
		return errors.Join(fmt.Errorf("the run of %s is not used: %w", m.Name, err), s.failed(m.Name, old, why))
	}
	run, err := momentum.ReadContext(ctx, b)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return refuse(Unreadable, err)
	}
	if run.When.Year() < 2000 || run.When.Year() > 2100 { // the timer keeps it in 32 bits, and JSON needs four digits
		run.When = time.Unix(0, 0).UTC()
	}
	if run.Map != theirName || math.Abs(run.Time-best.Time) > 0.1 {
		return refuse(Unreadable, fmt.Errorf("it is of %s in %.2f s, not %.2f", run.Map, run.Time, best.Time))
	}
	world, err := bsp.Open(mapFile)
	if err != nil {
		return refuse(Unreadable, err)
	}
	f, err := check(ctx, run, world, zs)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return refuse(DoesntFit, err)
	}
	r := convert(run, f, m.Name)
	old.Record = Record{Time: int(math.Round(float64(r.Seconds) * 1000)), Player: tidy(best.User.Alias)}
	old.Source, old.Run, old.Refused, old.Date, old.Looked = "Momentum Mod", best.ReplayHash, "", run.When, s.now()
	return s.save(m.Name, old, r)
}

func (s *Store) complete(name string, r saved) bool {
	if r.Time == 0 {
		return r.Problem != "" && r.Problem != NotNow
	}
	for _, t := range tickrates {
		if _, err := os.Stat(s.file(name, fmt.Sprintf("-%d.replay", t))); err != nil {
			return false
		}
	}
	return true
}

func (s *Store) failed(name string, r saved, why string) error {
	if r.Time == 0 {
		r.Record = Record{Problem: why}
	}
	return s.save(name, r, nil)
}

func (s *Store) save(name string, r saved, run *replay.Replay) error {
	if err := os.MkdirAll(s.dir(), 0o755); err != nil {
		return err
	}
	if run != nil {
		for _, t := range tickrates {
			q := run
			if t != 66 { // the game's own 66 is 66.67, which is what Momentum runs at
				q = run.At(t)
			}
			if err := replaceFile(s.file(name, fmt.Sprintf("-%d.replay", t)), q.Write); err != nil {
				return err
			}
		}
	}
	if r.Time == 0 {
		for _, t := range tickrates {
			os.Remove(s.file(name, fmt.Sprintf("-%d.replay", t)))
		}
		if err := replaceFile(s.file(name, ".txt"), func(w io.Writer) error { _, err := io.WriteString(w, r.Problem+"\n"); return err }); err != nil {
			return err
		}
	} else {
		os.Remove(s.file(name, ".txt"))
	}
	return replaceFile(s.file(name, ".json"), func(w io.Writer) error { return json.NewEncoder(w).Encode(r) })
}

func replaceFile(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(write(f), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type published struct {
	Time        float64 `json:"time"`
	ReplayHash  string  `json:"replayHash"`
	DownloadURL string  `json:"downloadURL"`
	User        struct {
		Alias string `json:"alias"`
	} `json:"user"`
}

// best finds the fastest run of the main course in the normal style, and Momentum's name for the map. Momentum has many
// maps under a name with one part less than ours (_fix, _ksf, _njv) and a few with one more; those are tried too.
func (s *Store) best(ctx context.Context, name string) (*published, string, error) {
	ids := map[string]int{}
	for _, q := range []string{name, shorter(name)} {
		if q == "" {
			continue
		}
		var list struct {
			Data []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"data"`
		}
		if err := s.ask(ctx, "/maps?take=100&search="+url.QueryEscape(q), &list); err != nil {
			return nil, "", err
		}
		for _, m := range list.Data {
			if m.Name == name || akin(m.Name, name) {
				ids[m.Name] = m.ID
			}
		}
		if _, same := ids[name]; same {
			break
		}
	}
	names := slices.Sorted(maps.Keys(ids))
	slices.SortStableFunc(names, func(a, b string) int { return rank(a, name) - rank(b, name) })
	for _, n := range names[:min(len(names), 3)] {
		if run, err := s.top(ctx, ids[n]); err != nil || run != nil {
			return run, n, err
		}
	}
	return nil, "", nil
}

func shorter(name string) string {
	i := strings.LastIndexByte(name, '_')
	if i < 0 || !strings.Contains(name[:i], "_") {
		return ""
	}
	return name[:i]
}

func akin(a, b string) bool {
	return a != b && (strings.HasPrefix(a, b+"_") || strings.HasPrefix(b, a+"_"))
}

func rank(theirs, ours string) int {
	switch {
	case theirs == ours:
		return 0
	case len(theirs) < len(ours):
		return 1
	}
	return 2
}

func (s *Store) top(ctx context.Context, id int) (*published, error) {
	var runs struct {
		Data []published `json:"data"`
	}
	const surf, main, normal = 1, 0, 0
	err := s.ask(ctx, fmt.Sprintf("/maps/%d/leaderboard?gamemode=%d&trackType=%d&trackNum=1&style=%d&take=1", id, surf, main, normal), &runs)
	if errors.Is(err, errMissing) {
		return nil, nil
	}
	if err != nil || len(runs.Data) == 0 {
		return nil, err
	}
	if r := runs.Data[0]; r.ReplayHash != "" && r.DownloadURL != "" {
		return &r, nil
	}
	return nil, errors.New("Momentum's answer has no run in it")
}

var errMissing = errors.New("not found")

func (s *Store) ask(ctx context.Context, path string, to any) error {
	b, err := s.get(ctx, s.api+path, maxAnswer)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, to); err != nil {
		return fmt.Errorf("Momentum's answer: %w", err)
	}
	return nil
}

// get only goes to Momentum's own servers, wherever an answer or a redirect may point.
func (s *Store) get(ctx context.Context, address string, most int64) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	if err := s.allowed(u); err != nil {
		return nil, err
	}
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	q.Header.Set("User-Agent", "SurfLauncher")
	res, err := s.client.Do(q)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s: %w", u.Path, errMissing)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", u.Path, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err == nil && int64(len(b)) > most {
		err = fmt.Errorf("%s: more than %d bytes", u.Path, most)
	}
	return b, err
}

const (
	inJump, inDuck, inForward, inBack, inLeft, inRight = 1 << 1, 1 << 2, 1 << 3, 1 << 4, 1 << 9, 1 << 10
	fullSpeed                                          = 400
	lead                                               = 2.0
)

func convert(run *momentum.Run, f fits, name string) *replay.Replay {
	first := max(0, f.start-int(lead/run.Interval))
	// What comes after the finish was never held against our map, and a file can have any amount of it.
	last := min(len(run.Ticks), f.finish+int(lead/run.Interval))
	r := &replay.Replay{Map: name, Seconds: float32(float64(f.finish-f.start) * run.Interval), Tickrate: float32(1 / run.Interval), When: run.When,
		Pre: f.start - first, Post: last - f.finish}
	stage, next := int32(1), f.stages
	for i := first; i < last; i++ {
		for len(next) > 0 && next[0].Tick <= i {
			stage, next = int32(next[0].Number), next[1:]
		}
		t := run.Ticks[i]
		fr := replay.Frame{Pos: t.Pos, Pitch: t.Pitch, Yaw: t.Yaw, Flags: int32(t.Flags & (onGround | ducking)), MoveType: replay.Walk, Stage: stage,
			Buttons: t.Buttons & (inJump | inDuck | inForward | inBack | inLeft | inRight)}
		if t.Flags&ducking != 0 {
			fr.Buttons |= inDuck
		}
		key := func(plus, minus int32) (v int32) {
			if fr.Buttons&plus != 0 {
				v += fullSpeed
			}
			if fr.Buttons&minus != 0 {
				v -= fullSpeed
			}
			return v
		}
		fr.Move = key(inForward, inBack)&0xffff | key(inRight, inLeft)<<16
		r.Frames = append(r.Frames, fr)
	}
	return r
}

func (s *Store) allowed(u *url.URL) error {
	if own, err := url.Parse(s.api); err == nil && u.Scheme == own.Scheme && u.Host == own.Host {
		return nil
	}
	if u.Scheme == "https" && strings.HasSuffix(u.Host, ".momentum-mod.org") {
		return nil
	}
	return fmt.Errorf("%s://%s is not Momentum's", u.Scheme, u.Host)
}

func tidy(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)
	if r := []rune(name); len(r) > 64 {
		name = string(r[:64])
	}
	return name
}
