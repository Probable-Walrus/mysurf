package mapdata

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"surflauncher/internal/catalog"
	"surflauncher/internal/zones"
)

type Row struct {
	Name, SHA1         string
	Size, DownloadSize int64
}

type Tier struct {
	Tier        int
	Kind        string
	Parts       int
	Bonuses     int
	MaxVelocity int
}

var (
	nameRE  = regexp.MustCompile(`^surf_[a-z0-9_.\-]+$`)
	shaRE   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	tierRE  = regexp.MustCompile(`<summary>Tier (\d)`)
	mapRE   = regexp.MustCompile(`^- \[[ x]\] (surf_\S+)(.*)$`)
	partRE  = regexp.MustCompile(`(\d+) (stage|checkpoint|bonus)`)
	velRE   = regexp.MustCompile(`maxvel: (\d+)`)
	zoneRE  = regexp.MustCompile("^INSERT INTO `mapzones` \\([^)]*\\) VALUES \\('([^']+)', (.*), '([^'\t]*)'\\);\\s*$")
	columns = "mapname,sha1,filesize,filesize_bz2,url"
)

// ParseList reads the mirror's CSV, sorted by name. Any odd row is an error, because these values become paths and URLs.
func ParseList(r io.Reader) ([]Row, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) < 2 || strings.Join(recs[0], ",") != columns {
		return nil, errors.New("map list is empty or its columns changed")
	}
	seen, out := map[string]bool{}, make([]Row, 0, len(recs)-1)
	for _, f := range recs[1:] {
		size, e1 := strconv.ParseInt(f[2], 10, 64)
		dl, e2 := strconv.ParseInt(f[3], 10, 64)
		if !nameRE.MatchString(f[0]) || !shaRE.MatchString(f[1]) || e1 != nil || e2 != nil || size <= 0 || dl <= 0 || seen[f[0]] {
			return nil, fmt.Errorf("bad or repeated row: %v", f)
		}
		seen[f[0]] = true
		out = append(out, Row{f[0], f[1], size, dl})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func ParseTiers(readme string) map[string]Tier {
	out, tier := map[string]Tier{}, 0
	for _, line := range strings.Split(readme, "\n") {
		line = strings.TrimRight(line, "\r")
		if m := tierRE.FindStringSubmatch(line); m != nil {
			tier, _ = strconv.Atoi(m[1])
			continue
		}
		m := mapRE.FindStringSubmatch(line)
		if m == nil || tier == 0 {
			continue
		}
		t := Tier{Tier: tier}
		for _, p := range partRE.FindAllStringSubmatch(m[2], -1) {
			n, _ := strconv.Atoi(p[1])
			switch p[2] {
			case "stage":
				t.Kind, t.Parts = "staged", n
			case "checkpoint":
				t.Kind, t.Parts = "linear", n
			case "bonus":
				t.Bonuses = n
			}
		}
		if v := velRE.FindStringSubmatch(m[2]); v != nil {
			t.MaxVelocity, _ = strconv.Atoi(v[1])
		}
		out[m[1]] = t
	}
	return out
}

func ParseZones(r io.Reader) ([]zones.Zone, error) {
	var out []zones.Zone
	seen, sc := map[zones.Zone]bool{}, bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		m := zoneRE.FindStringSubmatch(sc.Text())
		if m == nil {
			return nil, fmt.Errorf("not a zone: %.200s", sc.Text())
		}
		z, err := zones.FromColumns(append(append([]string{m[1]}, strings.Split(m[2], ", ")...), m[3]))
		if err != nil {
			return nil, err
		}
		if !seen[z] {
			seen[z] = true
			out = append(out, z)
		}
	}
	return out, sc.Err()
}

var jsonTypes = map[string]int{"start": zones.Start, "end": zones.End, "stage": 2, "checkpoint": 3, "respawn": 6}

// ParseJSONZones reads one of surf-zones' z/<map>.json files. They don't state a speed limit, so they get 3: the timer's
// default, and what nearly every zone in surfzones.sql has.
func ParseJSONZones(name string, r io.Reader) ([]zones.Zone, error) {
	var in []struct {
		Type              string
		A                 [3]float64 `json:"point_a"`
		B                 [3]float64 `json:"point_b"`
		Dest              [3]float64
		ID, Track         int
		Flags, Data, Form int
		Target            string
	}
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	var out []zones.Zone
	for _, j := range in {
		t, ok := jsonTypes[j.Type]
		if !ok {
			return nil, fmt.Errorf("%s: unknown zone type %q", name, j.Type)
		}
		z := zones.Zone{Map: name, Type: t, Track: j.Track, Flags: j.Flags, Data: j.Data, SpeedLimit: 3, Form: j.Form, Target: j.Target}
		copy(z.Box[0:], j.A[:])
		copy(z.Box[3:], j.B[:])
		copy(z.Box[6:], j.Dest[:])
		out = append(out, z)
	}
	return out, nil
}

func JoinZones(rows []Row, sql []zones.Zone, extra map[string][]zones.Zone) []zones.Zone {
	per := map[string][]zones.Zone{}
	for _, z := range sql {
		per[z.Map] = append(per[z.Map], z)
	}
	var out []zones.Zone
	for _, r := range rows {
		if zs, ok := extra[r.Name]; ok {
			out = append(out, zs...)
		} else {
			out = append(out, per[r.Name]...)
		}
	}
	return out
}

func Build(rows []Row, tiers map[string]Tier, zoned map[string]bool, pictures map[string]int) []catalog.Map {
	out := make([]catalog.Map, 0, len(rows))
	for _, r := range rows {
		t, pic := tiers[r.Name], -1
		if i, ok := pictures[r.Name]; ok {
			pic = i
		}
		out = append(out, catalog.Map{Name: r.Name, Tier: t.Tier, Kind: t.Kind, Parts: t.Parts, Bonuses: t.Bonuses, MaxVelocity: t.MaxVelocity,
			Zones: zoned[r.Name], Picture: pic, Size: r.Size, DownloadSize: r.DownloadSize, SHA1: r.SHA1})
	}
	return out
}
