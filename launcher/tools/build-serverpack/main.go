package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"surflauncher/internal/serverpack"
)

// The timer's plugins we use. Left out on purpose: choosing maps and time limits (the app does that), its HUD (ours is
// localsurf_hud), chat ranks, sounds, and everything that asks other websites.
var timerPlugins = []string{"core", "zones", "wr", "rankings", "stats", "misc", "checkpoints", "replay-recorder", "replay-playback"}

// On a LAN-only server the game may not tell who a player is, and the timer then saves nothing without saying so.
// Only one person can ever connect, so a fixed number is enough. Every use in the timer is replaced when compiling.
const steamID = `
stock int LocalSurf_SteamID(int client, bool validate = true)
{
	int id = GetSteamAccountID(client, validate);
	return id == 0 && !IsFakeClient(client) ? 1 : id;
}
`

func main() {
	log.SetFlags(0)
	server := flag.String("server", "../server", "our own sources")
	cache := flag.String("cache", filepath.Join(os.TempDir(), "surf-serverpack"), "downloads are kept here")
	goos := flag.String("os", "windows", "windows, or linux to try it")
	out := flag.String("out", "", "file to write (default internal/serverpack/pack-<os>.zip)")
	flag.Parse()
	if *out == "" {
		*out = "internal/serverpack/pack-" + *goos + ".zip"
	}

	var all []serverpack.Source
	check(json.Unmarshal(read(filepath.Join(*server, "versions.json")), &all))
	edits = readEdits(read(filepath.Join(*server, "timer.patch")))
	pack, m := map[string][]byte{}, serverpack.Manifest{Sources: hashes(*server)}
	// Plugins remember the path they were compiled from, so the compiler only ever sees paths inside this folder.
	work := filepath.Join(os.TempDir(), "surf-compile")
	check(os.RemoveAll(work)) // left behind when an earlier build stopped at a compile error
	check(os.Mkdir(work, 0o755))
	defer os.RemoveAll(work)
	inc := filepath.Join(work, "include")
	var compiler string
	var timer, queue, extra map[string][]byte
	data := map[string][]byte{}

	for _, s := range all {
		isCompiler := s.Name == "SourceMod" && s.OS == runtime.GOOS
		if s.OS != "" && s.OS != *goos && !isCompiler {
			continue
		}
		if s.Use == "data" {
			if !filepath.IsLocal(s.Path) || len(s.Latest) == 0 {
				log.Fatalf("%s: a data file needs a path inside the server and a place where newer ones appear", s.Name)
			}
			data[s.Path] = fetch(*cache, s)
			m.Bundled = append(m.Bundled, s)
			continue
		}
		var files map[string][]byte
		// The app downloads these itself, but only reads .zip. For Linux they are .tar.gz, so a test pack brings them along.
		inside := s.Use == "install" && *goos != "windows"
		if s.Use != "install" || isCompiler || inside {
			files = unpack(s.URL, fetch(*cache, s))
		}
		if isCompiler {
			dir := filepath.Join(work, "sm")
			for name, b := range files {
				if rest, ok := strings.CutPrefix(name, "addons/sourcemod/scripting/"); ok && (strings.HasPrefix(rest, "include/") || rest == compilerName) {
					write(filepath.Join(dir, rest), b)
				}
			}
			compiler = filepath.Join(dir, compilerName)
			check(os.Chmod(compiler, 0o755))
		}
		if s.OS == "" || s.OS == *goos {
			if inside {
				for name, b := range files {
					pack["files/"+name] = b
				}
			} else if s.Use == "install" {
				m.Install = append(m.Install, s)
			} else if s.Use != "include" {
				m.Bundled = append(m.Bundled, s)
			}
		}
		for name, b := range files {
			if base := strings.ToUpper(path.Base(name)); base == "LICENSE" || base == "LICENSE.TXT" {
				pack["licenses/"+s.Name+".txt"] = b
			}
		}
		switch s.Use {
		case "include":
			for name, b := range files {
				if _, rest, ok := strings.Cut(name, "scripting/include/"); ok {
					write(filepath.Join(inc, rest), b)
				}
			}
		case "files":
			for name, b := range files {
				if wanted(name) {
					pack["files/"+name] = b
				}
			}
		case "sourcemod":
			for name, b := range files {
				if _, rest, _ := strings.Cut(name, "/"); wanted(rest) {
					pack["files/addons/sourcemod/"+rest] = b
				}
			}
		case "timer":
			timer = cutTop(files)
		case "eventqueue":
			queue = cutTop(files)
		case "mapfixes":
			extra = cutTop(files)
		}
	}

	const sm = "addons/sourcemod/"
	src := filepath.Join(work, "timer")
	for name, b := range timer {
		if rest, ok := strings.CutPrefix(name, sm+"scripting/"); ok {
			write(filepath.Join(src, rest), patch(rest, b))
		}
		keep := strings.HasPrefix(name, sm+"gamedata/") || strings.HasPrefix(name, sm+"translations/") || strings.HasPrefix(name, sm+"configs/") ||
			strings.HasPrefix(name, "materials/shavit/")
		if keep && !strings.HasSuffix(name, "readme.txt") {
			pack["files/"+name] = b
		}
	}
	for name, b := range queue {
		if strings.HasPrefix(name, "gamedata/") {
			pack["files/"+sm+name] = b
		}
		if name == "scripting/include/eventqueuefix.inc" {
			write(filepath.Join(inc, "eventqueuefix.inc"), b)
		}
		if name == "scripting/eventqueuefix.sp" {
			write(filepath.Join(work, "eventqueuefix.sp"), b)
		}
	}
	if compiler == "" {
		log.Fatalf("versions.json has no SourceMod for %s, which has the compiler", runtime.GOOS)
	}
	compile := func(source, name string) {
		c := exec.Command(compiler, source, "-o=out.smx", "-i=timer/include", "-i=include", "-i=sm/include", "-v0")
		c.Dir = work
		if text, err := c.CombinedOutput(); err != nil {
			log.Fatalf("%s does not compile:\n%s", name, text)
		}
		pack["files/"+sm+"plugins/"+name+".smx"] = read(filepath.Join(work, "out.smx"))
	}
	for file, left := range edits {
		if len(left) > 0 {
			log.Fatalf("timer.patch: %s has %d changes that were never made. Is the file still in the timer?", file, len(left))
		}
	}
	for _, p := range timerPlugins {
		compile("timer/shavit-"+p+".sp", "shavit-"+p)
	}
	compile("eventqueuefix.sp", "eventqueuefix")
	ours, err := filepath.Glob(filepath.Join(*server, "plugins", "*.sp"))
	check(err)
	for _, f := range ours {
		name := strings.TrimSuffix(filepath.Base(f), ".sp")
		pack["sources/"+name+".sp"] = read(f)
		write(filepath.Join(src, name+".sp"), patch(name, read(f)))
		compile("timer/"+name+".sp", name)
	}
	for p, b := range data {
		if _, ok := pack["files/"+p]; !ok {
			log.Fatalf("%s: nothing brings this file, so no plugin would read it", p)
		}
		pack["files/"+p] = b
	}

	for name, b := range extra {
		if strings.HasPrefix(name, "addons/stripper/") {
			pack["files/"+name] = b
		}
	}
	pack["files/"+sm+"configs/shavit-mapfixes.cfg"] = serverpack.MergeMapFixes(timer[sm+"configs/shavit-mapfixes.cfg"], extra[sm+"configs/shavit-mapfixes.cfg"])
	pack["files/"+sm+"configs/shavit-styles.cfg"] = serverpack.Styles(extra[sm+"configs/shavit-styles.cfg"], 1)
	pack["files/cfg/surf_launcher_base.cfg"] = read(filepath.Join(*server, "cfg", "surf_launcher_base.cfg"))

	m.Version = version(pack, m)
	b, err := json.MarshalIndent(m, "", " ")
	check(err)
	pack["manifest.json"] = b
	check(os.WriteFile(*out, zipped(pack), 0o644))
	fmt.Printf("%s: version %s, %d files, %d plugins\n", *out, m.Version, len(pack), count(pack, ".smx"))
}

