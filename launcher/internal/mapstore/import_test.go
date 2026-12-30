package mapstore

import (
	"bytes"
	"compress/bzip2"
	"context"
	_ "embed"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

//go:embed testdata/import.bsp.bz2
var ownPacked []byte // testkit's course, made with the bzip2 program

var ownMap = func() []byte {
	b, err := io.ReadAll(bzip2.NewReader(bytes.NewReader(ownPacked)))
	if err != nil {
		panic(err)
	}
	return b
}()

func TestNameOf(t *testing.T) {
	for path, want := range map[string]string{
		"/x/surf_a.bsp": "surf_a", "Surf_B2.BSP": "surf_b2", "surf_c.v1.bsp.bz2": "surf_c.v1", "SURF-D.Bsp.BZ2": "surf-d",
		"": "", "surf_a": "", "surf_a.bz2": "", "surf_a.txt": "", ".bsp": "", "surf a.bsp": "", "surf_a;quit.bsp": "", "-game.bsp": "", "_start.bsp": "", "..bsp": "", "surf_é.bsp": "",
		strings.Repeat("a", 61) + ".bsp": "",
	} {
		got, err := NameOf(path)
		var p *Problem
		if got != want || (err == nil) != (want != "") || err != nil && !errors.As(err, &p) {
			t.Errorf("%q: got %q, %v", path, got, err)
		}
	}
}

func TestImport(t *testing.T) {
	for file, content := range map[string][]byte{"Surf_Test.bsp": ownMap, "surf_test.bsp.bz2": ownPacked} {
		s := newStore(t, "")
		own := filepath.Join(t.TempDir(), file)
		put(t, own, content)
		m, err := s.Import(context.Background(), own)
		if err != nil || m.Name != "surf_test" || m.Size != int64(len(ownMap)) || m.SHA1 == "" {
			t.Fatal(m, err)
		}
		server, download, _ := s.paths()
		has(t, server, ownMap)
		has(t, download, ownMap)
		has(t, own, content)
		if a, _ := os.Stat(server); !same(a, download) || same(a, own) {
			t.Error("the server and the game share one file, and the user's own is another")
		}
		clean(t, s)
		if err := s.Install(context.Background(), m, quiet); err != nil {
			t.Error("launching it needs no download: ", err)
		}
		if _, err := s.Import(context.Background(), own); err != nil {
			t.Error("the same file again, after an interrupted import: ", err)
		}

		if err := s.Remove(m.Name); err != nil {
			t.Fatal(err)
		}
		missing(t, server)
		missing(t, download)
		has(t, own, content)
		var p *Problem
		if err := s.Install(context.Background(), m, quiet); !errors.As(err, &p) || !strings.Contains(p.Detail, "import") {
			t.Errorf("a lost file can't be downloaded: %v", err)
		}
	}
}

func same(a os.FileInfo, path string) bool {
	b, err := os.Stat(path)
	return err == nil && os.SameFile(a, b)
}

func TestImportFromTheGame(t *testing.T) {
	s := newStore(t, "")
	server, _, maps := s.paths()
	put(t, maps, ownMap)
	if _, err := s.Import(context.Background(), maps); err != nil {
		t.Fatal(err)
	}
	if a, _ := os.Stat(server); !same(a, maps) {
		t.Error("it should take up space once")
	}
	clean(t, s)
	s.Remove("surf_test")
	has(t, maps, ownMap)
}

func TestImportFromTheGamesDownloads(t *testing.T) {
	s := newStore(t, "")
	server, download, _ := s.paths()
	put(t, download, ownMap)
	if _, err := s.Import(context.Background(), download); err != nil {
		t.Fatal(err)
	}
	if a, _ := os.Stat(server); !same(a, download) {
		t.Error("it should take up space once")
	}
	if err := s.Remove("surf_test"); err != nil {
		t.Fatal(err)
	}
	missing(t, server)
	has(t, download, ownMap)
}

func TestOnlyFilesOnThisPCAreImported(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("paths to other computers are a Windows matter")
	}
	for path, want := range map[string]bool{`C:\maps\surf_a.bsp`: true, `\\laptop\maps\surf_a.bsp`: false, `\\?\UNC\laptop\maps\surf_a.bsp`: false, `surf_a.bsp`: false, `C:surf_a.bsp`: false} {
		if OnThisPC(path) != want {
			t.Errorf("%s: want %v", path, want)
		}
	}
	var p *Problem
	if _, err := newStore(t, "").Import(context.Background(), `\\127.0.0.1\nowhere\surf_test.bsp`); !errors.As(err, &p) || !strings.Contains(p.Detail, "this PC") {
		t.Errorf("got %v", err)
	}
}

func TestImportSetsTheGamesOtherVersionAside(t *testing.T) {
	s := newStore(t, "")
	_, download, _ := s.paths()
	put(t, download, []byte("another version"))
	own := filepath.Join(t.TempDir(), "surf_test.bsp")
	put(t, own, ownMap)
	if _, err := s.Import(context.Background(), own); err != nil {
		t.Fatal(err)
	}
	has(t, download, ownMap)
	s.Remove("surf_test")
	has(t, download, []byte("another version"))
}

func TestImportsThatMustFail(t *testing.T) {
	newer := bytes.Clone(ownMap)
	newer[4] = 21
	for name, content := range map[string][]byte{
		"empty": {}, "text": []byte("hello"), "long text": bytes.Repeat([]byte("hello"), 1000), "another game": newer, "only the start": ownMap[:1036],
		"cut off": ownMap[:len(ownMap)-200], "packed, cut off": ownPacked[:len(ownPacked)/2], "packed nonsense": append([]byte("BZh9"), ownMap...),
		"folder": nil,
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t, "")
			own := filepath.Join(t.TempDir(), "surf_test.bsp")
			if content == nil {
				os.Mkdir(own, 0o755)
			} else {
				put(t, own, content)
			}
			_, err := s.Import(context.Background(), own)
			var p *Problem
			if !errors.As(err, &p) {
				t.Errorf("got %v", err)
			}
			server, download, _ := s.paths()
			missing(t, server)
			missing(t, download)
			clean(t, s)
		})
	}

	own := filepath.Join(t.TempDir(), "surf_test.bsp")
	put(t, own, ownMap)
	var p *Problem

	s := newStore(t, "")
	server, _, _ := s.paths()
	put(t, server, []byte("the server's own"))
	if _, err := s.Import(context.Background(), own); !errors.As(err, &p) {
		t.Errorf("another map with this name: %v", err)
	}
	has(t, server, []byte("the server's own"))
	clean(t, s)

	s = newStore(t, "")
	s.free = func(string) (int64, error) { return 1000, nil }
	if _, err := s.Import(context.Background(), own); !errors.As(err, &p) || !strings.Contains(p.Detail, "space") {
		t.Errorf("full disk: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newStore(t, "").Import(ctx, own); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := newStore(t, "").Import(context.Background(), own+"x.bsp"); !errors.As(err, &p) {
		t.Errorf("no such file: %v", err)
	}
}
