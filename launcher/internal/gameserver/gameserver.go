// Package gameserver runs the Counter-Strike: Source dedicated server.
//
// It listens on this PC's network address because the game can't join 127.0.0.1, so guard removes anyone who isn't on
// this PC. It stops after 10 minutes without players, and Windows ends it if the app dies.
package gameserver

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"surflauncher/internal/proc"
)

const (
	Asked   = "asked"
	Idle    = "idle"
	Crashed = "crashed"
)

type Problem struct{ Detail, Log string }

func (p *Problem) Error() string {
	if p.Log == "" {
		return p.Detail
	}
	return p.Detail + "\n" + p.Log
}

type Status struct {
	Running bool
	Map     string
	Players int
	Connect string
	Stopped string
}

type Server struct {
	dir     string
	changed func()

	changing sync.Mutex
	mu       sync.Mutex
	run      *run
	status   Status
	password string

	host                         func() string
	ports                        []int
	startTimeout, wrongMap, poll time.Duration
	check, idle, quitWait        time.Duration
	guardEvery                   time.Duration
}

type run struct {
	proc     *proc.Process
	addr     string
	password string
	why      string
	again    bool // stopped only to start once more, which is not told as a stop
	ctx      context.Context
	end      context.CancelFunc
	gone     chan struct{}
}

func New(dir string, changed func()) *Server {
	s := &Server{dir: dir, changed: changed, host: localAddress,
		startTimeout: 3 * time.Minute,
		wrongMap:     15 * time.Second, poll: 250 * time.Millisecond,
		check: 5 * time.Second, idle: 10 * time.Minute, quitWait: 10 * time.Second, guardEvery: time.Second}
	for p := 27015; p < 27025; p++ {
		s.ports = append(s.ports, p)
	}
	return s
}

func (s *Server) ForTest(host string, firstPort int) *Server {
	s.host = func() string { return host }
	s.ports = nil
	for p := firstPort; p < firstPort+10; p++ {
		s.ports = append(s.ports, p)
	}
	s.startTimeout, s.wrongMap, s.poll, s.quitWait = 5*time.Second, 500*time.Millisecond, 10*time.Millisecond, 3*time.Second
	s.check, s.guardEvery = 20*time.Millisecond, 200*time.Millisecond
	return s
}

func (s *Server) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Server) set(r *run, f func(*Status)) {
	s.mu.Lock()
	before := s.status
	if s.run == r {
		f(&s.status)
	}
	tell := s.status != before && s.changed != nil
	s.mu.Unlock()
	if tell {
		s.changed()
	}
}

// SourceMod fetches its authors' data for a new build of the game while it starts, and only reads it the next time.
var fetched = regexp.MustCompile(`\[UPDATER\] Successfully updated gamedata file "(?:[^"]*/)?(?:(?:game|engine)\.(?:css|cstrike)|(?:common|master)\.games)\.txt"`)

