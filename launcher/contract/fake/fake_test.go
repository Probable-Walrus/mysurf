package fake

import (
	"testing"
	"time"

	"surflauncher/contract/contracttest"
	"surflauncher/internal/catalog"
)

func TestKeepsTheContract(t *testing.T) {
	contracttest.Run(t, func(t *testing.T, s contracttest.Start) contracttest.Env {
		cat, err := catalog.Load()
		if err != nil {
			t.Fatal(err)
		}
		speed := time.Millisecond / 5
		if s.Watch {
			speed = 4 * time.Millisecond
		}
		if s.Slow {
			speed = time.Second
		}
		b, err := New(Options{Catalog: cat, Dir: t.TempDir(), Tick: speed, FirstRun: s.FirstRun, NoGame: s.NoGame, FailDownload: s.FailDownload})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.Close)
		return contracttest.Env{Backend: b, Catalog: cat, Installed: "surf_kitsune", Missing: "surf_forgotten",
			GoodGame: GameDir, BadGame: `C:\Windows`, NewServer: ServerDir, OldServer: OldServerDir,
			MapFile: MapFile, MapFileName: "surf_my_own_map_b3"}
	})
}