var compilerName = "spcomp64" + map[bool]string{true: ".exe"}[runtime.GOOS == "windows"]

var idRE = regexp.MustCompile(`\bGetSteamAccountID\(`)

var (
	getButtonsRE = regexp.MustCompile(`GetEntData\((\w+), gI_Offset_(m_afButton(?:Disabled|Forced))\)`)
	setButtonsRE = regexp.MustCompile(`SetEntData\((\w+), gI_Offset_(m_afButton(?:Disabled|Forced)), `)
)

type edit struct {
	old, new string
	count    int
}

var edits map[string][]edit

func readEdits(b []byte) map[string][]edit {
	out := map[string][]edit{}
	var file string
	var e *edit
	var part *string
	for n, line := range strings.SplitAfter(strings.ReplaceAll(string(b), "\r", ""), "\n") {
		word := strings.TrimRight(line, "\n")
		switch {
		case e == nil && strings.HasPrefix(word, "@@ "):
			file = word[3:]
		case e == nil && strings.HasPrefix(word, "<<<"):
			e = &edit{count: 1}
			if rest := strings.TrimSpace(word[3:]); rest != "" {
				if _, err := fmt.Sscan(rest, &e.count); err != nil {
					log.Fatalf("timer.patch line %d: %q is not a count", n+1, rest)
				}
			}
			part = &e.old
		case e != nil && word == "===":
			part = &e.new
		case e != nil && word == ">>>":
			if file == "" || e.old == "" {
				log.Fatalf("timer.patch line %d: a block with no file or no old text", n+1)
			}
			out[file] = append(out[file], *e)
			e = nil
		case e != nil:
			*part += line
		case word != "" && !strings.HasPrefix(word, "#"):
			log.Fatalf("timer.patch line %d: %q is outside a block", n+1, word)
		}
	}
	if e != nil {
		log.Fatal("timer.patch: the last block has no end")
	}
	return out
}

