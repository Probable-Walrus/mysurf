package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"surflauncher/internal/catalog"
	"surflauncher/internal/mapstore"
	"surflauncher/internal/serverpack"
	"surflauncher/internal/settings"
	"surflauncher/internal/zones"
)

var PartNames = []string{"Game server", "Plugins", "Timer zones"}

const (
	stateFile = "surf-launcher.json"
	backupDir = "surf-launcher-undo"
	needSpace = int64(6e9) // the server is about 2.4 GB and is unpacked next to its download
	tickrate  = "addons/tickrate_x86-32.vdf"
)

// Plugins that come with SourceMod but get in the way: choosing maps is the app's job, and antiflood blocks typing !r often.
var unwanted = map[string]bool{"nextmap.smx": true, "basevotes.smx": true, "funvotes.smx": true, "antiflood.smx": true}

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

type state struct {
	Pack  string            `json:"pack"`
	Files map[string]string `json:"files"`
	Undo  *state            `json:"undo,omitempty"`
}

type Installer struct {
	dir  string
	pack *serverpack.Pack

	steamcmdURL string
	client      *http.Client
	retryWait   time.Duration
	watch       time.Duration
}

func New(serverDir string, pack *serverpack.Pack) *Installer {
	return &Installer{dir: serverDir, pack: pack, steamcmdURL: steamcmdURL, client: &http.Client{Timeout: 10 * time.Minute}, retryWait: 3 * time.Second, watch: time.Second}
}

func (i *Installer) ForTest(steamcmdURL string) *Installer {
	i.steamcmdURL, i.retryWait, i.watch = steamcmdURL, time.Millisecond, 5*time.Millisecond
	return i
}

func (i *Installer) Done() bool {
	s := i.load()
	return s.Pack != "" && i.haveServer() && len(i.missing(s)) == 0 && exists(zones.File(i.dir))
}

func (i *Installer) UpdateAvailable() bool {
	s := i.load()
	return s.Pack != "" && s.Pack != i.pack.Manifest.Version
}

func (i *Installer) Install(ctx context.Context, maps []catalog.Map, s settings.Settings, progress func(part int, p float64)) error {
	if progress == nil {
		progress = func(int, float64) {}
	}
	if err := os.MkdirAll(i.dir, 0o755); err != nil {
		return &Problem{"The server folder can't be created.", err}
	}
	if !i.haveServer() {
		if err := i.updateServer(ctx, func(p float64) { progress(0, p) }); err != nil {
			return err
		}
	}
	progress(0, 1)
	if st := i.load(); st.Pack != i.pack.Manifest.Version || len(i.missing(st)) > 0 {
		files, err := i.collect(ctx, func(p float64) { progress(1, p) })
		if err != nil {
			return err
		}
		if err := i.apply(files); err != nil {
			return &Problem{"The plugins can't be written to the server folder. Is the server still running?", err}
		}
	}
	progress(1, 1)
	if err := i.Configure(maps, s); err != nil {
		return err
	}
	progress(2, 1)
	return nil
}

func (i *Installer) Configure(maps []catalog.Map, s settings.Settings) error {
	if err := i.WriteConfig(s); err != nil {
		return err
	}
	// The add-on changes the server in memory, so it only loads when it is needed.
	var err error
	if b, ok := i.pack.Files[tickrate]; ok && s.Tickrate != 66 {
		err = writeFile(i.path(tickrate), b)
	} else if err = os.Remove(i.path(tickrate)); errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return &Problem{"The tickrate can't be changed.", err}
	}
	if _, err := zones.Import(zones.File(i.dir), maps, s.MaxVelocity); err != nil {
		return &Problem{"The timer zones can't be written.", err}
	}
	return nil
}

func (i *Installer) WriteConfig(s settings.Settings) error {
	if err := writeFile(i.path("cfg/surf_launcher.cfg"), []byte(s.ServerConfig())); err != nil {
		return &Problem{"The settings can't be written to the server folder.", err}
	}
	return nil
}

func (i *Installer) UpdateServer(ctx context.Context, progress func(float64)) error {
	return i.updateServer(ctx, progress)
}

func ServerVersion(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "cstrike", "steam.inf"))
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "PatchVersion="); ok {
			return v
		}
	}
	return ""
}

func (i *Installer) haveServer() bool { return hasServer(i.dir) }

func hasServer(dir string) bool {
	return exists(filepath.Join(dir, serverExe)) && ServerVersion(dir) != "" && complete(dir)
}

