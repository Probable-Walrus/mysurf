package fake

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"surflauncher/contract"
	"surflauncher/internal/catalog"
	"surflauncher/internal/mapstore"
	"surflauncher/internal/settings"
)

const (
	GameDir      = `D:\SteamLibrary\steamapps\common\Counter-Strike Source`
	ServerDir    = `D:\SurfServer`
	OldServerDir = `D:\OldServer`
	MapFile      = `C:\Downloads\surf_my_own_map_b3.bsp.bz2`
)

type Options struct {
	Catalog      *catalog.Catalog
	Dir          string
	Tick         time.Duration
	FirstRun     bool
	NoGame       bool
	FailDownload bool
	Off          []string
}

type Backend struct {
	o   Options
	set *settings.Store
	lib *settings.Library

	mu        sync.Mutex
	s         contract.State
	live      settings.Settings
	work      int
	failNext  bool
	listeners map[chan struct{}]bool
	closed    chan struct{}
}

func New(o Options) (*Backend, error) {
	set, err := settings.Open(o.Dir)
	if err != nil {
		return nil, err
	}
	lib, err := settings.OpenLibrary(o.Dir)
	if err != nil {
		return nil, err
	}
	if err := o.Catalog.OpenCustom(o.Dir); err != nil {
		return nil, err
	}
	b := &Backend{o: o, set: set, lib: lib, failNext: o.FailDownload, listeners: map[chan struct{}]bool{}, closed: make(chan struct{})}
	b.s = contract.State{Run: rand.Text(), Seq: 1, Best: map[string]int{}, Records: map[string]contract.Record{}, NewRuns: []string{}, Installed: map[string]int64{}, FreeBytes: 412e9,
		Setup: contract.Setup{Done: !o.FirstRun, GameDir: GameDir, RecommendedServerDir: ServerDir, Parts: parts(0)}, Updates: contract.Updates{Available: []string{}}}
	if o.NoGame {
		b.s.Setup.GameDir = ""
	}
	if o.FirstRun {
		return b, nil
	}
	b.s.Setup.ServerDir, b.s.Setup.Parts = ServerDir, parts(1)
	b.s.NewRuns = []string{"surf_apollo", "surf_beginner"}
	b.s.Updates.Available = []string{"rngfix"}
	b.s.Best = map[string]int{"surf_beginner": 84530, "surf_borderlands": 127910, "surf_1998": 112380, "surf_ace": 195060, "surf_apollo": 96120, "surf_garden": 281220}
	b.s.Records = map[string]contract.Record{"surf_beginner": {Time: 45885, Player: "Somebody"}, "surf_citypop": {Time: 71220, Player: "Someone with a long name"},
		"surf_kitsune": {Problem: "No WR demo: the only one available doesn't fit our version of this map."}}
	for _, n := range []string{"surf_kitsune", "surf_borderlands", "surf_apollo", "surf_beginner", "surf_citypop", "surf_garden"} {
		if m, ok := o.Catalog.ByName(n); ok {
			b.s.Installed[n] = m.Size
		}
	}
	for _, n := range []string{"surf_garden", "surf_citypop", "surf_kitsune"} {
		if err := lib.SetFavorite(n, true); err != nil {
			return nil, err
		}
	}
	for _, n := range []string{"surf_beginner", "surf_borderlands", "surf_kitsune"} {
		if err := lib.Played(n); err != nil {
			return nil, err
		}
	}
	return b, lib.SetCompleted("surf_aura", true)
}

func parts(p float64) []contract.Part {
	return []contract.Part{{Name: "Game server from Valve", Progress: p}, {Name: "SourceMod and Metamod", Progress: p}, {Name: "Surf timer and movement fixes", Progress: p},
		{Name: "Timer zones for 894 maps", Progress: p}, {Name: "Server settings", Progress: p}}
}

func (b *Backend) Close() { b.abandon(); close(b.closed) }

func (b *Backend) State() contract.State {
	lib := b.lib.Get()
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.s
	s.List = b.o.Catalog.Version()
	s.Settings, s.Recommended = b.set.Get(), settings.Recommended()
	s.RestartNeeded = s.Server != nil && settings.NeedsRestart(b.live, s.Settings)
	s.Favorites, s.Recent, s.Completed = lib.Favorites, lib.Recent, lib.Completed
	if !s.Settings.WorldRecords {
		s.Records = map[string]contract.Record{}
	}
	s.Setup.Parts = append([]contract.Part{}, s.Setup.Parts...)
	s.Installed = map[string]int64{}
	for k, v := range b.s.Installed {
		s.Installed[k] = v
	}
	if s.Job != nil {
		j := *s.Job
		s.Job = &j
	}
	return s
}

func (b *Backend) Subscribe() (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	b.mu.Lock()
	b.listeners[c] = true
	b.mu.Unlock()
	return c, func() { b.mu.Lock(); delete(b.listeners, c); b.mu.Unlock() }
}

