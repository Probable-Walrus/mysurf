package zones

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"surflauncher/internal/catalog"
)

func zone(m string, typ int, x float64) Zone {
	return Zone{Map: m, Type: typ, Box: [9]float64{x, 2.5, 3, 4, 5, 6}, SpeedLimit: 3}
}

var (
	smallMaps  = []catalog.Map{{Name: "surf_a", Tier: 3}, {Name: "surf_fast", Tier: 5, MaxVelocity: 10000}, {Name: "surf_bare"}}
	smallZones = []Zone{zone("surf_a", Start, 1), zone("surf_a", End, 100), zone("surf_fast", Start, 7), zone("surf_fast", End, 8)}
)

func file(t *testing.T) string {
	return filepath.Join(t.TempDir(), "my #1 server", "sqlite", "shavit.sq3")
}

func imp(t *testing.T, path string, zs []Zone, maps []catalog.Map, velocity int) Report {
	t.Helper()
	r, err := importInto(path, zs, maps, velocity)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func do(t *testing.T, path string, statements ...string) {
	t.Helper()
	db := raw(t, path)
	for _, s := range statements {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
}

func raw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := open(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func num(t *testing.T, path, query string) (n float64) {
	t.Helper()
	if err := raw(t, path).QueryRow(query).Scan(&n); err != nil {
		t.Fatalf("%v\n%s", err, query)
	}
	return n
}

func TestBuiltInZonesMatchTheCatalog(t *testing.T) {
	zs, err := builtIn()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	complete, maps := Complete(zs), map[string]bool{}
	for _, z := range zs {
		maps[z.Map] = true
		if _, ok := cat.ByName(z.Map); !ok {
			t.Errorf("zone for %s, which is not in the catalog", z.Map)
		}
	}
	for _, m := range cat.Maps() {
		if m.Zones != complete[m.Name] {
			t.Errorf("%s: the page says zones=%v, the data says %v", m.Name, m.Zones, complete[m.Name])
		}
	}
	if len(zs) != 12208 || len(maps) != 902 || len(complete) != 894 {
		t.Errorf("%d zones on %d maps, %d of them complete", len(zs), len(maps), len(complete))
	}
}

func TestImportEverything(t *testing.T) {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	p := file(t)
	r, err := Import(p, cat.Maps(), 3500)
	if err != nil {
		t.Fatal(err)
	}
	if r.Maps != 902 || r.Zones != 12208 || len(r.Kept) != 0 {
		t.Errorf("first import: %+v", r)
	}
	for q, want := range map[string]float64{
		"SELECT COUNT(*) FROM mapzones":                          12208,
		"SELECT COUNT(*) FROM maptiers":                          967,
		"SELECT COUNT(*) FROM maptiers WHERE maxvelocity > 3500": 136,
		"SELECT COUNT(*) FROM (SELECT map FROM mapzones WHERE track=0 AND type=0 INTERSECT SELECT map FROM mapzones WHERE track=0 AND type=1)":                                                                 894,
		"SELECT maxvelocity FROM maptiers WHERE map='surf_apollo'":                                                                                                                                             10000,
		"SELECT COUNT(*) FROM mapzones WHERE map='surf_004_fix' AND type=0 AND corner1_x=-10752 AND corner1_y=-512 AND corner1_z=15808 AND corner2_x=-10240 AND corner2_y=512 AND corner2_z=16064 AND track=0": 1,
	} {
		if got := num(t, p, q); got != want {
			t.Errorf("%s: got %v, want %v", q, got, want)
		}
	}
	if r, err = Import(p, cat.Maps(), 3500); err != nil || !reflect.DeepEqual(r, Report{}) {
		t.Errorf("second import should change nothing: %+v %v", r, err)
	}
	began := time.Now()
	zoned, err := Zoned(p)
	t.Log("Zoned took ", time.Since(began))
	if err != nil || len(zoned) != 894 || cat.SetZoned(zoned) {
		t.Errorf("should be exactly the maps the catalog says: %d, %v", len(zoned), err)
	}
	if zoned, err := Zoned(p + "none"); err != nil || len(zoned) != 0 {
		t.Errorf("no file: %v %v", zoned, err)
	}
}

func TestNewDataReplacesOnlyWhatTheAppImported(t *testing.T) {
	edits := map[string]string{
		"moved a zone":      "UPDATE mapzones SET corner1_x = 55 WHERE map='surf_a' AND type=0",
		"added a zone":      "INSERT INTO mapzones (map, type, corner1_x, track) VALUES ('surf_a', 0, 9, 1)",
		"deleted one zone":  "DELETE FROM mapzones WHERE map='surf_a' AND type=1",
		"deleted all zones": "DELETE FROM mapzones WHERE map='surf_a'",
	}
	newer := []Zone{zone("surf_a", Start, 2), zone("surf_a", End, 200), zone("surf_fast", Start, 70), zone("surf_fast", End, 80)}
	for what, edit := range edits {
		t.Run(what, func(t *testing.T) {
			p := file(t)
			imp(t, p, smallZones, smallMaps, 3500)
			do(t, p, edit)
			rows := num(t, p, "SELECT COUNT(*) FROM mapzones WHERE map='surf_a'")
			r := imp(t, p, newer, smallMaps, 3500)
			if r.Maps != 1 || r.Zones != 2 || !reflect.DeepEqual(r.Kept, []string{"surf_a"}) {
				t.Errorf("report: %+v", r)
			}
			if n := num(t, p, "SELECT COUNT(*) FROM mapzones WHERE map='surf_a'"); n != rows {
				t.Errorf("surf_a had %v zones, now %v", rows, n)
			}
			if n := num(t, p, "SELECT COUNT(*) FROM mapzones WHERE map='surf_a' AND corner1_x IN (2, 200)"); n != 0 {
				t.Error("new data was written over the user's zones")
			}
			if n := num(t, p, "SELECT COUNT(*) FROM mapzones WHERE map='surf_fast' AND corner1_x IN (70, 80)"); n != 2 {
				t.Error("the untouched map was not updated")
			}
			if n := num(t, p, "SELECT COUNT(*) FROM mapzones WHERE map='surf_fast'"); n != 2 {
				t.Error("old zones were left next to the new ones")
			}
		})
	}
}

func TestZonesMadeForAnUnzonedMapStay(t *testing.T) {
	p := file(t)
	imp(t, p, smallZones, smallMaps, 3500)
	do(t, p, "INSERT INTO mapzones (map, type, corner1_x, track, target) VALUES ('surf_bare', 0, 9, 0, NULL)")
	r := imp(t, p, append(append([]Zone{}, smallZones...), zone("surf_bare", Start, 1)), smallMaps, 3500)
	if !reflect.DeepEqual(r.Kept, []string{"surf_bare"}) || num(t, p, "SELECT corner1_x FROM mapzones WHERE map='surf_bare'") != 9 {
		t.Errorf("the user's zones were replaced: %+v", r)
	}
}

func TestMaxVelocity(t *testing.T) {
	p := file(t)
	vel := func(m string) float64 {
		return num(t, p, "SELECT maxvelocity FROM maptiers WHERE map='"+m+"'")
	}
	imp(t, p, smallZones, smallMaps, 3500)
	if vel("surf_a") != 3500 || vel("surf_fast") != 10000 || vel("surf_bare") != 3500 {
		t.Error("first import:", vel("surf_a"), vel("surf_fast"), vel("surf_bare"))
	}
	if num(t, p, "SELECT tier FROM maptiers WHERE map='surf_a'") != 3 || num(t, p, "SELECT tier FROM maptiers WHERE map='surf_bare'") != 1 {
		t.Error("wrong tiers")
	}

	imp(t, p, smallZones, smallMaps, 4000)
	if vel("surf_a") != 4000 || vel("surf_fast") != 10000 {
		t.Error("after changing the setting:", vel("surf_a"), vel("surf_fast"))
	}
	imp(t, p, smallZones, smallMaps, 20000)
	if vel("surf_fast") != 20000 {
		t.Error("a setting above the map's own value should win:", vel("surf_fast"))
	}

	do(t, p, "UPDATE maptiers SET maxvelocity = 6000, tier = 4 WHERE map='surf_a'")
	imp(t, p, smallZones, smallMaps, 3500)
	if vel("surf_a") != 6000 || num(t, p, "SELECT tier FROM maptiers WHERE map='surf_a'") != 4 || vel("surf_fast") != 10000 {
		t.Error("values set in game should stay:", vel("surf_a"), vel("surf_fast"))
	}
}

func TestRowsTheTimerMadeItself(t *testing.T) {
	p := file(t)
	imp(t, p, nil, nil, 3500)
	do(t, p, "INSERT INTO maptiers (map, tier, maxvelocity) VALUES ('surf_fast', 1, 3500.0)")
	imp(t, p, smallZones, smallMaps, 3500)
	if num(t, p, "SELECT maxvelocity FROM maptiers WHERE map='surf_fast'") != 10000 {
		t.Error("the map's own max velocity was not applied")
	}
}

// What a new timer does to a database at its first start. It ignores statements that fail.
func TestTheTimersFirstStartLeavesZonesAlone(t *testing.T) {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	p := file(t)
	if _, err := Import(p, cat.Maps(), 3500); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("testdata/timer-start.sql")
	if err != nil {
		t.Fatal(err)
	}
	db := raw(t, p)
	for _, s := range strings.Split(string(b), ";\n") {
		if _, err := db.Exec(s); err != nil && strings.Contains(s, "CREATE") {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	if r, err := Import(p, cat.Maps(), 3500); err != nil || !reflect.DeepEqual(r, Report{}) {
		t.Errorf("the timer changed imported zones: %+v %v", r, err)
	}
	if best, err := Best(p); err != nil || len(best) != 0 {
		t.Errorf("Best on a new database: %v %v", best, err)
	}
}

func TestBest(t *testing.T) {
	p := file(t)
	if best, err := Best(p); err != nil || len(best) != 0 {
		t.Fatalf("no database yet: %v %v", best, err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("reading times created the file")
	}
	imp(t, p, nil, nil, 3500)
	if best, err := Best(p); err != nil || len(best) != 0 {
		t.Fatalf("before the timer's first start: %v %v", best, err)
	}
	b, err := os.ReadFile("testdata/timer-start.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range strings.Split(string(b), ";\n") {
		if strings.Contains(s, "`playertimes`") && strings.Contains(s, "CREATE TABLE") {
			do(t, p, s)
		}
	}
	run := "INSERT INTO playertimes (style, track, time, auth, map, startvel, endvel) VALUES "
	do(t, p, run+"(0, 0, 62.409999847, 1, 'surf_a', 0, 0)", run+"(0, 0, 61.5, 2, 'surf_a', 0, 0)",
		run+"(0, 1, 5, 1, 'surf_a', 0, 0)",
		run+"(0, 1, 5, 1, 'surf_fast', 0, 0)",
		run+"(0, 0, 100.0049, 1, 'surf_bare', 0, 0)")
	best, err := Best(p)
	if err != nil || !reflect.DeepEqual(best, map[string]int{"surf_a": 61500, "surf_bare": 100005}) {
		t.Errorf("got %v %v", best, err)
	}
}

func TestDamagedDatabaseIsReportedAndKept(t *testing.T) {
	p := file(t)
	junk := strings.Repeat("this is not a database ", 100)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(junk), 0o644)
	if _, err := importInto(p, smallZones, smallMaps, 3500); err == nil {
		t.Error("import said nothing")
	}
	if _, err := Best(p); err == nil {
		t.Error("Best said nothing")
	}
	if b, _ := os.ReadFile(p); string(b) != junk {
		t.Error("the file was changed")
	}
}

func TestDataFileRoundTripAndErrors(t *testing.T) {
	z := Zone{Map: "surf_a", Type: 3, Box: [9]float64{-1.5, 0, 1e-3, 4, 5, 6, 7, 8, 9}, Track: 2, Flags: 16, Data: 4, SpeedLimit: 35, Form: 2, Target: "466A4000 46444000"}
	got, err := Decode(Encode([]Zone{z, zone("surf_b", Start, 1)}))
	if err != nil || len(got) != 2 || got[0] != z {
		t.Errorf("got %+v %v", got, err)
	}
	if _, err := Decode([]byte("junk")); err == nil {
		t.Error("junk was accepted")
	}
}
