// Package zones works with the surf timer's SQLite database: it puts in zones and per-map max velocities and reads
// finished runs. The user can change zones in game, so the app remembers what it wrote (table localsurf_import) and only
// ever replaces that.
package zones

import (
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"

	"surflauncher/internal/catalog"
)

// The timer creates these itself with exactly the same definitions, and skips tables that are already there.
// Having them now means the very first map started has its zones.
const tables = "CREATE TABLE IF NOT EXISTS `maptiers` (`map` VARCHAR(255) NOT NULL, `tier` INT NOT NULL DEFAULT 1, `maxvelocity` FLOAT NOT NULL DEFAULT 3500.0, PRIMARY KEY (`map`));" +
	"CREATE TABLE IF NOT EXISTS `mapzones` (`id` INTEGER PRIMARY KEY, `map` VARCHAR(255) NOT NULL, `type` INT, " +
	"`corner1_x` FLOAT, `corner1_y` FLOAT, `corner1_z` FLOAT, `corner2_x` FLOAT, `corner2_y` FLOAT, `corner2_z` FLOAT, " +
	"`destination_x` FLOAT NOT NULL DEFAULT 0, `destination_y` FLOAT NOT NULL DEFAULT 0, `destination_z` FLOAT NOT NULL DEFAULT 0, " +
	"`track` INT NOT NULL DEFAULT 0, `flags` INT NOT NULL DEFAULT 0, `data` INT NOT NULL DEFAULT 0, `speedlimit` TINYINT NOT NULL DEFAULT 1, `form` TINYINT, `target` VARCHAR(63));" +
	"CREATE TABLE IF NOT EXISTS localsurf_import (map TEXT PRIMARY KEY, zones TEXT NOT NULL DEFAULT '', tier INTEGER NOT NULL, maxvelocity REAL NOT NULL);"

const columns = "map, type, corner1_x, corner1_y, corner1_z, corner2_x, corner2_y, corner2_z, destination_x, destination_y, destination_z, track, flags, data, speedlimit, form, target"

const timerTier, timerVelocity = 1, 3500.0

type Report struct {
	Maps, Zones int
	Kept        []string
}

func File(serverDir string) string {
	return filepath.Join(serverDir, "cstrike", "addons", "sourcemod", "data", "sqlite", "shavit.sq3")
}

func Import(path string, maps []catalog.Map, maxVelocity int) (Report, error) {
	zs, err := builtIn()
	if err != nil {
		return Report{}, err
	}
	return importInto(path, zs, maps, maxVelocity)
}

func importInto(path string, zs []Zone, maps []catalog.Map, maxVelocity int) (r Report, err error) {
	defer func() {
		if err != nil {
			r, err = Report{}, fmt.Errorf("the timer's database could not be updated (%s): %w", path, err)
		}
	}()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return r, err
	}
	db, err := open(path, "rwc")
	if err != nil {
		return r, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(tables); err != nil {
		return r, err
	}
	if err := importZonesAndMaps(tx, zs, maps, float64(maxVelocity), &r); err != nil {
		return r, err
	}
	return r, tx.Commit()
}

type entry struct {
	zones    string
	tier     int
	velocity float64
}

func importZonesAndMaps(tx *sql.Tx, zs []Zone, maps []catalog.Map, maxVelocity float64, r *Report) error {
	wrote, err := readEntries(tx, "SELECT map, zones, tier, maxvelocity FROM localsurf_import")
	if err != nil {
		return err
	}
	rated, err := readEntries(tx, "SELECT map, '', tier, maxvelocity FROM maptiers")
	if err != nil {
		return err
	}
	current, err := readZones(tx)
	if err != nil {
		return err
	}
	have, wanted := byMap(current), byMap(zs)

	for _, m := range maps {
		was, known := wrote[m.Name]
		is, exists := rated[m.Name]
		now := entry{was.zones, max(m.Tier, timerTier), max(maxVelocity, float64(m.MaxVelocity))}

		mine, want := fingerprint(have[m.Name]), fingerprint(wanted[m.Name])
		switch {
		case want == "" || want == was.zones:
		case mine == want:
			now.zones = want
		case mine == was.zones:
			if _, err := tx.Exec("DELETE FROM mapzones WHERE map = ?", m.Name); err != nil {
				return err
			}
			for _, z := range wanted[m.Name] {
				if err := insert(tx, z); err != nil {
					return err
				}
			}
			now.zones = want
			r.Maps, r.Zones = r.Maps+1, r.Zones+len(wanted[m.Name])
		default:
			r.Kept = append(r.Kept, m.Name)
		}

		// Tier and max velocity. A value that is neither ours nor the timer's default was set in game.
		if !known {
			was.tier, was.velocity = timerTier, timerVelocity
		}
		row := entry{"", now.tier, now.velocity}
		if exists && is.tier != was.tier {
			row.tier = is.tier
		}
		if exists && is.velocity != was.velocity {
			row.velocity = is.velocity
		}
		if !exists || row != is {
			if _, err := tx.Exec("INSERT OR REPLACE INTO maptiers (map, tier, maxvelocity) VALUES (?, ?, ?)", m.Name, row.tier, row.velocity); err != nil {
				return err
			}
		}
		if !known || now != was {
			if _, err := tx.Exec("INSERT OR REPLACE INTO localsurf_import (map, zones, tier, maxvelocity) VALUES (?, ?, ?, ?)", m.Name, now.zones, now.tier, now.velocity); err != nil {
				return err
			}
		}
	}
	return nil
}