func (b *Backend) change(f func(*contract.State)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f(&b.s)
	b.s.Seq++
	for c := range b.listeners {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (b *Backend) abandon() { b.mu.Lock(); b.work++; b.mu.Unlock() }

func (b *Backend) step(work, ticks int, f func(*contract.State)) bool {
	select {
	case <-time.After(time.Duration(ticks) * b.o.Tick):
	case <-b.closed:
		return false
	}
	wanted := false
	b.change(func(s *contract.State) {
		if wanted = b.work == work; wanted {
			f(s)
		}
	})
	return wanted
}

func problem(status int, msg string) error { return &contract.Error{Status: status, Message: msg} }

func (b *Backend) Launch(name string) error {
	m, _ := b.o.Catalog.ByName(name)
	var err error
	var work int
	b.change(func(s *contract.State) {
		if !s.Setup.Done {
			err = problem(http.StatusConflict, "Finish setup first.")
			return
		}
		if s.Job != nil && s.Job.Error == "" {
			err = problem(http.StatusConflict, "A launch is already in progress.")
			return
		}
		b.work++
		work = b.work
		s.Job = &contract.Job{Map: name, Step: contract.StepDownload, Total: m.DownloadSize, Changing: s.Server != nil}
		if s.Installed[name] > 0 {
			s.Job.Step = contract.StepServer
		}
	})
	if err == nil {
		go b.launch(work, m)
	}
	return err
}

func (b *Backend) launch(work int, m catalog.Map) {
	b.mu.Lock()
	have, fail := b.s.Installed[m.Name] > 0, b.failNext
	b.mu.Unlock()
	if !have {
		const chunks = 24
		for i := int64(1); i <= chunks; i++ {
			if fail && i == 6 {
				b.step(work, 1, func(s *contract.State) {
					b.failNext = false
					s.Job.Error, s.Job.Detail = "Couldn't download "+m.Name, "The map mirror didn't answer. Nothing was changed."
				})
				return
			}
			if !b.step(work, 2, func(s *contract.State) { s.Job.Got = m.DownloadSize * i / chunks }) {
				return
			}
		}
		if !b.step(work, 1, func(s *contract.State) { s.Installed[m.Name] = m.Size; s.Job.Step = contract.StepServer }) {
			return
		}
	}
	if !b.step(work, 25, func(s *contract.State) {
		if !s.Job.Changing {
			b.live = b.set.Get()
		}
		s.Job.Step = contract.StepGame
	}) {
		return
	}
	if err := b.lib.Played(m.Name); err != nil {
		fmt.Println("recent maps:", err)
	}
	b.step(work, 20, func(s *contract.State) {
		s.Job = nil
		s.Server = &contract.Server{Map: m.Name, Tick: b.live.Tickrate, Connect: "connect 192.168.1.20:27015", Off: b.o.Off}
	})
}

func (b *Backend) Cancel() error {
	b.change(func(s *contract.State) { b.work++; s.Job = nil })
	return nil
}

func (b *Backend) Dismiss() error {
	b.change(func(s *contract.State) {
		if s.Job != nil && s.Job.Error != "" {
			s.Job = nil
		}
	})
	return nil
}

func (b *Backend) Stop() error {
	b.change(func(s *contract.State) { b.work++; s.Job, s.Server = nil, nil })
	return nil
}

func (b *Backend) Restart() error {
	b.mu.Lock()
	srv, busy := b.s.Server, b.s.Job != nil && b.s.Job.Error == ""
	b.mu.Unlock()
	if srv == nil {
		return problem(http.StatusConflict, "The server isn't running.")
	}
	if busy {
		return problem(http.StatusConflict, "A launch is already in progress.")
	}
	b.Stop()
	return b.Launch(srv.Map)
}

func (b *Backend) SaveSettings(s settings.Settings) error { return b.saved(b.set.Save(s)) }
func (b *Backend) SetFavorite(n string, on bool) error    { return b.saved(b.lib.SetFavorite(n, on)) }
func (b *Backend) SetCompleted(n string, on bool) error   { return b.saved(b.lib.SetCompleted(n, on)) }

func (b *Backend) SetProperties(n string, tier, maxVelocity int) error {
	return b.saved(b.o.Catalog.SetProperties(n, tier, maxVelocity))
}
func (b *Backend) SetPicture(n string, jpeg []byte) error {
	return b.saved(b.o.Catalog.SetPicture(n, jpeg))
}

func (b *Backend) Seen(n string) error {
	b.change(func(s *contract.State) {
		s.NewRuns = slices.DeleteFunc(slices.Clone(s.NewRuns), func(x string) bool { return x == n })
	})
	return nil
}

func (b *Backend) saved(err error) error {
	if err == nil {
		b.change(func(*contract.State) {})
	}
	return err
}

func (b *Backend) RemoveMap(n string) (err error) {
	b.change(func(s *contract.State) {
		if s.Server != nil && s.Server.Map == n || s.Job != nil && s.Job.Map == n {
			err = problem(http.StatusConflict, n+" is in use.")
			return
		}
		if err = b.o.Catalog.RemoveCustom(n); err == nil {
			delete(s.Installed, n)
		}
	})
	return err
}

func (b *Backend) ImportMap(path string) (string, error) {
	path = strings.ReplaceAll(path, `\`, "/") // so that Windows paths work on Linux
	name, err := mapstore.NameOf(path)
	var p *mapstore.Problem
	if errors.As(err, &p) {
		return "", problem(http.StatusConflict, p.Detail)
	}
	if _, ok := b.o.Catalog.ByName(name); ok {
		return "", problem(http.StatusConflict, name+" is already in the list.")
	}
	b.change(func(s *contract.State) {
		if !s.Setup.Done {
			err = problem(http.StatusConflict, "Finish setup first.")
			return
		}
		s.Importing = true
	})
	if err != nil {
		return "", err
	}
	defer b.change(func(s *contract.State) { s.Importing = false })
	time.Sleep(30 * b.o.Tick)
	if name == "other_game" {
		return "", problem(http.StatusConflict, "That map was made for another game. Counter-Strike: Source can't load it.")
	}
	m := catalog.Map{Name: name, Size: 84e6}
	b.change(func(s *contract.State) {
		if err = b.o.Catalog.Add(m); err == nil {
			s.Installed[name] = m.Size
		}
	})
	return name, err
}

func (b *Backend) Analyze(name string) (contract.Analysis, error) {
	m, _ := b.o.Catalog.ByName(name)
	s := b.State()
	if !s.Setup.Done {
		return contract.Analysis{}, problem(http.StatusConflict, "Finish setup first.")
	}
	return analyze(m, s.Best[name], s.Records[name].Time), nil
}

func (b *Backend) Mesh(name string) ([]byte, error) {
	m, _ := b.o.Catalog.ByName(name)
	if b.State().Installed[name] == 0 {
		return nil, problem(http.StatusConflict, "Launch the map once to see it here.")
	}
	return drawing(m), nil
}

func (b *Backend) UpdatePlugins() error {
	b.change(func(s *contract.State) { s.Updates = contract.Updates{Available: []string{}, CanUndo: true} })
	return nil
}

func (b *Backend) Uninstall() error {
	b.change(func(s *contract.State) { s.Server, s.Job, s.Removed = nil, nil, true })
	return nil
}

func (b *Backend) UndoPlugins() error {
	b.change(func(s *contract.State) { s.Updates = contract.Updates{Available: []string{"rngfix"}} })
	return nil
}

func (b *Backend) CheckFolder(kind, path string) (contract.Folder, error) {
	p := strings.TrimRight(strings.TrimSpace(path), `\/`)
	if kind == contract.GameFolder {
		switch {
		case p == "":
			return contract.Folder{Message: "Choose a folder to continue."}, nil
		case strings.HasSuffix(strings.ToLower(p), "counter-strike source"):
			return contract.Folder{OK: true, Message: "Counter-Strike: Source is installed here."}, nil
		}
		return contract.Folder{Message: "Counter-Strike: Source isn't in this folder."}, nil
	}
	switch {
	case len(p) < 4 || p[1:3] != `:\`:
		return contract.Folder{Message: `Use a full path, such as D:\SurfServer.`}, nil
	case strings.EqualFold(p, OldServerDir):
		return contract.Folder{Message: "Choose a new or empty folder. This one already has other files in it."}, nil
	}
	return contract.Folder{OK: true, Message: "There is enough space here.", FreeBytes: 412e9}, nil
}

func (b *Backend) Browse(kind string) (string, error) {
	switch kind {
	case contract.GameFolder:
		return GameDir, nil
	case contract.MapFile:
		return MapFile, nil
	}
	return ServerDir, nil
}

func (b *Backend) Install(gameDir, serverDir string) error {
	game, _ := b.CheckFolder(contract.GameFolder, gameDir)
	server, _ := b.CheckFolder(contract.ServerFolder, serverDir)
	for _, f := range []contract.Folder{game, server} {
		if !f.OK {
			return problem(http.StatusUnprocessableEntity, f.Message)
		}
	}
	var err error
	var work int
	b.change(func(s *contract.State) {
		if s.Setup.Installing || s.Job != nil || s.Server != nil {
			err = problem(http.StatusConflict, "Stop the server first.")
			return
		}
		b.work++
		work = b.work
		s.Setup.Installing, s.Setup.Done, s.Setup.Error, s.Setup.GameDir, s.Setup.ServerDir, s.Setup.Parts = true, false, "", gameDir, serverDir, parts(0)
	})
	if err != nil {
		return err
	}
	go func() {
		for i, n := range []int{30, 8, 8, 6, 4} {
			for k := 1; k <= n; k++ {
				if !b.step(work, 1, func(s *contract.State) { s.Setup.Parts[i].Progress = float64(k) / float64(n) }) {
					return
				}
			}
		}
		b.step(work, 1, func(s *contract.State) { s.Setup.Installing, s.Setup.Done = false, true })
	}()
	return nil
}

func (b *Backend) Diagnostics() (string, error) {
	s := b.State()
	return fmt.Sprintf("MySurf (pretend backend)\nGame: %s\nServer: %s\nTickrate: %d\nMaps installed: %d\n", s.Setup.GameDir, s.Setup.ServerDir, s.Settings.Tickrate, len(s.Installed)), nil
}
