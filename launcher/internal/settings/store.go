package settings

import (
	"path/filepath"
	"sync"

	"surflauncher/internal/jsonfile"
)

type Store struct {
	mu   sync.Mutex
	file string
	now  Settings
}

// Open reads the settings in dir. A missing, damaged or partly wrong file never stops the app: bad values become the recommended ones.
func Open(dir string) (*Store, error) {
	st := &Store{file: filepath.Join(dir, "settings.json"), now: Recommended()}
	s := Recommended()
	if err := jsonfile.Read(st.file, &s); err != nil {
		return st, err
	}
	for field := range s.Validate() {
		r := Recommended()
		switch field {
		case "tickrate":
			s.Tickrate = r.Tickrate
		case "airAccelerate":
			s.AirAccelerate = r.AirAccelerate
		case "maxVelocity":
			s.MaxVelocity = r.MaxVelocity
		case "gravity":
			s.Gravity = r.Gravity
		case "bhopLimit":
			s.BhopLimit = r.BhopLimit
		case "extraCommands":
			s.ExtraCommands = r.ExtraCommands
		}
	}
	st.now = s
	return st, nil
}

func (st *Store) Get() Settings { st.mu.Lock(); defer st.mu.Unlock(); return st.now }

func (st *Store) Save(s Settings) error {
	if e := s.Validate(); len(e) > 0 {
		return e
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := jsonfile.Write(st.file, s); err != nil {
		return err
	}
	st.now = s
	return nil
}
