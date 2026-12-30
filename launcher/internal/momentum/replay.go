// Package momentum reads Momentum Mod replays (.mtv) and keeps the player's path. The format isn't published; this
// follows the notes of momtv.js (MIT, © 2026 caixax, github.com/caixax/momtv.js) for the layout written since 2025.
// A replay is read exactly or not at all.
package momentum

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"surflauncher/internal/lzma"
)

const (
	playerClass = "CMomentumPlayer"
	maxBody     = 256 << 20
	maxEntities = 1 << 13
	maxName     = 260
	maxWork     = 1 << 28 // property values in one replay; a real run has a few million
)

// maxTicks is 8.7 hours at Momentum's 66.67 ticks a second. A variable, so that tests can lower it.
var maxTicks = 1 << 21

var errDamaged = errors.New("damaged replay")

type Run struct {
	Map, Player string
	When        time.Time
	Time        float64
	Interval    float64
	Start       int
	Finish      int
	Stages      []Stage
	Ticks       []Tick
}

type Stage struct{ Tick, Number int }

type Tick struct {
	Pos, Vel   [3]float32
	Pitch, Yaw float32
	Wish       [2]float32
	Buttons    int32
	Flags      uint32
	Moved      bool
}

func Read(b []byte) (*Run, error) { return ReadContext(context.Background(), b) }

// ReadContext is Read that stops when ctx ends. A replay comes from outside, so everything it claims about its own size is
// held against what a real run can have before memory is set aside for it.
func ReadContext(ctx context.Context, b []byte) (*Run, error) {
	if len(b) < 195 || string(b[:4]) != "MMTV" {
		return nil, errors.New("not a Momentum replay")
	}
	le := binary.LittleEndian
	version := le.Uint32(b[4:])
	size := 195
	switch version {
	case 1:
		size = 194
	case 2:
	default:
		return nil, fmt.Errorf("replay format %d isn't known", version)
	}
	run := &Run{
		When:     time.UnixMilli(int64(le.Uint64(b[8:]))),
		Map:      cstring(b[16:80]),
		Interval: float64(math.Float32frombits(le.Uint32(b[123:]))),
		Player:   cstring(b[135:167]),
		Time:     math.Float64frombits(le.Uint64(b[169:])),
	}
	if b[122] != 1 {
		return nil, fmt.Errorf("replay compression %d isn't known", b[122])
	}
	if !(run.Interval > 0.001 && run.Interval < 0.1) || !(run.Time > 0 && run.Time < 24*3600) {
		return nil, errDamaged
	}
	h := header{
		frames: int(int32(le.Uint32(b[177:]))), keyframes: int(int32(le.Uint32(b[181:]))), baselines: int(int32(le.Uint32(b[185:]))),
		classes: int(b[189]), tempEntities: int(b[190]), sounds: int(b[191]), propBits: int(b[192]),
	}
	if len(b) < size+4 || h.propBits < 1 || h.propBits > 16 || h.keyframes < 1 || h.keyframes > h.frames+1 {
		return nil, errDamaged
	}
	if h.frames < 1 || h.frames > maxTicks {
		return nil, fmt.Errorf("a replay of %d ticks is longer than any real run", h.frames)
	}
	splits := uint64(le.Uint32(b[size:]))
	if splits > uint64(len(b)-size-4) {
		return nil, errDamaged
	}
	body, err := lzma.Unpack(b[size+4+int(splits):], maxBody)
	if err != nil {
		return nil, err
	}
	if err := run.body(ctx, body, h); err != nil {
		return nil, err
	}
	return run, nil
}

type header struct{ frames, keyframes, baselines, classes, tempEntities, sounds, propBits int }

func cstring(b []byte) string {
	s, _, _ := bytes.Cut(b, []byte{0})
	return string(s)
}

type sections struct {
	b   []byte
	bad bool
}

func (s *sections) take(n int) []byte {
	if n < 0 || n > len(s.b) {
		s.bad, s.b = true, nil
		return make([]byte, min(max(n, 0), 8))
	}
	b := s.b[:n]
	s.b = s.b[n:]
	return b
}

func (s *sections) u8() int  { return int(s.take(1)[0]) }
func (s *sections) u32() int { return int(binary.LittleEndian.Uint32(s.take(4))) }
func (s *sections) string() string {
	i := bytes.IndexByte(s.b, 0)
	if i < 0 || i > maxName {
		s.bad, s.b = true, nil
		return ""
	}
	return string(s.take(i + 1)[:i])
}

