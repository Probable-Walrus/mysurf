package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"surflauncher/contract"
	"surflauncher/internal/mapstore"
	"surflauncher/internal/setup"
	"surflauncher/internal/steam"
)

func (b *Backend) CheckFolder(kind, path string) (contract.Folder, error) {
	if kind == contract.GameFolder {
		_, f := checkGame(path)
		return f, nil
	}
	b.mu.Lock()
	game := b.s.Setup.GameDir
	b.mu.Unlock()
	_, f := checkServer(path, game, b.ownServer())
	return f, nil
}

// ownServer is the server folder this app set up, as it remembers that itself, or "". Files in a folder can't say so:
// anyone could have put them there.
func (b *Backend) ownServer() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.at == nil {
		return ""
	}
	return b.at.Server
}

func checkGame(path string) (string, contract.Folder) {
	if strings.TrimSpace(path) == "" {
		return "", contract.Folder{Message: "Choose a folder to continue."}
	}
	if !mapstore.OnThisPC(strings.Trim(strings.TrimSpace(path), `"`)) {
		return "", contract.Folder{Message: "Give the whole path of a folder on this PC."}
	}
	dir, ok := steam.CheckGame(path)
	if !ok {
		return "", contract.Folder{Message: "Counter-Strike: Source isn't in this folder."}
	}
	return dir, contract.Folder{OK: true, Message: "Counter-Strike: Source is installed here."}
}

func checkServer(path, game, own string) (string, contract.Folder) {
	dir, err := setup.CheckDir(path, game, own)
	if err == nil {
		dir, err = setup.CheckDir(setup.Locate(dir), game, own)
	}
	if err != nil {
		msg := detail(err)
		if msg == "" {
			msg = "This folder can't be used."
		}
		return "", contract.Folder{Message: msg}
	}
	f := contract.Folder{OK: true, Message: "There is enough space here."}
	if f.FreeBytes, err = mapstore.FreeBytes(dir); err != nil {
		log.Print("free space: ", err)
	}
	return dir, f
}

func (b *Backend) Browse(kind string) (string, error) {
	if kind == contract.MapFile {
		p, err := b.o.PickMap("Which map do you want to import?")
		if err != nil {
			log.Print("file window: ", err)
			return "", problem(http.StatusInternalServerError, "The file window couldn't be opened. If it is already open, use that one.")
		}
		return p, nil
	}
	b.mu.Lock()
	title, start := "Where is Counter-Strike: Source?", b.s.Setup.GameDir
	if kind == contract.ServerFolder {
		title, start = "Where should the server go?", b.s.Setup.ServerDir
	}
	b.mu.Unlock()
	p, err := b.o.Browse(title, start)
	if err != nil {
		log.Print("folder picker: ", err)
		return "", problem(http.StatusInternalServerError, "The folder window couldn't be opened. Paste the path instead.")
	}
	return p, nil
}

func (b *Backend) Install(gameDir, serverDir string) error {
	game, f := checkGame(gameDir)
	if !f.OK {
		return problem(http.StatusUnprocessableEntity, f.Message)
	}
	server, f := checkServer(serverDir, game, b.ownServer())
	if !f.OK {
		return problem(http.StatusUnprocessableEntity, f.Message)
	}
	var err error
	b.change(func(s *contract.State) {
		if s.Setup.Installing || s.Updates.Busy || b.job != nil || s.Server != nil {
			err = conflict("Stop the server first.")
			return
		}
		s.Job = nil
		s.Setup.Installing, s.Setup.Done, s.Setup.Error, s.Setup.Parts = true, false, "", parts(0)
		s.Setup.GameDir, s.Setup.ServerDir = game, server
	})
	if err == nil {
		go b.install(folders{Game: game, Server: server})
	}
	return err
}

func (b *Backend) install(f folders) {
	b.busy.Lock()
	defer b.busy.Unlock()
	b.settle()
	b.use(f)
	err := b.saveFolders(f) // first, so an interrupted install goes on in the same place
	if err == nil {
		err = b.at.setup.Install(b.ctx, b.o.Catalog.Maps(), b.set.Get(), func(part int, p float64) {
			b.change(func(s *contract.State) { s.Setup.Parts[part].Progress = p })
		})
	}
	msg := ""
	if err != nil {
		log.Print("setup: ", err)
		if msg = detail(err); msg == "" {
			msg = "Something went wrong. Try again: setup continues where it stopped."
		}
	} else {
		b.look()
	}
	b.change(func(s *contract.State) { s.Setup.Installing, s.Setup.Done, s.Setup.Error = false, err == nil, msg })
}

func (b *Backend) saveFolders(f folders) error {
	j, err := json.MarshalIndent(f, "", "  ")
	if err == nil {
		err = os.MkdirAll(b.o.Dir, 0o755)
	}
	if err == nil {
		err = os.WriteFile(b.foldersFile(), append(j, '\n'), 0o644)
	}
	return err
}

func (b *Backend) UpdatePlugins() error {
	return b.plugins(func(at *place) error { return at.setup.Install(b.ctx, b.o.Catalog.Maps(), b.set.Get(), nil) })
}

func (b *Backend) UndoPlugins() error {
	return b.plugins(func(at *place) error { return at.setup.Undo() })
}

func (b *Backend) plugins(do func(*place) error) (err error) {
	b.change(func(s *contract.State) {
		if !s.Setup.Done || s.Setup.Installing || s.Updates.Busy || b.job != nil || s.Server != nil {
			err = conflict("Stop the server first.")
			return
		}
		s.Updates.Busy = true
	})
	if err != nil {
		return err
	}
	b.busy.Lock()
	defer b.busy.Unlock()
	b.settle()
	err = do(b.at)
	b.change(func(s *contract.State) { s.Updates.Busy = false })
	b.look()
	if errors.Is(err, context.Canceled) {
		return conflict("MySurf is closing.")
	}
	return readable(err)
}

// Diagnostics is text to paste into a report. It has no passwords, and no user name from paths.
func (b *Backend) Diagnostics() (string, error) {
	s := b.State()
	b.mu.Lock()
	at := b.at
	b.mu.Unlock()
	var t strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&t, f+"\n", a...) }
	p("MySurf, %s, %s", time.Now().Format("2006-01-02 15:04"), runtime.GOOS)
	p("Game: %s, version %s", s.Setup.GameDir, setup.ServerVersion(s.Setup.GameDir))
	p("Server: %s, version %s, set up: %v", s.Setup.ServerDir, setup.ServerVersion(s.Setup.ServerDir), s.Setup.Done)
	p("Plugins: %s, newer available: %v", b.o.Pack.Manifest.Version, len(s.Updates.Available) > 0)
	p("Maps installed: %d, free: %.1f GB", len(s.Installed), float64(s.FreeBytes)/1e9)
	p("Settings: %+v", s.Settings)
	if s.Server != nil {
		p("Running: %+v", *s.Server)
	}
	if s.Job != nil {
		p("Launch: %+v", *s.Job)
	}
	if s.Setup.Error != "" {
		p("Setup: %s", s.Setup.Error)
	}
	p("\n--- app.log\n%s", tail(filepath.Join(b.o.Dir, "app.log"), 60))
	if at != nil {
		p("\n--- SteamCMD\n%s", tail(setup.SteamCMDLog(at.Server), 25))
		p("\n--- Game server\n%s", at.server.LogEnd(80))
	}
	text := t.String()
	if home, err := os.UserHomeDir(); err == nil && len(home) > 3 {
		text = strings.ReplaceAll(text, home, "~")
	}
	return text, nil
}

func tail(file string, n int) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return "(none)"
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r", "")), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}
