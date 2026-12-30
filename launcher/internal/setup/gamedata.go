package setup

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"surflauncher/internal/serverpack"
)

// Game data: files that tell a plugin where things are inside the game, mostly as byte patterns to find in the game's
// libraries. After a game update a pattern can stop fitting (the plugin stays off, harmless) or fit a second place (the
// plugin would take the first one it finds).
//
// So before every start each file is held against the server's libraries. One that no longer fits is replaced by its
// authors' newest if that fits; otherwise every pattern that fits more than one place is taken out.

const (
	gamedataDir = "addons/sourcemod/gamedata/"
	dataLimit   = 1 << 20
	notFound    = `\x4D\x79\x53\x75\x72\x66\x3A\x20\x74\x61\x6B\x65\x6E\x20\x6F\x75\x74` // "MySurf: taken out", which no library holds
)

var libraries = map[string]string{"server": "cstrike/bin/server.dll", "engine": "bin/engine.dll"}

func (i *Installer) CheckData(ctx context.Context) (off []string) {
	libs := map[string][]byte{}
	lib := func(name string) []byte {
		if b, ok := libs[name]; ok {
			return b
		}
		var b []byte
		if p, ok := libraries[name]; ok {
			b, _ = os.ReadFile(filepath.Join(i.dir, filepath.FromSlash(p)))
		}
		libs[name] = b
		return b
	}
	var names []string
	for name := range i.pack.Files {
		if rest, ok := strings.CutPrefix(name, gamedataDir); ok && !strings.Contains(rest, "/") && strings.HasSuffix(rest, ".txt") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		now, err := os.ReadFile(i.path(name))
		if err != nil || len(misfits(now, lib)) == 0 {
			continue
		}
		src := i.dataSource(name)
		if newer := i.newerData(ctx, src, i.pack.Files[name], lib); newer != nil {
			if err := writeFile(i.path(name), newer); err == nil {
				log.Printf("game data: %s no longer fitted the game and was replaced by its authors' newest", path.Base(name))
				continue
			}
		}
		if fixed, changed := takeOut(now, lib); changed {
			if err := writeFile(i.path(name), fixed); err != nil {
				log.Printf("game data: %s fits more than one place and could not be changed: %v", path.Base(name), err)
			}
		}
		log.Printf("game data: %s does not fit this version of the game", path.Base(name))
		if !src.Optional {
			off = append(off, label(src, name))
		}
	}
	return off
}

func (i *Installer) dataSource(name string) serverpack.Source {
	for _, s := range i.pack.Manifest.Bundled {
		if s.Use == "data" && s.Path == name {
			return s
		}
	}
	return serverpack.Source{}
}

func label(s serverpack.Source, name string) string {
	if s.Name != "" {
		return strings.TrimSuffix(s.Name, ": game data")
	}
	return strings.TrimSuffix(path.Base(name), ".games.txt")
}

// newerData asks the authors. What comes back is only taken if it is text, says something about everything the pack's own
// file does, and fits the game.
func (i *Installer) newerData(ctx context.Context, s serverpack.Source, ours []byte, lib func(string) []byte) []byte {
	want := entries(ours)
	for _, url := range s.Latest {
		b, err := i.fetchText(ctx, url)
		if err != nil {
			log.Printf("game data: %s: %v", url, err)
			continue
		}
		have := entries(b)
		complete := len(have) > 0
		for name := range want {
			complete = complete && have[name]
		}
		if complete && len(misfits(b, lib)) == 0 {
			return b
		}
		log.Printf("game data: %s is not for this version of the game either", url)
	}
	return nil
}

func (i *Installer) fetchText(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "SurfLauncher")
	r, err := i.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("status %d", r.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, dataLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > dataLimit || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, fmt.Errorf("not a game data file")
	}
	return b, nil
}

type pattern struct {
	name, library string
	bytes         []byte
	any           []bool
	from, to      int
}

func misfits(text []byte, lib func(string) []byte) (out []pattern) {
	for _, p := range patterns(text) {
		if in := lib(p.library); in != nil && places(in, p) != 1 {
			out = append(out, p)
		}
	}
	return out
}