type class struct {
	name  string
	props []prop
	names []string
}

type baseline struct {
	class *class
	data  *bits
	end   int
}

func (run *Run) body(ctx context.Context, b []byte, h header) error {
	s := &sections{b: b}
	run.Start, run.Finish = -1, -1
	for range int(binary.LittleEndian.Uint16(s.take(2))) {
		tick := int(int32(s.u32()))
		switch kind := s.u8(); kind {
		case 0:
			run.Start = tick
		case 1:
			run.Finish = tick
		case 2:
			s.u8()
			run.Stages = append(run.Stages, Stage{tick, s.u8()})
		case 3: // back in the start zone
		default:
			return errors.New("replay layout isn't known")
		}
		if s.bad {
			return errDamaged
		}
	}

	byID := map[int]*class{}
	for range h.classes {
		id, c := s.u8(), &class{name: s.string()}
		if s.bad {
			return errDamaged
		}
		if !classes[c.name] {
			return fmt.Errorf("replay records %q, which isn't known", c.name)
		}
		for range s.u8() {
			name := s.string()
			p, ok := propOf(c.name, name)
			if !ok {
				return fmt.Errorf("replay records %q of %s, which isn't known", name, c.name)
			}
			c.props, c.names = append(c.props, p), append(c.names, name)
		}
		byID[id] = c
	}
	for range h.tempEntities {
		s.u8()
		s.string()
	}
	for range h.sounds {
		s.string()
	}
	if s.bad {
		return errDamaged
	}
	base, err := baselines(s.take(s.u32()), h.baselines, byID)
	if err != nil {
		return err
	}
	s.take(s.u32())
	// Where the frame after each keyframe starts. The first keyframe has no such entry.
	if string(s.take(8)) != "\x00\x00\x00\x00\x00\x00\x00\x00" {
		return errors.New("replay layout isn't known")
	}
	anchors := map[int]int{}
	for range h.keyframes - 1 {
		tick := s.u32()
		s.u32()
		anchors[tick+1] = s.u32()
		if s.bad {
			return errDamaged
		}
	}
	keyframes := s.take(s.u32())
	frames := s.take(s.u32())
	if s.bad || len(s.b) != 0 || h.frames < 1 || h.frames > len(frames)/2 { // a frame takes two bytes at the very least
		return errDamaged
	}

	w := &walk{propBits: h.propBits, baselines: base, slots: map[int]*class{}}
	if err := w.frame(&bits{b: keyframes}); err != nil {
		return fmt.Errorf("first keyframe: %w", err)
	}
	r := &bits{b: frames}
	run.Ticks = make([]Tick, 0, min(h.frames, 1<<16))
	met := 0
	for tick := range h.frames {
		if tick&255 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if at, ok := anchors[tick]; ok {
			if r.at != at*8 {
				return fmt.Errorf("tick %d is at byte %d, not at %d", tick, r.at/8, at)
			}
			met++
		}
		w.now.Moved = false
		if err := w.frame(r); err != nil {
			return fmt.Errorf("tick %d: %w", tick, err)
		}
		for k := range 3 {
			if p, v := math.Abs(float64(w.now.Pos[k])), math.Abs(float64(w.now.Vel[k])); !(p < 1<<16 && v < 1e6) {
				return fmt.Errorf("tick %d: impossible position or speed", tick)
			}
		}
		for _, v := range w.now.Wish {
			if !(math.Abs(float64(v)) < 1e6) {
				return fmt.Errorf("tick %d: impossible steering", tick)
			}
		}
		run.Ticks = append(run.Ticks, w.now)
	}
	if r.at != len(frames)*8 {
		return fmt.Errorf("%d bytes after the last tick", len(frames)-r.at/8)
	}
	for tick, at := range anchors {
		if tick == h.frames && at == len(frames) {
			met++
		}
	}
	if met != len(anchors) {
		return errors.New("a keyframe is outside the replay")
	}
	if run.Start < 0 || run.Finish <= run.Start || run.Finish > h.frames {
		return errors.New("replay has no start or finish")
	}
	return nil
}

