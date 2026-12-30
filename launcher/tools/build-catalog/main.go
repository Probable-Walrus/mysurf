package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"surflauncher/internal/catalog/mapdata"
	"surflauncher/internal/zones"
)

// Known mistakes in the KSF list, each checked against the mirror's full list (maps_index.html.csv), which has them right.
var typos = map[string]string{
	"surf_injection_njv,6d5a17f8bb713091ccf52855d93879cb79e1bd13m,": "surf_injection_njv,6d5a17f8bb713091ccf52855d93879cb79e1bd13,",
}

func main() {
	log.SetFlags(0)
	list := flag.String("list", "", "the mirror's KSF map list (CSV)")
	tiers := flag.String("tiers", "", "the surf-zones README")
	sql := flag.String("zones", "", "the timer's surfzones.sql")
	jsonDir := flag.String("json-zones", "", "folder with surf-zones' JSON files, for maps surfzones.sql doesn't have complete")
	pics := flag.String("pictures", "internal/catalog/pictures.json", "written by tools/build-pictures")
	out := flag.String("out", "internal/catalog/maps.json", "map list to write")
	zonesOut := flag.String("zones-out", "internal/zones/zones.tsv.gz", "zones to write")
	flag.Parse()

	csv := string(read(*list))
	for wrong, right := range typos {
		if !strings.Contains(csv, wrong) {
			log.Printf("note: %q is no longer in the list, remove it from typos", wrong)
		}
		csv = strings.ReplaceAll(csv, wrong, right)
	}
	rows, err := mapdata.ParseList(strings.NewReader(csv))
	check(err)
	timer, err := mapdata.ParseZones(bytes.NewReader(read(*sql)))
	check(err)
	files, err := filepath.Glob(filepath.Join(*jsonDir, "*.json"))
	check(err)
	extra := map[string][]zones.Zone{}
	for _, f := range files {
		n := strings.TrimSuffix(filepath.Base(f), ".json")
		extra[n], err = mapdata.ParseJSONZones(n, bytes.NewReader(read(f)))
		check(err)
	}
	all := mapdata.JoinZones(rows, timer, extra)
	check(os.WriteFile(*zonesOut, zones.Encode(all), 0o644))
	zoned := zones.Complete(all)
	var prints []struct {
		Name string `json:"name"`
	}
	check(json.Unmarshal(read(*pics), &prints))
	pictures := map[string]int{}
	for i, p := range prints {
		pictures[p.Name] = i
	}
	maps := mapdata.Build(rows, mapdata.ParseTiers(string(read(*tiers))), zoned, pictures)

	var b bytes.Buffer
	b.WriteString("[\n")
	for i, m := range maps {
		line, err := json.Marshal(m)
		check(err)
		b.Write(line)
		if i < len(maps)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]\n")
	check(os.WriteFile(*out, b.Bytes(), 0o644))
	fmt.Printf("%s: %d maps, %d with a timer\n%s: %d zones, %d maps from JSON\n", *out, len(maps), len(zoned), *zonesOut, len(all), len(extra))
}

func read(p string) []byte { b, err := os.ReadFile(p); check(err); return b }
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
