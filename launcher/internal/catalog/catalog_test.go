package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func load(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBuiltInListTotals(t *testing.T) {
	var zoned, pictures, unrated, fast int
	c := load(t)
	for _, m := range c.Maps() {
		if m.Zones {
			zoned++
		}
		if m.Picture >= 0 {
			pictures++
		}
		if m.Tier == 0 {
			unrated++
		}
		if m.MaxVelocity > 3500 {
			fast++
		}
	}
	for _, x := range []struct {
		what      string
		got, want int
	}{{"maps", len(c.Maps()), 967}, {"with zones", zoned, 894}, {"with pictures", pictures, 789}, {"unrated", unrated, 56}, {"with a raised max velocity", fast, 136}} {
		if x.got != x.want {
			t.Errorf("%s: got %d, want %d", x.what, x.got, x.want)
		}
	}
}

func TestEveryMapIsUsable(t *testing.T) {
	name, sha := regexp.MustCompile(`^[a-z0-9_.\-]+$`), regexp.MustCompile(`^[0-9a-f]{40}$`)
	prev, seen := "", map[int]string{}
	for _, m := range load(t).Maps() {
		if !name.MatchString(m.Name) || !sha.MatchString(m.SHA1) || m.Size <= 0 || m.DownloadSize <= 0 {
			t.Errorf("unusable entry: %+v", m)
		}
		if m.Name <= prev {
			t.Errorf("%s is out of order or repeated", m.Name)
		}
		if m.Tier < 0 || m.Tier > 8 || (m.Kind != "" && m.Kind != "staged" && m.Kind != "linear") {
			t.Errorf("bad tier or type: %+v", m)
		}
		if other, dup := seen[m.Picture]; dup && m.Picture >= 0 {
			t.Errorf("%s and %s share a picture", m.Name, other)
		}
		seen[m.Picture], prev = m.Name, m.Name
	}
}

func TestByName(t *testing.T) {
	c := load(t)
	m, ok := c.ByName("surf_kitsune")
	if !ok || m.Tier != 1 || m.Kind != "staged" || m.Parts != 9 {
		t.Fatalf("surf_kitsune: %+v %v", m, ok)
	}
	for _, bad := range []string{"", "de_dust2", "../surf_kitsune", "SURF_KITSUNE"} {
		if _, ok := c.ByName(bad); ok {
			t.Errorf("%q should not be found", bad)
		}
	}
}

func TestImportedMaps(t *testing.T) {
	dir := t.TempDir()
	open := func(builtIn ...string) *Catalog {
		t.Helper()
		var maps []Map
		for _, n := range builtIn {
			maps = append(maps, Map{Name: n})
		}
		c := New(maps)
		if err := c.OpenCustom(dir); err != nil {
			t.Fatal(err)
		}
		return c
	}
	names := func(c *Catalog) (out []string) {
		for _, m := range c.Maps() {
			out = append(out, m.Name)
		}
		return out
	}
	c := open("surf_a", "surf_c")
	before, v := c.Maps(), c.Version()
	if err := c.Add(Map{Name: "surf_b", Size: 5}); err != nil {
		t.Fatal(err)
	}
	if m, ok := c.ByName("surf_b"); !ok || m.Kind != Custom || m.Picture != -1 || m.Size != 5 || c.Version() == v {
		t.Errorf("%+v %v", m, c.Version())
	}
	if len(before) != 2 {
		t.Error("a list that was handed out must not change")
	}
	for _, n := range []string{"surf_a", "surf_b"} {
		if c.Add(Map{Name: n}) == nil {
			t.Errorf("%s twice", n)
		}
	}
	if err := c.RemoveCustom("surf_a"); err != nil || len(c.Maps()) != 3 {
		t.Error("built-in maps stay: ", err)
	}

	if got := names(open("surf_a", "surf_c")); !slices.Equal(got, []string{"surf_a", "surf_b", "surf_c"}) {
		t.Errorf("next time: %v", got)
	}
	if m, _ := open("surf_b").ByName("surf_b"); m.Kind != "" {
		t.Errorf("a newer app has this map itself: %+v", m)
	}

	if c.SetProperties("surf_a", 3, 0) == nil || c.SetPicture("surf_a", []byte("x")) == nil {
		t.Error("a built-in map was changed")
	}
	if err := errors.Join(c.SetProperties("surf_b", 3, 9000), c.SetPicture("surf_b", []byte("one"))); err != nil {
		t.Fatal(err)
	}
	m, _ := c.ByName("surf_b")
	if again, _ := open("surf_a").ByName("surf_b"); m.Tier != 3 || m.MaxVelocity != 9000 || m.Image == "" || again != m {
		t.Errorf("%+v, next time %+v", m, again)
	}
	if err := c.SetPicture("surf_b", []byte("two")); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.ByName("surf_b"); n.Image == m.Image {
		t.Error("browsers would keep showing the old picture")
	}

	if err := c.RemoveCustom("surf_b"); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "pictures", "*")); len(left) != 0 {
		t.Errorf("%v", left)
	}
	if got := names(open("surf_a")); !slices.Equal(got, []string{"surf_a"}) {
		t.Errorf("after removing: %v", got)
	}
}

func TestZonesMadeInGame(t *testing.T) {
	c := New([]Map{{Name: "surf_a", Zones: true}, {Name: "surf_b"}})
	v := c.Version()
	if c.SetZoned(nil) || c.SetZoned(map[string]bool{"surf_a": true, "de_other": true}) || c.Version() != v {
		t.Error("nothing new")
	}
	if b, _ := c.ByName("surf_b"); !c.SetZoned(map[string]bool{"surf_b": true}) || b.Zones {
		t.Error("surf_b has zones now")
	}
	a, _ := c.ByName("surf_a")
	if b, _ := c.ByName("surf_b"); !a.Zones || !b.Zones || c.Version() == v {
		t.Errorf("%+v %+v", a, b)
	}
	if !c.SetZoned(nil) {
		t.Error("and not any more")
	}
}

func TestHandEditedCustomMapsAreChecked(t *testing.T) {
	dir := t.TempDir()
	list := `[{"name":"surf_mine","kind":"custom","size":5,"sha1":"aa"},{"name":"..\\..\\surf_out","kind":"custom","size":5},
		{"name":"surf_a;quit","kind":"custom","size":5},{"name":"_surf","kind":"custom","size":5},{"name":"surf_nosize","kind":"custom","size":-1},
		{"name":"surf_listed","kind":"linear","size":5}]`
	if err := os.WriteFile(filepath.Join(dir, "custom.json"), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	c := New([]Map{{Name: "surf_builtin"}})
	if err := c.OpenCustom(dir); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range c.Maps() {
		names = append(names, m.Name)
	}
	if strings.Join(names, " ") != "surf_builtin surf_mine" {
		t.Errorf("the list has %q", names)
	}
}