func (s *Server) Start(ctx context.Context, mapName string, extra []string) error {
	if err := checkMap(mapName); err != nil {
		return err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	err := s.start(ctx, mapName, extra)
	if b, _ := os.ReadFile(s.log()); err == nil && fetched.Match(b) {
		log.Print("SourceMod fetched new data for this game: starting once more")
		s.mu.Lock()
		r := s.run
		if r != nil {
			r.again = true
		}
		s.mu.Unlock()
		if r != nil {
			err = s.stop(r, Asked, true)
		}
		if err == nil {
			err = s.start(ctx, mapName, extra)
		}
	}
	return err
}

func (s *Server) start(ctx context.Context, mapName string, extra []string) error {
	exe := filepath.Join(s.dir, exeName)
	if _, err := os.Stat(exe); err != nil {
		return &Problem{Detail: "The game server isn't installed in " + s.dir + "."}
	}
	host := s.host()
	port, err := s.freePort(host)
	if err != nil {
		return err
	}

	r := &run{addr: net.JoinHostPort(host, strconv.Itoa(port)), password: rand.Text(), gone: make(chan struct{})}
	args := []string{"-console", "-game", "cstrike", "-ip", host, "-port", strconv.Itoa(port), "-strictportbind",
		// The server also opens a port for playing, 27005 unless told otherwise. That is the game's own, and on the same
		// address Windows gives the server what is meant for the game, so the game would wait for an answer forever.
		"+clientport", strconv.Itoa(port + 100),
		"-condebug", "-nohltv", "-nocrashdialog", "-nomessagebox", "+sv_lan", "1", "+maxplayers", "16", "+rcon_password", r.password,
		// Nobody sends files to this server. And the question guard asks every second would fill the log.
		"+sv_allowupload", "0", "+sv_rcon_log", "0"}
	args = append(append(args, extra...), "+map", mapName)

	s.mu.Lock()
	if s.run != nil {
		s.mu.Unlock()
		return errors.New("the server is already running")
	}
	os.Remove(s.log()) // the server adds to the old one otherwise
	if r.proc, err = proc.Start(exe, args, s.dir, false); err != nil {
		s.mu.Unlock()
		return &Problem{Detail: "The game server could not be started: " + err.Error()}
	}
	r.ctx, r.end = context.WithCancel(context.Background())
	s.run, s.status, s.password = r, Status{}, r.password
	s.mu.Unlock()
	go s.watchProcess(r)

	if err := s.waitForMap(ctx, r, mapName); err != nil {
		why := Crashed
		if ctx.Err() != nil {
			why = Asked
		}
		s.stop(r, why, false)
		return err
	}
	s.set(r, func(st *Status) { *st = Status{Running: true, Map: mapName, Connect: r.addr} })
	go s.watchPlayers(r)
	go s.guard(r)
	return nil
}

func (s *Server) ChangeMap(ctx context.Context, mapName string) error {
	if err := checkMap(mapName); err != nil {
		return err
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	r, err := s.current()
	if err != nil {
		return err
	}
	out, err := sendRCON(ctx, r.addr, r.password, "changelevel "+mapName)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if strings.Contains(out, "changelevel failed") {
		return &Problem{Detail: "The server could not load " + mapName + ".", Log: strings.TrimSpace(out)}
	}
	if err == nil {
		err = s.waitForMap(ctx, r, mapName)
	} else if r.ctx.Err() == nil {
		return &Problem{Detail: "The server doesn't take commands: " + err.Error()}
	}
	if r.ctx.Err() != nil {
		<-r.gone
		return s.ended(r, "The server stopped while loading "+mapName+".")
	}
	if err == nil {
		s.set(r, func(st *Status) { st.Map = mapName })
	}
	return err
}

func (s *Server) Command(ctx context.Context, cmd string) (string, error) {
	if cmd == "" || len(cmd) > 500 || strings.ContainsAny(cmd, "\r\n\x00") {
		return "", fmt.Errorf("not a command: %.40q", cmd)
	}
	r, err := s.current()
	if err != nil {
		return "", err
	}
	return sendRCON(ctx, r.addr, r.password, cmd)
}

func (s *Server) Stop() error {
	s.mu.Lock()
	r := s.run
	s.mu.Unlock()
	if r == nil {
		return nil
	}
	return s.stop(r, Asked, true)
}

func (s *Server) stop(r *run, why string, politely bool) error {
	s.mu.Lock()
	if r.why == "" {
		r.why = why
	}
	politely = politely && s.status.Running
	s.mu.Unlock()
	r.end()
	if politely {
		ctx, cancel := context.WithTimeout(context.Background(), s.quitWait)
		defer cancel()
		sendRCON(ctx, r.addr, r.password, "quit")
		select {
		case <-r.gone:
			return nil
		case <-ctx.Done():
		}
	}
	err := r.proc.Kill()
	select {
	case <-r.gone:
		return nil
	case <-time.After(10 * time.Second):
		return fmt.Errorf("the game server could not be stopped: %v", err)
	}
}

func (s *Server) watchProcess(r *run) {
	r.proc.Wait()
	r.proc.Kill()
	s.mu.Lock()
	if r.why == "" {
		r.why = Crashed
	}
	s.run, s.status = nil, Status{Stopped: r.why}
	if r.again {
		s.status = Status{}
	}
	s.mu.Unlock()
	r.end()
	close(r.gone)
	if s.changed != nil {
		s.changed()
	}
}

func (s *Server) watchPlayers(r *run) {
	count, last := idleCount{limit: s.idle}, time.Now()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(s.check):
		}
		i, err := query(r.addr)
		if err == nil {
			s.set(r, func(st *Status) { st.Map, st.Players = i.m, i.people })
		}
		passed := min(time.Since(last), s.check+2*time.Second)
		last = time.Now()
		if count.add(passed, err == nil && i.people > 0) {
			s.stop(r, Idle, true)
			return
		}
	}
}

