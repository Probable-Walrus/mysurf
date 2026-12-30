package gameserver

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"time"
)

// The two ways to talk to a Source server. Both are described at https://developer.valvesoftware.com/wiki/Server_queries
// and https://developer.valvesoftware.com/wiki/Source_RCON_Protocol

var errPassword = errors.New("the server refused the password")

type info struct {
	m      string
	people int
}

var infoRequest = []byte("\xff\xff\xff\xffTSource Engine Query\x00")

func query(addr string) (info, error) {
	c, err := net.Dial("udp", addr)
	if err != nil {
		return info{}, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	ask, b := infoRequest, make([]byte, 1500)
	for range 3 {
		if _, err := c.Write(ask); err != nil {
			return info{}, err
		}
		n, err := c.Read(b)
		if err != nil {
			return info{}, err
		}
		if n == 9 && b[4] == 'A' { // it wants its number sent back first
			ask = append(bytes.Clone(infoRequest), b[5:9]...)
			continue
		}
		return readInfo(b[:n])
	}
	return info{}, errors.New("the server kept asking for a new challenge")
}

func readInfo(b []byte) (info, error) {
	bad := errors.New("odd answer from the server")
	if len(b) < 6 || !bytes.HasPrefix(b, []byte("\xff\xff\xff\xffI")) {
		return info{}, bad
	}
	parts := bytes.SplitN(b[6:], []byte{0}, 5) // name, map, folder, game, rest
	if len(parts) < 5 || len(parts[4]) < 5 {
		return info{}, bad
	}
	people := int(parts[4][2]) - int(parts[4][4]) // players, then the most allowed, then bots
	return info{string(parts[1]), max(people, 0)}, nil
}

const (
	rconAnswer  = 0
	rconCommand = 2
	rconOK      = 2
	rconLogin   = 3
)

// sendRCON runs one command and returns everything the server says. If the server closes the connection instead of
// answering, as it does for quit, that is not an error.
func sendRCON(ctx context.Context, addr, password, cmd string) (string, error) {
	var d net.Dialer
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()

	if err := writePacket(c, 1, rconLogin, password); err != nil {
		return "", err
	}
	for {
		id, kind, _, err := readPacket(c)
		if err != nil {
			return "", err
		}
		if kind == rconOK {
			if id != 1 {
				return "", errPassword
			}
			break
		}
	}
	if err := writePacket(c, 2, rconCommand, cmd); err != nil {
		return "", err
	}
	// Long answers come in pieces with no end mark. The server answers in order, so the echo of this empty packet is the end.
	writePacket(c, 3, rconAnswer, "")
	var out strings.Builder
	for {
		id, _, body, err := readPacket(c)
		if ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		if err != nil || id == 3 {
			return out.String(), nil
		}
		out.WriteString(body)
	}
}

func writePacket(w io.Writer, id, kind int32, body string) error {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(body)+10))
	b = binary.LittleEndian.AppendUint32(b, uint32(id))
	b = binary.LittleEndian.AppendUint32(b, uint32(kind))
	_, err := w.Write(append(b, body+"\x00\x00"...))
	return err
}

func readPacket(r io.Reader) (id, kind int32, body string, err error) {
	var h struct{ Size, ID, Kind int32 }
	if err = binary.Read(r, binary.LittleEndian, &h); err != nil {
		return
	}
	if h.Size < 10 || h.Size > 1<<16 {
		return 0, 0, "", errors.New("odd answer from the server")
	}
	b := make([]byte, h.Size-8)
	_, err = io.ReadFull(r, b)
	return h.ID, h.Kind, strings.TrimRight(string(b), "\x00"), err
}