// Locate returns where the server really is. Someone who runs our SteamCMD by hand without naming a folder gets the server
// inside SteamCMD's own. Without a server anywhere it returns dir.
func Locate(dir string) string {
	inside := filepath.Join(dir, "steamcmd", "steamapps", "common", "Counter-Strike Source Dedicated Server")
	if !hasServer(dir) && hasServer(inside) {
		return inside
	}
	return dir
}

func (i *Installer) collect(ctx context.Context, progress func(float64)) (map[string][]byte, error) {
	all := map[string][]byte{}
	for n, s := range i.pack.Manifest.Install {
		b, err := i.download(ctx, s.URL)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil && hash(b) != s.SHA256 {
			err = errors.New("the file is not the expected one")
		}
		if err == nil {
			err = unzip(b, all)
		}
		if err != nil {
			return nil, &Problem{s.Name + " could not be downloaded. Check your internet connection and try again.", err}
		}
		progress(float64(n+1) / float64(len(i.pack.Manifest.Install)+1))
	}
	for n, b := range i.pack.Files {
		if n != tickrate {
			all[n] = b
		}
	}
	for n := range all {
		if strings.HasPrefix(n, "addons/sourcemod/plugins/") && unwanted[path.Base(n)] {
			delete(all, n)
		}
	}
	return all, nil
}