// idleCount adds up the time without players, in small steps and not from the clock, so a PC that slept for an hour with the
// game open doesn't come back to a stopped server.
type idleCount struct{ passed, limit time.Duration }

func (i *idleCount) add(d time.Duration, playing bool) (stop bool) {
	if playing {
		i.passed = 0
	} else {
		i.passed += d
	}
	return i.passed >= i.limit
}

// waitForMap returns when the server takes both queries and our password, and is on the map.
// The password proves it is our server and not another program's on the same port.
func (s *Server) waitForMap(ctx context.Context, r *run, mapName string) error {
	var wrongSince time.Time
	for began := time.Now(); ; {
		i, err := query(r.addr)
		switch {
		case err != nil:
			wrongSince = time.Time{}
		case i.m == mapName:
			if _, err := sendRCON(ctx, r.addr, r.password, "echo ready"); err == nil {
				return nil
			}
		case wrongSince.IsZero():
			wrongSince = time.Now()
		case time.Since(wrongSince) > s.wrongMap:
			return &Problem{Detail: fmt.Sprintf("The server should be on %s but stays on %s.", mapName, i.m), Log: s.LogEnd(15)}
		}
		if time.Since(began) > s.startTimeout {
			return &Problem{Detail: "The server didn't answer in time.", Log: s.LogEnd(15)}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-r.ctx.Done():
			<-r.gone
			return s.ended(r, "The server stopped while starting.")
		case <-time.After(s.poll):
		}
	}
}

func (s *Server) ended(r *run, detail string) error {
	if r.why != Crashed {
		return context.Canceled
	}
	return &Problem{Detail: detail, Log: s.LogEnd(15)}
}

func (s *Server) current() (*run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == nil || !s.status.Running {
		return nil, errors.New("the server isn't running")
	}
	return s.run, nil
}

// freePort finds a port nobody uses. Windows lets two programs share one if the other listens on all addresses,
// so being able to listen isn't enough: nobody may answer either.
func (s *Server) freePort(host string) (int, error) {
	for _, p := range s.ports {
		addr := net.JoinHostPort(host, strconv.Itoa(p))
		if c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond); err == nil {
			c.Close()
			continue
		}
		tcp, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		udp, err := net.ListenPacket("udp", addr)
		tcp.Close()
		if err != nil {
			continue
		}
		udp.Close()
		return p, nil
	}
	return 0, &Problem{Detail: fmt.Sprintf("Every port from %d to %d is in use. Close other game servers and try again.", s.ports[0], s.ports[len(s.ports)-1])}
}

var mapRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_.\-]*$`)

func checkMap(name string) error {
	if !mapRE.MatchString(name) {
		return &Problem{Detail: fmt.Sprintf("%q is not a map name.", name)}
	}
	return nil
}

func (s *Server) log() string { return filepath.Join(s.dir, "cstrike", "console.log") }

func (s *Server) LogEnd(n int) string {
	s.mu.Lock()
	password := s.password
	s.mu.Unlock()
	b, err := os.ReadFile(s.log())
	if err != nil {
		return ""
	}
	text := strings.ReplaceAll(string(b), "\r", "")
	if password != "" {
		text = strings.ReplaceAll(text, password, "(hidden)")
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// guard keeps the server to this PC: every second it asks who is on, removes whoever comes from elsewhere and refuses
// that address from then on. The plugin's own check only runs while it loads, and a game update can stop that.
func (s *Server) guard(r *run) {
	host, _, _ := net.SplitHostPort(r.addr)
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(s.guardEvery):
		}
		out, err := sendRCON(r.ctx, r.addr, r.password, "status")
		if err != nil {
			continue
		}
		for _, o := range others(out, host) {
			log.Printf("removed a player who came from %s: the server is only for this PC", o.ip)
			sendRCON(r.ctx, r.addr, r.password, fmt.Sprintf("kickid %d This server is private; addip 0 %s", o.id, o.ip))
		}
	}
}

type other struct {
	id int
	ip string
}

func others(status, host string) (out []other) {
	for _, line := range strings.Split(status, "\n") {
		words := strings.Fields(line)
		if len(words) < 3 || words[0] != "#" {
			continue
		}
		id, err := strconv.Atoi(words[1])
		if err != nil {
			continue
		}
		from, _, err := net.SplitHostPort(words[len(words)-1])
		ip := net.ParseIP(from)
		if err != nil || ip == nil || from == host || ip.IsLoopback() {
			continue
		}
		out = append(out, other{id, from})
	}
	return out
}