func edited(name string, b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte("\r"), nil)
	for _, e := range edits[name] {
		if n := bytes.Count(b, []byte(e.old)); n != e.count {
			log.Fatalf("timer.patch: %s has this %d times, not %d. Has the timer changed?\n%s", name, n, e.count, e.old)
		}
		b = bytes.ReplaceAll(b, []byte(e.old), []byte(e.new))
	}
	edits[name] = nil
	b = getButtonsRE.ReplaceAll(b, []byte(`GetEntProp($1, Prop_Data, "$2")`))
	return setButtonsRE.ReplaceAll(b, []byte(`SetEntProp($1, Prop_Data, "$2", `))
}

func patch(name string, b []byte) []byte {
	b = edited(name, b)
	if name == "include/shavit/core.inc" {
		at := bytes.Index(b, []byte("#define _shavit_core_included"))
		if at < 0 {
			log.Fatal("core.inc has changed: no place for our helpers")
		}
		at += bytes.IndexByte(b[at:], '\n') + 1
		return append(append(bytes.Clone(b[:at]), steamID...), replace(b[at:])...)
	}
	if name == "shavit-core.sp" { // in a start zone it stops you dead when you land with jump held. Our bhop limit does that job
		stop := []byte("if (bBlockBhop && !bBlockJump && ")
		if bytes.Count(b, stop) != 1 {
			log.Fatal("shavit-core.sp has changed: where does it block hopping in start zones?")
		}
		b = bytes.Replace(b, stop, []byte("if (false && bBlockBhop && !bBlockJump && "), 1)
	}
	if name == "shavit-zones.sp" { // includes the timer's HUD as required, uses nothing of it, and wouldn't load without
		hud := []byte("#include <shavit/hud>\n")
		if bytes.Count(b, hud) != 1 {
			log.Fatal("shavit-zones.sp has changed: does it still need shavit-hud?")
		}
		b = bytes.Replace(b, hud, []byte("#undef REQUIRE_PLUGIN\n#include <shavit/hud>\n#define REQUIRE_PLUGIN\n"), 1)
	}
	return replace(b)
}