func takeOut(text []byte, lib func(string) []byte) (out []byte, changed bool) {
	out = bytes.Clone(text)
	bad := misfits(text, lib)
	for n := len(bad) - 1; n >= 0; n-- { // from the end, so the places before stay right
		p := bad[n]
		if places(lib(p.library), p) > 1 {
			out = append(out[:p.from:p.from], append([]byte(notFound), out[p.to:]...)...)
			changed = true
		}
	}
	return out, changed
}

func places(in []byte, p pattern) (n int) {
	first := 0
	for first < len(p.any) && p.any[first] {
		first++
	}
	if first == len(p.bytes) {
		return 2 // nothing to hold on to: it fits everywhere
	}
	for at := first; at <= len(in)-(len(p.bytes)-first) && n < 2; at++ {
		step := bytes.IndexByte(in[at:len(in)-(len(p.bytes)-first-1)], p.bytes[first])
		if step < 0 {
			break
		}
		at += step
		fits := true
		for k := first + 1; k < len(p.bytes) && fits; k++ {
			fits = p.any[k] || in[at-first+k] == p.bytes[k]
		}
		if fits {
			n++
		}
	}
	return n
}

// patterns reads the byte patterns for Counter-Strike: Source on Windows. One for the game itself replaces one of the same
// name for all games. A name of a function ("@...") is not a pattern, and neither is anything this reader doesn't understand.
func patterns(text []byte) []pattern {
	byName := map[string]pattern{}
	var order []string
	walk(text, func(keys []string, value string, from, to int) {
		if len(keys) != 5 || keys[0] != "Games" || keys[2] != "Signatures" || keys[1] != "#default" && keys[1] != "cstrike" {
			return
		}
		name := keys[3]
		p, seen := byName[name]
		if !seen {
			order = append(order, name)
			p = pattern{name: name, library: "server"}
		}
		switch keys[4] {
		case "library":
			p.library = value
		case "windows":
			p.bytes, p.any, p.from, p.to = nil, nil, from, to
			for rest := value; len(rest) >= 4 && rest[0] == '\\' && rest[1] == 'x'; rest = rest[4:] {
				var b byte
				if _, err := fmt.Sscanf(rest[2:4], "%02X", &b); err != nil {
					p.bytes = nil
					break
				}
				p.bytes, p.any = append(p.bytes, b), append(p.any, b == 0x2A)
			}
			if len(p.bytes)*4 != len(value) {
				p.bytes = nil
			}
		}
		byName[name] = p
	})
	var out []pattern
	for _, name := range order {
		if p := byName[name]; len(p.bytes) > 0 {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].from < out[b].from })
	return out
}

func entries(text []byte) map[string]bool {
	out := map[string]bool{}
	walk(text, func(keys []string, value string, from, to int) {
		if len(keys) >= 4 && keys[0] == "Games" && (keys[1] == "#default" || keys[1] == "cstrike") {
			out[keys[2]+"/"+keys[3]] = true
		}
	})
	return out
}

func walk(text []byte, with func(keys []string, value string, from, to int)) {
	var keys []string
	var word string
	have := false
	for at := 0; at < len(text); {
		switch c := text[at]; {
		case c == '/' && at+1 < len(text) && text[at+1] == '/':
			for at < len(text) && text[at] != '\n' {
				at++
			}
		case c == '{':
			if have {
				keys, have = append(keys, word), false
			}
			at++
		case c == '}':
			if len(keys) > 0 {
				keys = keys[:len(keys)-1]
			}
			have = false
			at++
		case c == '"':
			from := at + 1
			at = from
			for at < len(text) && text[at] != '"' {
				if text[at] == '\\' && at+1 < len(text) {
					at++
				}
				at++
			}
			if at >= len(text) {
				return
			}
			if have {
				with(append(keys[:len(keys):len(keys)], word), string(text[from:at]), from, at)
				have = false
			} else {
				word, have = string(text[from:at]), true
			}
			at++
		default:
			at++
		}
	}
}