func (i *Installer) apply(files map[string][]byte) error {
	old := i.load()
	update := old.Pack != "" && old.Pack != i.pack.Manifest.Version
	next := state{Pack: i.pack.Manifest.Version, Files: map[string]string{}, Undo: old.Undo}
	if update {
		if err := os.RemoveAll(i.backup("")); err != nil {
			return err
		}
		next.Undo = &state{Pack: old.Pack, Files: old.Files}
	}
	save := func(name string) error {
		if !update {
			return nil
		}
		b, err := os.ReadFile(i.path(name))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		return writeFile(i.backup(name), b)
	}
	// Save everything before changing anything, so a failure half way can be undone.
	for name := range files {
		if err := save(name); err != nil {
			return err
		}
	}
	for name := range old.Files {
		if _, keep := files[name]; !keep {
			if err := save(name); err != nil {
				return err
			}
		}
	}
	for name, b := range files {
		want := hash(b)
		next.Files[name] = want
		now, err := os.ReadFile(i.path(name))
		if err == nil && (hash(now) == want || (isConfig(name) || isSourceModData(name)) && hash(now) != old.Files[name]) {
			continue
		}
		if err := writeFile(i.path(name), b); err != nil {
			return err
		}
	}
	for name := range old.Files {
		if _, keep := files[name]; !keep {
			if err := os.Remove(i.path(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return i.store(next)
}

func (i *Installer) CanUndo() bool { return i.load().Undo != nil }

func (i *Installer) Undo() error {
	s := i.load()
	if s.Undo == nil {
		return &Problem{Detail: "There is no update to undo."}
	}
	for name := range s.Files {
		if _, was := s.Undo.Files[name]; !was {
			if err := os.Remove(i.path(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return &Problem{"The update could not be undone.", err}
			}
		}
	}
	for name := range s.Undo.Files {
		b, err := os.ReadFile(i.backup(name))
		if err == nil {
			err = writeFile(i.path(name), b)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return &Problem{"The update could not be undone.", err}
		}
	}
	if err := i.store(*s.Undo); err != nil {
		return &Problem{"The update could not be undone.", err}
	}
	os.RemoveAll(i.backup(""))
	return nil
}

func isConfig(name string) bool {
	return name != "cfg/surf_launcher_base.cfg" && (strings.HasPrefix(name, "cfg/") || strings.HasPrefix(name, "addons/sourcemod/configs/") || strings.HasPrefix(name, "addons/stripper/") && strings.HasSuffix(name, ".cfg"))
}

// isSourceModData: SourceMod's own game data, in folders. It fetches newer ones itself after a game update, and those
// must survive a plugin update.
func isSourceModData(name string) bool {
	rest, ok := strings.CutPrefix(name, "addons/sourcemod/gamedata/")
	return ok && strings.Contains(rest, "/")
}

func (i *Installer) missing(s state) (out []string) {
	for name := range s.Files {
		if !exists(i.path(name)) {
			out = append(out, name)
		}
	}
	return out
}

func (i *Installer) path(name string) string {
	return filepath.Join(i.dir, "cstrike", filepath.FromSlash(name))
}
func (i *Installer) backup(name string) string {
	return filepath.Join(i.dir, backupDir, filepath.FromSlash(name))
}

func (i *Installer) load() (s state) {
	if b, err := os.ReadFile(filepath.Join(i.dir, stateFile)); err == nil && (json.Unmarshal(b, &s) != nil || !s.safe()) {
		return state{}
	}
	return s
}

// safe says whether every file name stays inside the server's cstrike folder. The names are used to delete and to restore
// files, and the state file lies in a folder where anyone could have put it.
func (s state) safe() bool {
	for name := range s.Files {
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return false
		}
	}
	return s.Undo == nil || s.Undo.safe()
}

func (i *Installer) store(s state) error {
	b, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(i.dir, stateFile), b)
}

// CheckDir says whether a server can go in this folder: one this app set up, or a new or empty one, because what is
// in it gets overwritten and a program left there would be run. own is the folder the app remembers.
func CheckDir(p, gameDir, own string) (dir string, err error) {
	p = strings.Trim(strings.TrimSpace(p), `"`)
	if p == "" || !filepath.IsAbs(p) {
		return "", &Problem{Detail: `Give the whole path, such as D:\SurfServer.`}
	}
	p = filepath.Clean(p)
	for _, r := range p {
		if r > 126 || r < 32 {
			return "", &Problem{Detail: "Steam's installer only works in folders with plain letters and numbers. Choose another."}
		}
	}
	if !mapstore.OnThisPC(p) {
		return "", &Problem{Detail: "Choose a folder on this PC, not on another computer."}
	}
	if filepath.Dir(p) == p {
		return "", &Problem{Detail: `Choose a folder, not a whole drive: D:\SurfServer, for example.`}
	}
	if rel, err := filepath.Rel(strings.ToLower(gameDir), strings.ToLower(p)); gameDir != "" && err == nil && (rel == "." || filepath.IsLocal(rel)) || inside(p, gameDir) {
		return "", &Problem{Detail: "Choose a folder outside the game."}
	}
	mine := own != "" && strings.EqualFold(filepath.Clean(own), p) || Ours(p)
	if mine && exists(filepath.Join(p, serverExe)) {
		return p, nil
	}
	if left, err := os.ReadDir(p); err == nil && len(left) > 0 && !mine && Locate(p) == p {
		return "", &Problem{Detail: "Choose a new or empty folder. This one already has other files in it."}
	}
	// Find the closest folder that exists, and try to make a folder there. Not a file: in C:\ itself Windows only allows folders.
	up := p
	for !exists(up) && filepath.Dir(up) != up {
		up = filepath.Dir(up)
	}
	try, err := os.MkdirTemp(up, "surf-launcher-*")
	if err != nil {
		return "", &Problem{"This folder can't be used. Windows may not allow writing there.", err}
	}
	os.Remove(try)
	if free, err := mapstore.FreeBytes(up); err == nil && free < needSpace {
		return "", &Problem{Detail: fmt.Sprintf("The server needs %d GB of free space. This drive has %.1f GB.", needSpace/1e9, float64(free)/1e9)}
	}
	return p, nil
}

func (i *Installer) download(ctx context.Context, url string) (b []byte, err error) {
	for try := range 3 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(i.retryWait):
			}
		}
		var req *http.Request
		if req, err = http.NewRequestWithContext(ctx, "GET", url, nil); err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "SurfLauncher")
		var r *http.Response
		if r, err = i.client.Do(req); err != nil {
			continue
		}
		b, err = io.ReadAll(io.LimitReader(r.Body, 200e6))
		r.Body.Close()
		if err == nil && r.StatusCode != 200 {
			err = fmt.Errorf("status %d", r.StatusCode)
		}
		if err == nil {
			return b, nil
		}
	}
	return nil, err
}

func unzip(b []byte, into map[string][]byte) error {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		name := path.Clean(strings.ReplaceAll(f.Name, `\`, "/"))
		if f.FileInfo().IsDir() {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("bad path %q", f.Name)
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		into[name], err = io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// writeFile replaces a file in one step, so a crash never leaves half of one.
func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p+".surfnew", b, 0o644); err != nil {
		return err
	}
	return os.Rename(p+".surfnew", p)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// Ours says whether this app installed anything in dir.
func Ours(dir string) bool { return exists(filepath.Join(dir, stateFile)) }
func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func inside(p, gameDir string) bool {
	game, err := os.Stat(gameDir)
	if gameDir == "" || err != nil {
		return false
	}
	for d := p; ; d = filepath.Dir(d) {
		if at, err := os.Stat(d); err == nil && os.SameFile(game, at) {
			return true
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}
