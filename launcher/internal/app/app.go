package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"surflauncher/contract"
	"surflauncher/internal/catalog"
	"surflauncher/internal/gameserver"
	"surflauncher/internal/mapstore"
	"surflauncher/internal/records"
	"surflauncher/internal/runs"
	"surflauncher/internal/serverpack"
	"surflauncher/internal/settings"
	"surflauncher/internal/setup"
	"surflauncher/internal/steam"
	"surflauncher/internal/zones"
)

type Options struct {
	Catalog *catalog.Catalog
	Dir     string
	Pack    *serverpack.Pack

	OpenGame func(address string) error
	Browse   func(title, start string) (string, error)
	PickMap  func(title string) (string, error)

	FindGame     func() (string, bool)
	JoinWait     time.Duration
	RefreshTimes time.Duration
	NewMaps      func(serverDir, gameDir string) *mapstore.Store
	NewRecords   func(serverDir string) *records.Store
	NewServer    func(dir string, changed func()) *gameserver.Server
	NewInstaller func(dir string, pack *serverpack.Pack) *setup.Installer
}

type folders struct {
	Game   string `json:"game"`
	Server string `json:"server"`
}

type place struct {
	folders
	maps   *mapstore.Store
	wrs    *records.Store
	runs   *runs.Store
	server *gameserver.Server
	setup  *setup.Installer
}

type job struct {
	ctx    context.Context
	cancel context.CancelFunc
}

type Backend struct {
	o   Options
	set *settings.Store
	lib *settings.Library
	ctx context.Context
	end context.CancelFunc

	busy     sync.Mutex // held during slow work. Never take it while holding mu
	closing  sync.Once
	saving   sync.Mutex
	applying sync.Mutex
	looking  sync.Mutex
	behind   sync.WaitGroup

	drawing sync.Mutex // protects the next two
	drawn   string
	mesh    []byte

	mu          sync.Mutex // protects everything below
	s           contract.State
	at          *place
	job         *job
	stopping    bool // the page shows the server as off, but it still has to be stopped
	latest      map[string]int64
	live        settings.Settings
	off         []string
	leaving     bool          // Uninstall has begun
	gone        chan struct{} // closed when it is done
	ownVelocity bool          // the running map has a max velocity we sent, not the one from the timer's database
	triedUpdate string        // versions for which updating the server didn't help, so it isn't done on every launch
	listeners   map[chan struct{}]bool
}

