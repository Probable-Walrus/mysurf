package catalog

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"surflauncher/internal/jsonfile"
)

//go:embed maps.json
var builtIn []byte

const Custom = "custom"

type Map struct {
	Name         string `json:"name"`
	Tier         int    `json:"tier"`  // 1 to 8, 0 = unrated
	Kind         string `json:"kind"`  // "staged", "linear", Custom, or "" when unknown
	Parts        int    `json:"parts"` // stages or checkpoints, depending on Kind
	Bonuses      int    `json:"bonuses"`
	MaxVelocity  int    `json:"maxVelocity"` // 0 = use the global setting
	Zones        bool   `json:"zones"`
	Picture      int    `json:"picture"` // position in the picture sheets, -1 = none
	Size         int64  `json:"size"`    // bytes once unpacked
	DownloadSize int64  `json:"downloadSize"`
	Image        string `json:"image,omitempty"`
	SHA1         string `json:"sha1"` // of the unpacked .bsp
}

type Catalog struct {
	builtIn []Map

	mu      sync.RWMutex
	file    string
	custom  []Map
	zoned   map[string]bool
	version int
	maps    []Map
	byName  map[string]int
}

func Load() (*Catalog, error) {
	var maps []Map
	if err := json.Unmarshal(builtIn, &maps); err != nil {
		return nil, err
	}
	return New(maps), nil
}

func New(maps []Map) *Catalog {
	c := &Catalog{builtIn: maps}
	c.renew()
	return c
}

func (c *Catalog) OpenCustom(dir string) error {
	file := filepath.Join(dir, "custom.json")
	var custom []Map
	if err := jsonfile.Read(file, &custom); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// A newer version of the app may have a map that was imported before.
	// The file can have been changed by hand, and names from it go into file paths and server commands.
	c.file, c.custom = file, slices.DeleteFunc(custom, func(m Map) bool {
		return m.Kind != Custom || c.isBuiltIn(m.Name) || !ValidName(m.Name) || m.Size <= 0
	})
	c.renew()
	return nil
}

func (c *Catalog) isBuiltIn(name string) bool {
	return slices.ContainsFunc(c.builtIn, func(m Map) bool { return m.Name == name })
}

func (c *Catalog) Add(m Map) error {
	m.Kind, m.Picture = Custom, -1
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.byName[m.Name]; ok {
		return fmt.Errorf("%s is already in the list", m.Name)
	}
	return c.keep(append(slices.Clone(c.custom), m))
}

func (c *Catalog) RemoveCustom(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.isCustom(name) {
		return nil
	}
	if err := c.keep(slices.DeleteFunc(slices.Clone(c.custom), func(m Map) bool { return m.Name == name })); err != nil {
		return err
	}
	return c.dropPicture(name)
}

func (c *Catalog) isCustom(name string) bool {
	i, ok := c.byName[name]
	return ok && c.maps[i].Kind == Custom
}

func (c *Catalog) edit(name string, f func(*Map)) error {
	custom := slices.Clone(c.custom)
	i := slices.IndexFunc(custom, func(m Map) bool { return m.Name == name })
	if i < 0 {
		return fmt.Errorf("%s is not an imported map", name)
	}
	if f(&custom[i]); custom[i] == c.custom[i] {
		return nil
	}
	return c.keep(custom)
}

func (c *Catalog) SetProperties(name string, tier, maxVelocity int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.edit(name, func(m *Map) { m.Tier, m.MaxVelocity = tier, maxVelocity })
}

func (c *Catalog) SetPicture(name string, jpeg []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.isCustom(name) {
		return fmt.Errorf("%s is not an imported map", name)
	}
	if len(jpeg) == 0 {
		if err := c.edit(name, func(m *Map) { m.Image = "" }); err != nil {
			return err
		}
		return c.dropPicture(name)
	}
	f := c.pictureFile(name)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(f+".new", jpeg, 0o644); err != nil {
		return err
	}
	if err := os.Rename(f+".new", f); err != nil {
		return err
	}
	return c.edit(name, func(m *Map) { m.Image = fmt.Sprintf("%x", sha256.Sum256(jpeg))[:12] })
}

func (c *Catalog) pictureFile(name string) string {
	return filepath.Join(filepath.Dir(c.file), "pictures", name+".jpg")
}

func (c *Catalog) dropPicture(name string) error {
	if err := os.Remove(c.pictureFile(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (c *Catalog) Picture(name string) ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.isCustom(name) {
		return nil, fs.ErrNotExist
	}
	return os.ReadFile(c.pictureFile(name))
}

func (c *Catalog) keep(custom []Map) error {
	if err := jsonfile.Write(c.file, custom); err != nil {
		return err
	}
	c.custom = custom
	c.renew()
	return nil
}

func (c *Catalog) SetZoned(zoned map[string]bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	before := c.maps
	if maps.Equal(zoned, c.zoned) {
		return false
	}
	c.zoned = maps.Clone(zoned)
	if slices.Equal(c.all(), before) {
		return false
	}
	c.renew()
	return true
}

func (c *Catalog) all() []Map {
	all := slices.Concat(c.builtIn, c.custom)
	for i := range all {
		all[i].Zones = all[i].Zones || c.zoned[all[i].Name]
	}
	slices.SortStableFunc(all, func(a, b Map) int { return strings.Compare(a.Name, b.Name) })
	return all
}

func (c *Catalog) renew() {
	c.maps, c.version = c.all(), c.version+1
	c.byName = make(map[string]int, len(c.maps))
	for i, m := range c.maps {
		c.byName[m.Name] = i
	}
}

func (c *Catalog) Version() int { c.mu.RLock(); defer c.mu.RUnlock(); return c.version }

func (c *Catalog) Maps() []Map { c.mu.RLock(); defer c.mu.RUnlock(); return c.maps }

// ByName finds a map by its exact name. Use it to check any map name that comes from outside.
func (c *Catalog) ByName(name string) (Map, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	i, ok := c.byName[name]
	if !ok {
		return Map{}, false
	}
	return c.maps[i], true
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_.\-]{0,59}$`)

func ValidName(name string) bool { return nameRE.MatchString(name) }
