package serverpack

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Source struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	License string `json:"license"`
	Use     string `json:"use"` // "install": downloaded by setup. Anything else is built into the pack
	OS      string `json:"os,omitempty"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`

	Path     string   `json:"path,omitempty"`
	Latest   []string `json:"latest,omitempty"`
	Optional bool     `json:"optional,omitempty"`
}

type Manifest struct {
	Version string            `json:"version"`
	Install []Source          `json:"install"`
	Bundled []Source          `json:"bundled"`
	Sources map[string]string `json:"sources"` // hashes of server/, to notice a pack that wasn't rebuilt
}

type Pack struct {
	Manifest Manifest
	Files    map[string][]byte
	Licenses map[string][]byte
	Sources  map[string][]byte
}

//go:embed pack-windows.zip
var windows []byte

func Load() (*Pack, error) { return Read(windows) }

func Read(b []byte) (*Pack, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	p := &Pack{Files: map[string][]byte{}, Licenses: map[string][]byte{}, Sources: map[string][]byte{}}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		if name, ok := strings.CutPrefix(f.Name, "files/"); ok {
			if !filepath.IsLocal(name) {
				return nil, fmt.Errorf("bad path in the pack: %s", f.Name)
			}
			p.Files[name] = body
		} else if name, ok := strings.CutPrefix(f.Name, "licenses/"); ok {
			p.Licenses[name] = body
		} else if name, ok := strings.CutPrefix(f.Name, "sources/"); ok {
			p.Sources[name] = body
		} else if f.Name == "manifest.json" {
			if err := json.Unmarshal(body, &p.Manifest); err != nil {
				return nil, err
			}
		}
	}
	if p.Manifest.Version == "" {
		return nil, fmt.Errorf("the pack has no manifest")
	}
	return p, nil
}

// HashSources is how the pack remembers what it was built from: the server folder and the program that builds it.
// Line endings don't count.
func HashSources(dirs ...string) (map[string]string, error) {
	out := map[string]string{}
	add := func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		h := sha256.Sum256(bytes.ReplaceAll(b, []byte("\r"), nil))
		out[filepath.Base(filepath.Dir(p))+"/"+filepath.Base(p)] = hex.EncodeToString(h[:])
		return nil
	}
	for _, dir := range dirs {
		if err := filepath.WalkDir(dir, add); err != nil {
			return nil, err
		}
	}
	return out, nil
}