func New(o Options) (*Backend, error) {
	if o.FindGame == nil {
		o.FindGame = steam.FindGame
	}
	if o.NewMaps == nil {
		o.NewMaps = mapstore.New
	}
	if o.NewRecords == nil {
		o.NewRecords = records.New
	}
	if o.NewServer == nil {
		o.NewServer = gameserver.New
	}
	if o.NewInstaller == nil {
		o.NewInstaller = setup.New
	}
	if o.JoinWait == 0 {
		o.JoinWait = time.Minute
	}
	if o.RefreshTimes == 0 {
		o.RefreshTimes = 10 * time.Second
	}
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
	b := &Backend{o: o, set: set, lib: lib, listeners: map[chan struct{}]bool{}, gone: make(chan struct{})}
	b.ctx, b.end = context.WithCancel(context.Background())
	b.s = contract.State{Run: rand.Text(), Seq: 1, Best: map[string]int{}, Records: map[string]contract.Record{}, Installed: map[string]int64{},
		Setup: contract.Setup{Parts: parts(0)}, Updates: contract.Updates{Available: []string{}}}

	var f folders
	if j, err := os.ReadFile(b.foldersFile()); err == nil {
		if err := json.Unmarshal(j, &f); err != nil {
			log.Print("folders.json is damaged, so setup starts again: ", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	game, ok := steam.CheckGame(f.Game)
	if !ok {
		game, ok = o.FindGame()
	}
	if ok {
		b.s.Setup.GameDir = game
		b.s.Setup.RecommendedServerDir = recommended(game)
	} else {
		b.s.Setup.RecommendedServerDir = recommended(o.Dir)
	}
	b.s.Setup.ServerDir = f.Server
	if ok && f.Server != "" {
		b.use(folders{Game: game, Server: f.Server})
		b.s.Setup.Done = b.at.setup.Done()
		if b.s.Setup.Done {
			b.s.Setup.Parts = parts(1)
		}
		b.look()
	}
	return b, nil
}

func recommended(near string) string {
	return filepath.Join(filepath.VolumeName(near)+string(filepath.Separator), "SurfServer")
}

func parts(p float64) (out []contract.Part) {
	for _, n := range setup.PartNames {
		out = append(out, contract.Part{Name: n, Progress: p})
	}
	return out
}

func (b *Backend) foldersFile() string { return filepath.Join(b.o.Dir, "folders.json") }

func (b *Backend) use(f folders) {
	at := &place{folders: f, maps: b.o.NewMaps(f.Server, f.Game), wrs: b.o.NewRecords(f.Server), runs: runs.New(f.Server), setup: b.o.NewInstaller(f.Server, b.o.Pack)}
	at.server = b.o.NewServer(f.Server, func() { b.serverChanged(at) })
	b.mu.Lock()
	b.at = at
	b.mu.Unlock()
}

func (b *Backend) look() {
	b.mu.Lock()
	at := b.at
	b.mu.Unlock()
	if at == nil {
		return
	}
	installed := at.maps.Installed(b.o.Catalog.Maps())
	free, err := mapstore.FreeBytes(at.Server)
	if err != nil {
		log.Print("free space: ", err)
	}
	up := contract.Updates{Available: []string{}, CanUndo: at.setup.CanUndo()}
	if at.setup.UpdateAvailable() {
		up.Available = []string{"surf plugins"}
	}
	wrs := at.wrs.All()
	b.change(func(s *contract.State) {
		up.Busy = s.Updates.Busy
		s.Installed, s.FreeBytes, s.Updates, s.Records = installed, free, up, wrs
	})
	b.lookAtSwitch(at)
	b.lookAtTimes(at)
	b.mu.Lock()
	b.latest = nil
	b.mu.Unlock()
	b.lookAtRuns(at, at.runs.Maps()...)
}

func (b *Backend) lookAtRuns(at *place, names ...string) {
	found := map[string]int64{}
	for _, n := range names {
		if when := at.runs.Latest(n); when > 0 {
			found[n] = when
		}
	}
	b.mu.Lock()
	next := maps.Clone(b.latest)
	if next == nil {
		next = map[string]int64{}
	}
	maps.Copy(next, found)
	same := b.at != at || maps.Equal(next, b.latest)
	b.mu.Unlock()
	if !same {
		b.change(func(*contract.State) { b.latest = next })
	}
}

func (b *Backend) lookAtTimes(at *place) {
	best, err := zones.Best(zones.File(at.Server))
	if err != nil {
		log.Print(err)
		return
	}
	b.mu.Lock()
	same := maps.Equal(best, b.s.Best)
	b.mu.Unlock()
	if !same {
		b.change(func(s *contract.State) { s.Best = best })
	}
	zoned, err := zones.Zoned(zones.File(at.Server))
	if err != nil {
		log.Print(err)
	} else if b.o.Catalog.SetZoned(zoned) {
		b.change(func(*contract.State) {})
	}
}

func (b *Backend) lookAtSwitch(at *place) {
	b.saving.Lock()
	defer b.saving.Unlock()
	if on, yes := at.runs.Switched(); yes {
		s := b.set.Get()
		s.SaveRuns = on
		if err := b.saved(b.set.Save(s)); err != nil {
			log.Print("!analytics: ", err)
			return
		}
		go b.apply()
	}
}

func (b *Backend) State() contract.State {
	lib := b.lib.Get()
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.s
	s.List = b.o.Catalog.Version()
	s.Settings, s.Recommended = b.set.Get(), settings.Recommended()
	s.RestartNeeded = s.Server != nil && settings.NeedsRestart(b.live, s.Settings)
	if !s.Settings.WorldRecords {
		s.Records = map[string]contract.Record{}
	}
	s.Favorites, s.Recent, s.Completed = lib.Favorites, lib.Recent, lib.Completed
	s.NewRuns = []string{}
	for _, n := range slices.Sorted(maps.Keys(b.latest)) {
		if b.latest[n] > lib.Analyzed[n] {
			s.NewRuns = append(s.NewRuns, n)
		}
	}
	s.Setup.Parts = append([]contract.Part{}, s.Setup.Parts...)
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

func (b *Backend) step(j *job, f func(*contract.State)) (current bool) {
	b.change(func(s *contract.State) {
		if current = b.job == j; current {
			f(s)
		}
	})
	return current
}

func (b *Backend) InUse() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.listeners) > 0 || b.s.Server != nil || b.job != nil || b.stopping || b.s.Setup.Installing || b.s.Updates.Busy || b.s.Importing
}

func (b *Backend) Close() {
	b.closing.Do(func() {
		b.end()
		b.Stop()
		b.busy.Lock()
		b.settle()
		b.behind.Wait()
	})
}

func problem(status int, msg string) error { return &contract.Error{Status: status, Message: msg} }

func conflict(msg string) error { return problem(http.StatusConflict, msg) }

func readable(err error) error {
	if d := detail(err); d != "" {
		log.Print(err)
		return conflict(d)
	}
	return err
}

func detail(err error) string {
	var m *mapstore.Problem
	var g *gameserver.Problem
	var s *setup.Problem
	switch {
	case errors.As(err, &m):
		return m.Detail
	case errors.As(err, &g):
		return g.Detail
	case errors.As(err, &s):
		return s.Detail
	}
	return ""
}

func (b *Backend) SetFavorite(n string, on bool) error  { return b.saved(b.lib.SetFavorite(n, on)) }
func (b *Backend) SetCompleted(n string, on bool) error { return b.saved(b.lib.SetCompleted(n, on)) }

func (b *Backend) SetPicture(n string, jpeg []byte) error {
	return b.saved(b.o.Catalog.SetPicture(n, jpeg))
}

func (b *Backend) SetProperties(n string, tier, maxVelocity int) error {
	was, _ := b.o.Catalog.ByName(n)
	err := b.saved(b.o.Catalog.SetProperties(n, tier, maxVelocity))
	if err == nil && was.MaxVelocity != maxVelocity {
		b.mu.Lock()
		playing := b.s.Server != nil && b.s.Server.Map == n
		b.ownVelocity = b.ownVelocity || playing
		b.mu.Unlock()
		if playing {
			go b.apply()
		}
	}
	return err
}

func (b *Backend) Seen(n string) error {
	at, err := b.ready()
	if err != nil {
		return err
	}
	latest := at.runs.Latest(n)
	if latest <= b.lib.Get().Analyzed[n] {
		return nil
	}
	b.lookAtRuns(at, n)
	return b.saved(b.lib.SetAnalyzed(n, latest))
}

func (b *Backend) SaveSettings(s settings.Settings) error {
	b.mu.Lock()
	at, srv := b.at, b.s.Server
	b.mu.Unlock()
	b.saving.Lock()
	defer b.saving.Unlock()
	was := b.set.Get()
	if at != nil { // the page may not know yet what was chosen in game. If it changes the same thing, the page is the latest
		if on, yes := at.runs.Switched(); yes && s.SaveRuns == was.SaveRuns {
			s.SaveRuns = on
		}
	}
	err := b.saved(b.set.Save(s))
	if err == nil {
		go b.apply()
		if s.WorldRecords && !was.WorldRecords && srv != nil {
			m, _ := b.o.Catalog.ByName(srv.Map)
			b.lookForRecord(at, m)
		}
	}
	return err
}

func (b *Backend) saved(err error) error {
	if err == nil {
		b.change(func(*contract.State) {})
	}
	return err
}

func (b *Backend) apply() {
	b.applying.Lock()
	defer b.applying.Unlock()
	want := b.set.Get()
	b.mu.Lock()
	at, srv, live, own := b.at, b.s.Server, b.live, b.ownVelocity
	b.mu.Unlock()
	if at == nil || srv == nil || !at.server.Status().Running {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
	defer cancel()
	err := at.setup.WriteConfig(want)
	if err == nil {
		_, err = at.server.Command(ctx, "localsurf_apply")
	}
	// The timer sets this one from its database when a map loads. That is only written while the server is off.
	if err == nil && (own || want.MaxVelocity != live.MaxVelocity) {
		m, _ := b.o.Catalog.ByName(srv.Map)
		_, err = at.server.Command(ctx, fmt.Sprintf("sv_maxvelocity %d", max(want.MaxVelocity, m.MaxVelocity)))
		b.mu.Lock()
		b.ownVelocity = true
		b.mu.Unlock()
	}
	if err != nil {
		log.Print("settings on the running server: ", err)
	}
}

func (b *Backend) RemoveMap(n string) error {
	inUse := func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		switch {
		case b.at == nil || !b.s.Setup.Done:
			return conflict("Finish setup first.")
		case b.s.Server != nil && b.s.Server.Map == n:
			return conflict(n + " is in use.")
		case b.job != nil:
			return conflict("Wait until the launch has finished.")
		}
		return nil
	}
	if err := inUse(); err != nil {
		return err
	}
	b.busy.Lock() // a server that was just stopped may still have the file open
	defer b.busy.Unlock()
	b.settle()
	if err := inUse(); err != nil {
		return err
	}
	if err := b.at.maps.Remove(n); err != nil {
		return readable(err)
	}
	err := b.o.Catalog.RemoveCustom(n)
	b.look()
	return err
}

func (b *Backend) ImportMap(path string) (name string, err error) {
	name, err = mapstore.NameOf(path)
	if err != nil {
		return "", readable(err)
	}
	if m, ok := b.o.Catalog.ByName(name); ok {
		if m.Kind == catalog.Custom {
			return "", conflict("You already imported a map with this name. To replace it, remove it first.")
		}
		return "", conflict(name + " is already in the list. Launch it, and MySurf downloads it.")
	}
	var at *place
	b.change(func(s *contract.State) {
		switch {
		case b.at == nil || !s.Setup.Done || s.Setup.Installing:
			err = conflict("Finish setup first.")
		case s.Importing:
			err = conflict("Another map is being imported. Try again in a minute.")
		case b.ctx.Err() != nil:
			err = conflict("MySurf is closing.")
		default:
			at, s.Importing = b.at, true
			b.behind.Add(1)
		}
	})
	if err != nil {
		return "", err
	}
	defer b.behind.Done()
	defer b.change(func(s *contract.State) { s.Importing = false })
	m, err := at.maps.Import(b.ctx, path)
	if err == nil {
		err = b.o.Catalog.Add(m)
	}
	if err != nil {
		return "", readable(err)
	}
	b.look()
	return name, nil
}
