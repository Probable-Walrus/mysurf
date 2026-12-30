package mapstore

import (
	"bufio"
	"compress/bzip2"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"surflauncher/internal/bsp"
	"surflauncher/internal/catalog"
)

const (
	maxImport = int64(2 << 30) // a map can't be bigger: it counts in signed 32-bit numbers
	maxName   = 60
)

func NameOf(path string) (string, error) {
	file := strings.ToLower(filepath.Base(path))
	name, ok := strings.CutSuffix(strings.TrimSuffix(file, ".bz2"), ".bsp")
	if !ok {
		return "", &Problem{Detail: "Choose a map: a file that ends in .bsp or .bsp.bz2."}
	}
	if !catalog.ValidName(name) {
		return "", &Problem{Detail: fmt.Sprintf("Map names can only have the letters a to z, digits, _, - and dots, and at most %d characters. Rename the file and import it again.", maxName)}
	}
	return name, nil
}

func (s *Store) Import(ctx context.Context, path string) (m catalog.Map, err error) {
	if m.Name, err = NameOf(path); err != nil {
		return m, err
	}
	if !OnThisPC(path) {
		return m, &Problem{Detail: "Choose a file on this PC. Copy a map from another computer here first."}
	}
	m.Kind, m.Picture = catalog.Custom, -1
	server, games := s.serverFile(m.Name), s.gameFiles(m.Name)
	if err := os.MkdirAll(filepath.Dir(server), 0o755); err != nil {
		return m, &Problem{"Couldn't create the server's map folder.", err}
	}
	part := server + ".import" + partSuffix
	defer os.Remove(part)
	if err := s.unpack(ctx, path, part, &m); err != nil {
		return m, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case sizeOf(server) >= 0: // put there by hand, or an import that was interrupted
		if !sameContent(part, server, m) {
			return m, &Problem{Detail: "The server already has another map with this name. Rename your file and import it again."}
		}
	default:
		from := part
		for _, g := range games {
			if sizeOf(g) == m.Size && hashOf(g) == m.SHA1 {
				from = g
			}
		}
		if from == part {
			err = os.Rename(part, server)
		} else {
			err = s.place(from, server)
		}
		if err != nil {
			return m, &Problem{"Couldn't save the map. Stop the server and try again.", err}
		}
	}
	return m, s.share(server, games, m)
}

func (s *Store) unpack(ctx context.Context, path, part string, m *catalog.Map) error {
	in, err := os.Open(path)
	if err != nil {
		return &Problem{"That file can't be opened.", err}
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return &Problem{"That file can't be opened.", err}
	}
	packed := bufio.NewReaderSize(&cancellable{ctx, in}, 256<<10)
	from := io.Reader(packed)
	if start, _ := packed.Peek(3); string(start) == "BZh" {
		from = bzip2.NewReader(packed)
	}

	head := make([]byte, bsp.HeaderSize)
	if _, err := io.ReadFull(from, head); ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil {
		return &Problem{"That file isn't a map, or it is damaged.", err}
	}
	least, err := bsp.CheckHeader(head)
	switch {
	case errors.Is(err, bsp.ErrVersion):
		return &Problem{"That map was made for another game. Counter-Strike: Source can't load it.", err}
	case err != nil || least > maxImport:
		return &Problem{"That file isn't a map, or it is damaged.", err}
	}
	if err := s.checkSpace(max(least, st.Size())); err != nil {
		return err
	}

	f, err := os.Create(part)
	if err != nil {
		return &Problem{"Couldn't write to the server's map folder.", err}
	}
	defer f.Close()
	disk, sum := &diskWriter{f: f}, sha1.New()
	n, err := io.Copy(io.MultiWriter(disk, sum), io.LimitReader(io.MultiReader(strings.NewReader(string(head)), from), maxImport+1))
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case disk.err != nil:
		return &Problem{"Couldn't save the map. The disk may be full.", disk.err}
	case err != nil || n < least || n > maxImport:
		return &Problem{"That map is damaged or incomplete. Get the file again.", err}
	}
	if err := f.Close(); err != nil {
		return &Problem{"Couldn't save the map. The disk may be full.", err}
	}
	m.Size, m.SHA1 = n, hex.EncodeToString(sum.Sum(nil))
	return nil
}

// OnThisPC says whether a path is on one of this PC's drives. Opening a path on another computer (\\name\folder) makes Windows
// sign in there, so paths that come from outside are only used when this says yes.
func OnThisPC(path string) bool {
	if runtime.GOOS != "windows" {
		return filepath.IsAbs(path)
	}
	drive := filepath.VolumeName(path)
	return len(drive) == 2 && drive[1] == ':' && filepath.IsAbs(path)
}

type cancellable struct {
	ctx context.Context
	r   io.Reader
}

func (c *cancellable) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}
