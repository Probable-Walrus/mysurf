package mapdata

import (
	"strings"
	"testing"

	"surflauncher/internal/zones"
)

const list = `mapname,sha1,filesize,filesize_bz2,url
surf_b,` + shaB + `,2000,900,https://example.com/b
surf_a,` + shaA + `,1000,1200,
`
const (
	shaA = "c94e88c76ed08fdd80d25ac8e58505324b5f973d"
	shaB = "4a0a09891d51df047a5bd0ac5d911ee9294d7af3"
)

func TestParseList(t *testing.T) {
	got, err := ParseList(strings.NewReader(list))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "surf_a" || got[1].Name != "surf_b" {
		t.Fatalf("want surf_a then surf_b, got %+v", got)
	}
	if got[1].SHA1 != shaB || got[1].Size != 2000 || got[1].DownloadSize != 900 {
		t.Fatalf("wrong fields: %+v", got[1])
	}
}

func TestParseListRejectsBadRows(t *testing.T) {
	head := "mapname,sha1,filesize,filesize_bz2,url\n"
	for name, row := range map[string]string{
		"path in name": "../surf_a," + shaA + ",1,1,",
		"short hash":   "surf_a,abc,1,1,",
		"bad size":     "surf_a," + shaA + ",x,1,",
		"duplicate":    "surf_a," + shaA + ",1,1,\nsurf_a," + shaA + ",1,1,",
		"no rows":      "",
	} {
		if _, err := ParseList(strings.NewReader(head + row)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := ParseList(strings.NewReader("name,hash\nsurf_a,1")); err == nil {
		t.Error("changed columns: want an error")
	}
}

func TestParseTiers(t *testing.T) {
	got := ParseTiers(`intro
- [x] surf_not_in_a_tier - 2 stages
<summary>Tier 1 (2/2)</summary>
- [x] surf_a - 5 stages, 1 bonus - maxvel: 5000
  - Stage 3 skip needs lasers
- [ ] surf_b - 3 checkpoints
<summary>Tier 8 (0/1)</summary>
- [ ] surf_c - 1 stage, 2 bonuses
- [ ] surf_d
`)
	want := map[string]Tier{
		"surf_a": {1, "staged", 5, 1, 5000},
		"surf_b": {1, "linear", 3, 0, 0},
		"surf_c": {8, "staged", 1, 2, 0},
		"surf_d": {8, "", 0, 0, 0},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d maps: %+v", len(got), got)
	}
	for n, w := range want {
		if got[n] != w {
			t.Errorf("%s: got %+v, want %+v", n, got[n], w)
		}
	}
}

func TestZones(t *testing.T) {
	row := func(m, typ, track string) string {
		return "INSERT INTO `mapzones` (`map`, `type`) VALUES ('" + m + "', " + typ + ", -1, 2.5, 3, 4, 5, 6, 0, 0, 0, " + track + ", 16, 2, 3, 1, 'C62 4B');\n"
	}
	got, err := ParseZones(strings.NewReader(row("surf_a", "0", "0") + row("surf_a", "0", "0") + row("surf_a", "1", "0") +
		row("surf_b", "0", "0") + row("surf_b", "1", "1") + row("surf_elsewhere", "1", "0")))
	if err != nil || len(got) != 5 {
		t.Fatalf("the repeated row should be dropped: %v %v", got, err)
	}
	want := zones.Zone{Map: "surf_a", Box: [9]float64{-1, 2.5, 3, 4, 5, 6}, Flags: 16, Data: 2, SpeedLimit: 3, Form: 1, Target: "C62 4B"}
	if got[0] != want {
		t.Errorf("got %+v", got[0])
	}
	if c := zones.Complete(got); !c["surf_a"] || len(c) != 1 {
		t.Errorf("a bonus end does not complete the main course: %v", c)
	}
	if _, err := ParseZones(strings.NewReader("DROP TABLE mapzones;")); err == nil {
		t.Error("an odd line was accepted")
	}

	extra, err := ParseJSONZones("surf_b", strings.NewReader(`[{"id": 1, "type": "start", "track": 0, "point_a": [1, 2, 3], "point_b": [4, 5, 6.5]},
		{"id": 2, "type": "end", "track": 0, "form": 2, "target": "end_tp", "point_a": [1, 2, 3], "point_b": [4, 5, 6]}]`))
	if err != nil || extra[0] != (zones.Zone{Map: "surf_b", Box: [9]float64{1, 2, 3, 4, 5, 6.5}, SpeedLimit: 3}) || extra[1].Target != "end_tp" || extra[1].Form != 2 {
		t.Errorf("got %+v %v", extra, err)
	}
	if _, err := ParseJSONZones("x", strings.NewReader(`[{"type": "new kind"}]`)); err == nil {
		t.Error("an unknown type was accepted")
	}

	rows, _ := ParseList(strings.NewReader(list))
	all := JoinZones(rows, got, map[string][]zones.Zone{"surf_b": extra})
	if len(all) != 4 || all[0].Map != "surf_a" || all[2] != extra[0] || all[3] != extra[1] {
		t.Errorf("got %+v", all)
	}
}

func TestBuild(t *testing.T) {
	rows, _ := ParseList(strings.NewReader(list))
	got := Build(rows, map[string]Tier{"surf_a": {3, "staged", 4, 1, 5000}}, map[string]bool{"surf_b": true}, map[string]int{"surf_b": 7})
	a, b := got[0], got[1]
	if a.Tier != 3 || a.Kind != "staged" || a.Parts != 4 || a.MaxVelocity != 5000 || a.Zones || a.Picture != -1 {
		t.Errorf("surf_a: %+v", a)
	}
	if b.Tier != 0 || b.Kind != "" || !b.Zones || b.Picture != 7 {
		t.Errorf("surf_b: %+v", b)
	}
}
