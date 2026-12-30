package app

import (
	"errors"
	"io/fs"
	"log"
	"os"

	"surflauncher/contract"
	"surflauncher/internal/analysis"
	"surflauncher/internal/bsp"
	"surflauncher/internal/replay"
	"surflauncher/internal/zones"
)

func (b *Backend) ready() (*place, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.at == nil || !b.s.Setup.Done {
		return nil, conflict("Finish setup first.")
	}
	return b.at, nil
}

func (b *Backend) Analyze(name string) (contract.Analysis, error) {
	none := contract.Analysis{Sections: []contract.Section{}}
	at, err := b.ready()
	if err != nil {
		return none, err
	}
	all, _, err := zones.Of(zones.File(at.Server), name)
	if err != nil {
		return none, err
	}
	if !zones.Complete(all)[name] {
		return none, nil
	}
	var course []zones.Zone
	for _, z := range all {
		if z.Track == 0 {
			course = append(course, z)
		}
	}
	saved, err := at.runs.List(name)
	if err != nil {
		log.Print("saved runs: ", err)
	}
	var files []string
	for _, r := range saved {
		if r.Track == 0 {
			files = append(files, r.File)
		}
	}
	var mine []analysis.Run
	for _, f := range append(files, at.runs.TimersOwn(name)...) { // saved ones first: with the same time, those are used
		if r := readRun(f); r != nil && r.Map == name && r.Style == 0 && r.Track == 0 {
			mine = append(mine, analysis.RunOf(r))
		}
	}
	var wr *analysis.Run
	if f := at.wrs.Run(name); f != "" && b.set.Get().WorldRecords {
		if r := readRun(f); r != nil {
			run := analysis.RunOf(r)
			wr = &run
		}
	}
	return analysis.Analyze(mine, wr, course), nil
}

func readRun(file string) *replay.Replay {
	raw, err := os.ReadFile(file)
	if err == nil {
		var r *replay.Replay
		if r, err = replay.Read(raw); err == nil {
			return r
		}
	}
	if !errors.Is(err, fs.ErrNotExist) {
		log.Printf("%s: %v", file, err)
	}
	return nil
}

func (b *Backend) Mesh(name string) ([]byte, error) {
	at, err := b.ready()
	if err != nil {
		return nil, err
	}
	m, _ := b.o.Catalog.ByName(name)
	b.mu.Lock()
	have := b.s.Installed[name] > 0
	b.mu.Unlock()
	if !have {
		return nil, conflict("Launch the map once to see it here.")
	}
	b.drawing.Lock()
	defer b.drawing.Unlock()
	if key := name + " " + m.SHA1; b.drawn != key {
		faces, err := bsp.ReadMesh(at.maps.File(name))
		if err != nil {
			log.Printf("drawing %s: %v", name, err)
			return nil, conflict("This map can't be drawn.")
		}
		b.drawn, b.mesh = key, bsp.Pack(faces)
	}
	return b.mesh, nil
}
