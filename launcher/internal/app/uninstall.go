package app

import (
	"log"
	"os"
	"path/filepath"

	"surflauncher/contract"
	"surflauncher/internal/jsonfile"
	"surflauncher/internal/setup"
)

// Uninstall takes off this PC what the app put there: the maps it gave the game, the server it installed, its own files.
// Whoever started the app removes the program itself once Gone is closed.
func (b *Backend) Uninstall() error {
	var err error
	b.change(func(s *contract.State) {
		if s.Setup.Installing || s.Updates.Busy || s.Importing || b.leaving {
			err = conflict("Wait until MySurf has finished what it is doing.")
			return
		}
		b.leaving = true
		b.drop(s)
		s.Server, b.stopping = nil, true
	})
	if err != nil {
		return err
	}
	go func() {
		b.busy.Lock()
		defer b.busy.Unlock()
		b.settle()
		left := b.remove()
		b.change(func(s *contract.State) { s.Removed, s.Left = true, left })
		close(b.gone)
	}()
	return nil
}

// Gone is closed when Uninstall has finished.
func (b *Backend) Gone() <-chan struct{} { return b.gone }

// remove returns the folders that are still there.
func (b *Backend) remove() (left []string) {
	b.mu.Lock()
	at := b.at
	b.mu.Unlock()
	var f folders
	if at != nil {
		f = at.folders
		for name := range at.maps.Installed(b.o.Catalog.Maps()) {
			if err := at.maps.Remove(name); err != nil {
				log.Printf("uninstall: %s: %v", name, err)
			}
		}
	} else {
		jsonfile.Read(b.foldersFile(), &f) // the game is gone, the server may still be there
	}
	switch root := filepath.VolumeName(f.Server) + string(filepath.Separator); {
	case f.Server == "":
	case !filepath.IsAbs(f.Server) || filepath.Clean(f.Server) == root || !setup.Ours(f.Server):
		left = append(left, f.Server)
	default:
		if err := os.RemoveAll(f.Server); err != nil {
			log.Print("uninstall: ", err)
			left = append(left, f.Server)
		}
	}
	files, _ := os.ReadDir(b.o.Dir) // the log is still open: it goes with the program
	for _, f := range files {
		os.RemoveAll(filepath.Join(b.o.Dir, f.Name()))
	}
	return left
}
