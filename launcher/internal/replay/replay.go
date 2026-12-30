// Package replay reads and writes the surf timer's replay files (shavit/replay-file.inc, version 0x0C).
package replay

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
)

const (
	header    = "12:{SHAVITREPLAYFORMAT}{FINAL}\n"
	maxFrames = 10_000_000 // 27 hours at 100 tick
)

const Walk = 2

type Replay struct {
	Map        string
	Style      int
	Track      int
	Stage      int
	Seconds    float32
	Account    int32
	Tickrate   float32
	When       time.Time
	ZoneOffset [2]float32
	Pre, Post  int // how many frames are from before the start and after the finish
	Frames     []Frame
	Skipped    []Skip // by stage, from 1; what was left out when a stage was failed. Empty, or at least two
}

type Frame struct {
	Pos        [3]float32
	Pitch, Yaw float32
	Buttons    int32
	Flags      int32
	MoveType   int32
	Mouse      int32
	Move       int32
	Stage      int32
}

type Skip struct {
	Frames, Fails int32
	Reached       float32
}

type fixed struct {
	Style, Track  uint8
	Pre, Count    int32
	Seconds       float32
	Account, Post int32
	Tickrate      float32
	ZoneOffset    [2]float32
	Stage         uint8
	When          int32
	Skips         uint8
}

func (r *Replay) Write(w io.Writer) error {
	if r.Pre < 0 || r.Post < 0 || r.Pre+r.Post > len(r.Frames) || len(r.Frames) > maxFrames || len(r.Skipped) == 1 || len(r.Skipped) > 254 || strings.ContainsRune(r.Map, 0) {
		return errors.New("not a replay the timer can read")
	}
	f := fixed{uint8(r.Style), uint8(r.Track), int32(r.Pre), int32(len(r.Frames) - r.Pre - r.Post), r.Seconds, r.Account, int32(r.Post),
		r.Tickrate, r.ZoneOffset, uint8(r.Stage), int32(r.When.Unix()), 0}
	if len(r.Skipped) > 0 {
		f.Skips = uint8(len(r.Skipped) + 1) // it counts from 1
	}
	b := bufio.NewWriter(w)
	b.WriteString(header + r.Map + "\x00")
	for _, x := range []any{f, r.Skipped, r.Frames} {
		if err := binary.Write(b, binary.LittleEndian, x); err != nil {
			return err
		}
	}
	return b.Flush()
}

func Read(b []byte) (*Replay, error) {
	rest, ok := bytes.CutPrefix(b, []byte(header))
	name, rest, ended := bytes.Cut(rest, []byte{0})
	if !ok || !ended {
		return nil, errors.New("not a replay of this timer")
	}
	in := bytes.NewReader(rest)
	var f fixed
	if err := binary.Read(in, binary.LittleEndian, &f); err != nil {
		return nil, fmt.Errorf("damaged replay: %w", err)
	}
	skips := max(int(f.Skips)-1, 0)
	total := int64(f.Pre) + int64(f.Count) + int64(f.Post)
	if f.Pre < 0 || f.Count < 0 || f.Post < 0 || total > maxFrames || int64(in.Len()) != int64(skips*binary.Size(Skip{}))+total*int64(binary.Size(Frame{})) {
		return nil, errors.New("damaged replay: wrong length")
	}
	r := &Replay{Map: string(name), Style: int(f.Style), Track: int(f.Track), Stage: int(f.Stage), Seconds: f.Seconds, Account: f.Account, Tickrate: f.Tickrate,
		When: time.Unix(int64(f.When), 0), ZoneOffset: f.ZoneOffset, Pre: int(f.Pre), Post: int(f.Post), Frames: make([]Frame, total)}
	if skips > 0 {
		r.Skipped = make([]Skip, skips)
	}
	for _, x := range []any{r.Skipped, r.Frames} {
		if err := binary.Read(in, binary.LittleEndian, x); err != nil {
			return nil, fmt.Errorf("damaged replay: %w", err)
		}
	}
	return r, nil
}

// At gives the same run for a server with another tickrate. The bot plays one frame per tick, so it needs one for each.
func (r *Replay) At(tickrate int) *Replay {
	step := float64(r.Tickrate) / float64(tickrate)
	if math.Abs(step-1) < 0.001 || len(r.Frames) == 0 {
		return r
	}
	out := *r
	out.Tickrate, out.Frames, out.Skipped = float32(tickrate), nil, nil
	scaled := func(n int) int { return int(math.Round(float64(n) / step)) }
	for _, s := range r.Skipped {
		s.Frames = int32(scaled(int(s.Frames)))
		out.Skipped = append(out.Skipped, s)
	}
	out.Pre = int(float64(r.Pre) / step)
	end := scaled(len(r.Frames) - r.Pre - r.Post)
	for i := -out.Pre; ; i++ {
		at := float64(r.Pre) + float64(i)*step
		k := int(math.Floor(at + 1e-6))
		if k >= len(r.Frames) || k == len(r.Frames)-1 && at-float64(k) > 1e-6 && i >= end {
			break
		}
		f := r.Frames[k]
		if k+1 < len(r.Frames) {
			f = between(f, r.Frames[k+1], float32(at-float64(k)), r.Tickrate)
		}
		out.Frames = append(out.Frames, f)
	}
	out.Post = max(0, len(out.Frames)-out.Pre-end)
	return &out
}

// between is a moment between two frames. The player can't be anywhere between the two ends of a teleport.
func between(a, b Frame, share, tickrate float32) Frame {
	var far float64
	for k := range 3 {
		far = max(far, math.Abs(float64(b.Pos[k]-a.Pos[k])))
	}
	if far > 10000/float64(tickrate) {
		return a
	}
	for k := range 3 {
		a.Pos[k] += (b.Pos[k] - a.Pos[k]) * share
	}
	a.Pitch += (b.Pitch - a.Pitch) * share
	turn := math.Remainder(float64(b.Yaw-a.Yaw), 360)
	a.Yaw = float32(math.Remainder(float64(a.Yaw)+turn*float64(share), 360))
	return a
}
