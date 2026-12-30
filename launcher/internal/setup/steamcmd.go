package setup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"surflauncher/internal/proc"
	"surflauncher/internal/vdf"
)

// SteamCMD is Valve's own installer for servers. It updates itself, so there is no fixed version or hash to check; it comes
// from Valve over HTTPS.

const app = "232330" // Counter-Strike: Source Dedicated Server

var (
	progressRE = regexp.MustCompile(`downloading, progress: ([\d.]+) `)
	errorRE    = regexp.MustCompile(`(?i)\berror! .*`)
)

// SteamCMD behaves differently for a program than for a person at a console, so:
//   - it gets a console of its own (package proc); with its output captured, Windows can lose part of it
//   - it restarts itself after updating, so it is done only when all its processes have ended
//   - whether it worked is read from the server's files, and what it said from its own log

func (i *Installer) getSteamCMD(ctx context.Context) error {
	exe := filepath.Join(i.dir, "steamcmd", steamcmdName)
	if !exists(exe) {
		b, err := i.download(ctx, i.steamcmdURL)
		files := map[string][]byte{}
		if err == nil {
			err = unzip(b, files)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && files[steamcmdName] == nil {
			err = fmt.Errorf("%s is not in it", steamcmdName)
		}
		if err != nil {
			return &Problem{"Steam's installer could not be downloaded. Check your internet connection and try again.", err}
		}
		if err := writeFile(exe, files[steamcmdName]); err != nil {
			return &Problem{"The server folder can't be written to.", err}
		}
		os.Chmod(exe, 0o755)
		_, err = i.runSteamCMD(ctx, []string{"+quit"}, false, func(float64) {})
		return err
	}
	return nil
}

func (i *Installer) updateServer(ctx context.Context, progress func(float64)) error {
	if err := i.getSteamCMD(ctx); err != nil {
		return err
	}
	best := 0.0
	report := func(p float64) {
		if p > best && p <= 1 && progress != nil {
			best = p
			progress(p)
		}
	}
	had, version := i.haveServer(), ServerVersion(i.dir)
	last := "SteamCMD ended without saying why."
	for try := range 5 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(i.retryWait * time.Duration(try)):
			}
		}
		if try == 3 { // what it remembers about apps may be what's wrong. It fetches that again
			os.RemoveAll(filepath.Join(i.dir, "steamcmd", "appcache"))
		}
		said, err := i.runSteamCMD(ctx, installArgs(i.dir), false, report)
		if err != nil {
			return err
		}
		if err := i.gather(); err != nil {
			return &Problem{"Steam put the server in another folder, and it can't be moved to the right one.", err}
		}
		// A server that was already there looks complete even if Steam couldn't be reached.
		if i.haveServer() && (!had || ServerVersion(i.dir) != version || strings.Contains(said, "Success! App '"+app+"'")) {
			return nil
		}
		if m := errorRE.FindString(said); m != "" {
			last = strings.TrimSpace(m)
		}
	}
	return &Problem{Detail: "Steam could not install the game server. Try again in a few minutes. " + last}
}

// installArgs installs, and tries again in the same session if that fails. app_info_print makes SteamCMD wait until it
// knows the app: without it a new SteamCMD ended with "Missing configuration" 6 of 13 times, with it 0 of 13.
func installArgs(dir string) []string {
	return []string{"+@ShutdownOnFailedCommand", "0", "+force_install_dir", dir, "+login", "anonymous", "+app_info_print", app,
		"+app_update", app, "validate", "+app_update", app, "+quit"}
}

// gather moves the server to where it belongs. On Windows SteamCMD refuses a folder that it is in itself, uses its own
// steamapps folder instead and still says "Success!".
func (i *Installer) gather() error {
	home := filepath.Join(i.dir, "steamcmd")
	from := filepath.Join(home, "steamapps", "common", "Counter-Strike Source Dedicated Server")
	if m := manifest(home); m == nil || !hasServer(from) || !complete(home) {
		return nil
	}
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		to := filepath.Join(i.dir, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		return os.Rename(p, to)
	})
	if err != nil {
		return err
	}
	record := filepath.Join("steamapps", "appmanifest_"+app+".acf")
	if err := os.MkdirAll(filepath.Join(i.dir, "steamapps"), 0o755); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(home, record), filepath.Join(i.dir, record)); err != nil {
		return err
	}
	return os.RemoveAll(from)
}

func (i *Installer) runSteamCMD(ctx context.Context, args []string, visible bool, report func(float64)) (said string, err error) {
	home := filepath.Join(i.dir, "steamcmd")
	before := map[string]int64{}
	for _, f := range consoleLogs(home) {
		if st, err := os.Stat(f); err == nil {
			before[f] = st.Size()
		}
	}
	read := func() string {
		for _, f := range consoleLogs(home) {
			if b, err := os.ReadFile(f); err == nil {
				if from := before[f]; from <= int64(len(b)) {
					b = b[from:]
				}
				return string(b)
			}
		}
		return ""
	}
	p, err := proc.Start(filepath.Join(home, steamcmdName), args, home, visible)
	if err != nil {
		return "", &Problem{"Steam's installer could not be started. Your virus scanner may have blocked it.", err}
	}
	ended := make(chan struct{})
	go func() { p.Wait(); p.WaitAll(); close(ended) }()
	tick := time.NewTicker(i.watch)
	defer tick.Stop()
	for {
		select {
		case <-ended:
			return read(), ctx.Err()
		case <-ctx.Done():
			p.Kill()
			<-ended
			return "", ctx.Err()
		case <-tick.C:
			if all := progressRE.FindAllStringSubmatch(read(), -1); all != nil {
				v, _ := strconv.ParseFloat(all[len(all)-1][1], 64)
				report(v / 100)
			}
			report(max(progressOf(i.dir), progressOf(home)))
		}
	}
}

func consoleLogs(home string) []string {
	return []string{filepath.Join(home, "logs", "console_log.txt"), filepath.Join(home, "linux32", "logs", "console_log.txt")}
}

func SteamCMDLog(serverDir string) string {
	all := consoleLogs(filepath.Join(serverDir, "steamcmd"))
	for _, f := range all {
		if exists(f) {
			return f
		}
	}
	return all[0]
}

func manifest(dir string) *vdf.Node {
	b, err := os.ReadFile(filepath.Join(dir, "steamapps", "appmanifest_"+app+".acf"))
	if err != nil {
		return nil
	}
	return vdf.Parse(string(b)).Child("AppState")
}

// complete says whether Steam finished installing. A server without Steam's record, such as a copied one, counts as complete.
func complete(dir string) bool {
	const installed, updating = 4, 0x400
	m := manifest(dir)
	if m == nil {
		return true
	}
	flags, err := strconv.Atoi(m.Text("StateFlags"))
	return err != nil || flags&installed != 0 && flags&updating == 0
}

func progressOf(dir string) float64 {
	a := manifest(dir)
	if a == nil {
		return 0
	}
	got, _ := strconv.ParseFloat(a.Text("BytesDownloaded"), 64)
	all, _ := strconv.ParseFloat(a.Text("BytesToDownload"), 64)
	if all == 0 {
		return 0
	}
	return got / all
}