func baselines(b []byte, count int, byID map[int]*class) (map[int]baseline, error) {
	all := map[int]baseline{}
	if len(b) == 0 {
		return all, nil
	}
	r := &bits{b: b}
	for range count {
		r.read(32)
		entity := r.varint()
		c := byID[r.short()]
		end := int(r.read(16)) + r.at
		if r.bad || c == nil || end > len(b)*8 || entity >= maxEntities {
			return nil, errDamaged
		}
		all[entity] = baseline{c, &bits{b: b, at: r.at}, end}
		r.at = end
		r.align()
	}
	if r.at != len(b)*8 {
		return nil, errDamaged
	}
	return all, nil
}

// walk goes through the frames. A frame names things by slot, and which class is in which slot changes along the way.
type walk struct {
	propBits  int
	baselines map[int]baseline
	slots     map[int]*class
	now       Tick
	work      int
}

func (w *walk) frame(r *bits) error {
	r.read(1)
	if r.flag() {
		for range w.count(r) {
			from, slot := r.varint(), r.varint()
			r.varint()
			b, ok := w.baselines[from]
			if r.bad || !ok || slot >= maxEntities {
				return errDamaged
			}
			w.slots[slot] = b.class
			if b.end > b.data.at {
				start := *b.data
				if err := w.payload(&start, b.class); err != nil {
					return err
				}
				if start.at != b.end {
					return fmt.Errorf("%s starts with %d bits, not %d", b.class.name, start.at-b.data.at, b.end-b.data.at)
				}
			}
		}
	}
	changed := make([]int, w.count(r))
	for i := range changed {
		changed[i] = r.short()
	}
	for _, slot := range changed {
		c := w.slots[slot]
		if c == nil {
			return errDamaged
		}
		if err := w.payload(r, c); err != nil {
			return err
		}
	}
	if r.flag() {
		for range w.count(r) {
			delete(w.slots, r.short())
		}
	}
	for part := range 4 { // temporary entities, sounds, messages to players and to entities
		if !r.flag() {
			continue
		}
		n := 1
		if part >= 2 {
			n = w.count(r)
		}
		for range n {
			r.varint()
			r.skip(r.varint() * 8)
		}
	}
	r.align()
	if r.bad {
		return errDamaged
	}
	return nil
}

func (w *walk) count(r *bits) int {
	n := r.short()
	if n > maxEntities {
		r.bad = true
		return 0
	}
	return n
}

func (w *walk) payload(r *bits, c *class) error {
	type ref struct{ prop, element int }
	refs := make([]ref, w.count(r))
	if w.work += len(refs) + 1; w.work > maxWork {
		return errDamaged
	}
	for i := range refs {
		n := int(r.read(w.propBits))
		if r.bad || n >= len(c.props) {
			return errDamaged
		}
		refs[i] = ref{n, c.props[n].index(r)}
	}
	if len(refs) == 0 {
		return errDamaged
	}
	for _, f := range refs {
		v := c.props[f.prop].value(r, f.element)
		if c.name == playerClass {
			w.now.set(c.names[f.prop], v)
		}
	}
	if r.bad {
		return errDamaged
	}
	return nil
}

func (t *Tick) set(name string, v [3]uint32) {
	switch name {
	case "m_vecOrigin":
		t.Pos[0], t.Pos[1], t.Moved = math.Float32frombits(v[0]), math.Float32frombits(v[1]), true
	case "m_vecOrigin[2]":
		t.Pos[2], t.Moved = math.Float32frombits(v[0]), true
	case "m_vecVelocity[0]":
		t.Vel[0] = math.Float32frombits(v[0])
	case "m_vecVelocity[1]":
		t.Vel[1] = math.Float32frombits(v[0])
	case "m_vecVelocity[2]":
		t.Vel[2] = math.Float32frombits(v[0])
	case "wishVel":
		t.Wish = [2]float32{math.Float32frombits(v[0]), math.Float32frombits(v[1])}
	case "m_angEyeAngles[0]":
		t.Pitch = angle(v[0])
	case "m_angEyeAngles[1]":
		t.Yaw = angle(v[0])
	case "m_nPhysicalButtons":
		t.Buttons = int32(v[0])
	case "m_fFlags":
		t.Flags = v[0]
	}
}

func angle(v uint32) float32 {
	a := float32(v) * 360 / 2048
	if a > 180 {
		a -= 360
	}
	return a
}