func replace(b []byte) []byte { return idRE.ReplaceAll(b, []byte("LocalSurf_SteamID(")) }

func wanted(name string) bool {
	if strings.Contains(name, "/scripting/") || strings.HasPrefix(name, "scripting/") || strings.Contains(name, "x64") || strings.HasSuffix(name, ".pdb") || strings.Contains(name, "stripper/maps/de_") {
		return false
	}
	if strings.Contains(name, "/stripper.2.") {
		return strings.Contains(name, ".2.css.")
	}
	return !strings.HasSuffix(name, "/") && strings.Contains(name, "/")
}

func fetch(cache string, s serverpack.Source) []byte {
	p := filepath.Join(cache, s.SHA256)
	if b, err := os.ReadFile(p); err == nil && sum(b) == s.SHA256 {
		return b
	}
	r, err := http.Get(s.URL)
	check(err)
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	check(err)
	if r.StatusCode != 200 || sum(b) != s.SHA256 {
		log.Fatalf("%s: status %d, hash %s, expected %s", s.URL, r.StatusCode, sum(b), s.SHA256)
	}
	write(p, b)
	return b
}

func unpack(name string, b []byte) map[string][]byte {
	out := map[string][]byte{}
	if strings.HasSuffix(name, ".zip") {
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		check(err)
		for _, f := range z.File {
			if !f.FileInfo().IsDir() {
				r, err := f.Open()
				check(err)
				out[clean(f.Name)], err = io.ReadAll(r)
				check(err)
			}
		}
		return out
	}
	g, err := gzip.NewReader(bytes.NewReader(b))
	check(err)
	t := tar.NewReader(g)
	for {
		h, err := t.Next()
		if err == io.EOF {
			return out
		}
		check(err)
		if h.Typeflag == tar.TypeReg {
			out[clean(h.Name)], err = io.ReadAll(t)
			check(err)
		}
	}
}

func clean(name string) string {
	n := path.Clean(strings.ReplaceAll(name, `\`, "/"))
	if !filepath.IsLocal(n) {
		log.Fatalf("a download contains the path %q", name)
	}
	return n
}

func cutTop(files map[string][]byte) map[string][]byte {
	out := map[string][]byte{}
	for n, b := range files {
		_, rest, _ := strings.Cut(n, "/")
		out[rest] = b
	}
	return out
}

func hashes(dir string) map[string]string {
	h, err := serverpack.HashSources(dir, "tools/build-serverpack")
	check(err)
	return h
}

func names(pack map[string][]byte) []string {
	var out []string
	for n := range pack {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// version comes from what goes in, because the compiler writes the time into every plugin.
func version(pack map[string][]byte, m serverpack.Manifest) string {
	h := sha256.New()
	for _, n := range names(pack) {
		if !strings.HasSuffix(n, ".smx") {
			fmt.Fprintf(h, "%s %s\n", n, sum(pack[n]))
		}
	}
	json.NewEncoder(h).Encode(m)
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func zipped(pack map[string][]byte) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range names(pack) {
		w, err := z.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Deflate})
		check(err)
		w.Write(pack[n])
	}
	check(z.Close())
	return b.Bytes()
}

func count(pack map[string][]byte, end string) (n int) {
	for k := range pack {
		if strings.HasSuffix(k, end) {
			n++
		}
	}
	return n
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func write(p string, b []byte) {
	check(os.MkdirAll(filepath.Dir(p), 0o755))
	check(os.WriteFile(p, b, 0o644))
}
func read(p string) []byte { b, err := os.ReadFile(p); check(err); return b }
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
