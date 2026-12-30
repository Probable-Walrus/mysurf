package testkit

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Srcds is a pretend game server: the test program itself under another name, taking srcds' arguments and speaking its
// query and RCON protocols. Call MaybeSrcds from TestMain and InstallSrcds in the test.
//
// Maps: surf_crash exits, surf_hang never answers, surf_missing comes up on another map, surf_slow takes a moment,
// surf_fetch has SourceMod fetch new data for this game the first time and for another game after that.
// Every start adds a line to cstrike/starts.
// RCON: stub players <people> <bots>, stub die, stub mute, stub deaf, stub big, stub said, stub client <address>.
type srcds struct {
	mu           sync.Mutex
	m, password  string
	people, bots int
	muted, deaf  bool
	said         []string
	clients      map[int]string
	next         int
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return "srcds.exe"
	}
	return "srcds_run"
}

func InstallSrcds(t testing.TB) (dir string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "Surf Server")
	if err := os.MkdirAll(filepath.Join(dir, "cstrike"), 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(dir, exeName())
	if runtime.GOOS != "windows" && os.Link(self, to) == nil { // Windows can't delete a link to a running program
		return dir
	}
	b, err := os.ReadFile(self)
	if err == nil {
		err = os.WriteFile(to, b, 0o755)
	}
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func MaybeSrcds() {
	if !strings.EqualFold(filepath.Base(os.Args[0]), exeName()) {
		return
	}
	arg := func(name string) string {
		for i, a := range os.Args {
			if a == name && i+1 < len(os.Args) {
				return os.Args[i+1]
			}
		}
		return ""
	}
	s := &srcds{m: arg("+map"), password: arg("+rcon_password")}
	console, _ := os.Create(filepath.Join(arg("-game"), "console.log"))
	console.WriteString("args: " + strings.Join(os.Args[1:], " ") + "\n")
	if f, err := os.OpenFile(filepath.Join(arg("-game"), "starts"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f.WriteString(s.m + "\n")
		f.Close()
	}
	switch s.m {
	case "surf_crash":
		console.WriteString("Loading map\nEngine error: something broke\n")
		os.Exit(3)
	case "surf_hang":
		time.Sleep(time.Hour)
	case "surf_missing":
		s.m = "de_dust2"
	case "surf_slow":
		time.Sleep(300 * time.Millisecond)
	case "surf_fetch":
		file, once := "sm-tf2.games.txt", filepath.Join(arg("-game"), "fetched")
		if _, err := os.Stat(once); err != nil {
			file = "sm-cstrike.games/game.css.txt"
			os.WriteFile(once, nil, 0o644)
		}
		fmt.Fprintf(console, "L 12/29/2026 - 18:35:37: [UPDATER] Successfully updated gamedata file %q\nL 12/29/2026 - 18:35:37: [UPDATER] SourceMod has been updated, please reload it or restart your server.\n", file)
	}
	addr := net.JoinHostPort(arg("-ip"), arg("-port"))
	udp, err := net.ListenPacket("udp", addr)
	if err != nil {
		console.WriteString(err.Error())
		os.Exit(1)
	}
	tcp, err := net.Listen("tcp", addr)
	if err != nil {
		console.WriteString(err.Error())
		os.Exit(1)
	}
	go s.answerQueries(udp)
	for {
		c, err := tcp.Accept()
		if err != nil {
			os.Exit(1)
		}
		go s.rcon(c)
	}
}

func (s *srcds) answerQueries(c net.PacketConn) {
	ask, challenge := []byte("\xff\xff\xff\xffTSource Engine Query\x00"), []byte{1, 2, 3, 4}
	b := make([]byte, 1500)
	for {
		n, from, err := c.ReadFrom(b)
		if err != nil {
			return
		}
		s.mu.Lock()
		m, people, bots, muted := s.m, s.people, s.bots, s.muted
		s.mu.Unlock()
		if muted || !bytes.HasPrefix(b[:n], ask) {
			continue
		}
		if !bytes.Equal(b[len(ask):n], challenge) {
			c.WriteTo(append([]byte("\xff\xff\xff\xffA"), challenge...), from)
			continue
		}
		r := []byte("\xff\xff\xff\xffI\x11My server\x00" + m + "\x00cstrike\x00Counter-Strike: Source\x00")
		r = append(r, 240, 0, byte(people+bots), 16, byte(bots), 'd', 'w', 0, 0)
		c.WriteTo(append(r, "1.0\x00"...), from)
	}
}

func (s *srcds) rcon(c net.Conn) {
	defer c.Close()
	r, ok := bufio.NewReader(c), false
	send := func(id, typ int32, body string) {
		b := binary.LittleEndian.AppendUint32(nil, uint32(len(body)+10))
		b = binary.LittleEndian.AppendUint32(b, uint32(id))
		b = binary.LittleEndian.AppendUint32(b, uint32(typ))
		c.Write(append(b, body+"\x00\x00"...))
	}
	for {
		var h [3]int32
		if binary.Read(r, binary.LittleEndian, &h) != nil || h[0] < 10 || h[0] > 4096+10 {
			return
		}
		b := make([]byte, h[0]-8)
		if _, err := io.ReadFull(r, b); err != nil {
			return
		}
		id, body := h[1], string(b[:len(b)-2])
		switch {
		case h[2] == 3:
			send(id, 0, "") // the real one sends this before the answer
			if ok = body == s.password; !ok {
				id = -1
			}
			send(id, 2, "")
		case !ok:
			return
		case h[2] == 0: // sent back as it is, which marks the end of the answer before it
			send(id, 0, "")
			send(id, 0, "\x00\x01\x00\x00")
		default:
			out := s.run(body)
			for len(out) > 4000 {
				send(id, 0, out[:4000])
				out = out[4000:]
			}
			send(id, 0, out)
		}
	}
}

func (s *srcds) run(cmd string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cmd == "stub said" {
		return strings.Join(s.said, "\n")
	}
	if cmd == "status" {
		out := "hostname: My server\nmap     : " + s.m + " at: 0 x, 0 y, 0 z\n# userid name                uniqueid            connected ping loss state  adr\n"
		for id, from := range s.clients {
			out += fmt.Sprintf("# %6d %q STEAM_ID_LAN 00:21 5 0 active %s\n", id, "player active 10.9.8.7:1", from)
		}
		return out + "#      1 \"Replay bot\"        BOT                                     active\n"
	}
	s.said = append(s.said, cmd)
	out := ""
	for _, one := range strings.Split(cmd, ";") {
		out += s.one(strings.TrimSpace(one))
	}
	return out
}

func (s *srcds) one(cmd string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return ""
	}
	switch {
	case f[0] == "quit" && !s.deaf, cmd == "stub die":
		os.Exit(0)
	case f[0] == "changelevel" && f[1] == "surf_gone":
		return "changelevel failed: surf_gone not found\n"
	case f[0] == "changelevel" && f[1] == "surf_stuck": // says nothing and stays where it is
	case f[0] == "changelevel" && f[1] == "surf_crash":
		os.Exit(3)
	case f[0] == "changelevel":
		go func() {
			time.Sleep(100 * time.Millisecond)
			s.mu.Lock()
			s.m = f[1]
			s.mu.Unlock()
		}()
	case cmd == "stub mute":
		s.muted = true
	case cmd == "stub deaf":
		s.deaf = true
	case cmd == "stub big":
		return strings.Repeat("0123456789", 1000)
	case len(f) == 3 && f[0] == "stub" && f[1] == "client":
		if s.clients == nil {
			s.clients, s.next = map[int]string{}, 1
		}
		s.next++
		s.clients[s.next] = f[2]
		s.people++
	case f[0] == "kickid" && len(f) > 1:
		if id, err := strconv.Atoi(f[1]); err == nil && s.clients[id] != "" {
			delete(s.clients, id)
			s.people--
		}
	case len(f) == 4 && f[1] == "players":
		s.people, _ = strconv.Atoi(f[2])
		s.bots, _ = strconv.Atoi(f[3])
	case f[0] == "echo":
		return strings.TrimPrefix(cmd, "echo ") + "\n"
	}
	return ""
}