func Best(path string) (map[string]int, error) {
	out := map[string]int{}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	fail := func(err error) (map[string]int, error) {
		return nil, fmt.Errorf("your times could not be read (%s): %w", path, err)
	}
	db, err := open(path, "ro")
	if err != nil {
		return fail(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'playertimes'").Scan(&n); err != nil {
		return fail(err)
	} else if n == 0 {
		return out, nil
	}
	rows, err := db.Query("SELECT map, MIN(time) FROM playertimes WHERE track = 0 AND style = 0 GROUP BY map")
	if err != nil {
		return fail(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var seconds float64
		if err := rows.Scan(&name, &seconds); err != nil {
			return fail(err)
		}
		out[name] = int(math.Round(seconds * 1000))
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	return out, nil
}

func Zoned(path string) (map[string]bool, error) {
	out := map[string]bool{}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	fail := func(err error) (map[string]bool, error) {
		return nil, fmt.Errorf("the timer's zones could not be read (%s): %w", path, err)
	}
	db, err := open(path, "ro")
	if err != nil {
		return fail(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT map FROM mapzones WHERE track = 0 AND type IN (?, ?) GROUP BY map HAVING COUNT(DISTINCT type) = 2", Start, End)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return fail(err)
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	return out, nil
}

func Of(path, name string) ([]Zone, string, error) {
	fail := func(err error) ([]Zone, string, error) {
		return nil, "", fmt.Errorf("the timer's zones could not be read (%s): %w", path, err)
	}
	db, err := open(path, "ro")
	if err != nil {
		return fail(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback()
	all, err := readZones(tx)
	if err != nil {
		return fail(err)
	}
	zs := byMap(all)[name]
	return zs, fingerprint(zs), nil
}

// open waits a few seconds if the timer is just writing. mode is "ro" or "rwc".
func open(path, mode string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func insert(tx *sql.Tx, z Zone) error {
	args := []any{z.Map, z.Type}
	for _, v := range z.Box {
		args = append(args, v)
	}
	args = append(args, z.Track, z.Flags, z.Data, z.SpeedLimit, z.Form, z.Target)
	_, err := tx.Exec("INSERT INTO mapzones ("+columns+") VALUES (?"+strings.Repeat(", ?", len(args)-1)+")", args...)
	return err
}

func readEntries(tx *sql.Tx, query string) (map[string]entry, error) {
	rows, err := tx.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]entry{}
	for rows.Next() {
		var name string
		var e entry
		if err := rows.Scan(&name, &e.zones, &e.tier, &e.velocity); err != nil {
			return nil, err
		}
		out[name] = e
	}
	return out, rows.Err()
}

func readZones(tx *sql.Tx) ([]Zone, error) {
	q := columns
	for _, c := range []string{"type", "corner1_x", "corner1_y", "corner1_z", "corner2_x", "corner2_y", "corner2_z", "form"} {
		q = strings.Replace(q, " "+c, " IFNULL("+c+", 0)", 1) // these may be NULL in hand-made rows
	}
	rows, err := tx.Query("SELECT " + strings.Replace(q, " target", " IFNULL(target, '')", 1) + " FROM mapzones")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Zone
	for rows.Next() {
		var z Zone
		to := []any{&z.Map, &z.Type}
		for i := range z.Box {
			to = append(to, &z.Box[i])
		}
		if err := rows.Scan(append(to, &z.Track, &z.Flags, &z.Data, &z.SpeedLimit, &z.Form, &z.Target)...); err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

func byMap(zs []Zone) map[string][]Zone {
	out := map[string][]Zone{}
	for _, z := range zs {
		out[z.Map] = append(out[z.Map], z)
	}
	return out
}

func fingerprint(zs []Zone) string {
	if len(zs) == 0 {
		return ""
	}
	lines := make([]string, len(zs))
	for i, z := range zs {
		lines[i] = z.line()
	}
	sort.Strings(lines)
	sum := sha1.Sum([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}
