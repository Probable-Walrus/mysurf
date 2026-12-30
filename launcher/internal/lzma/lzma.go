// Package lzma unpacks the LZMA blocks that Source games put inside their files: compressed parts of a map, and the body of a
// Momentum Mod replay. Go's standard library has no LZMA.
package lzma

import (
	"encoding/binary"
	"errors"
	"fmt"
)

var errDamaged = errors.New("damaged LZMA data")

const headerSize = 17

func Is(b []byte) bool { return len(b) >= headerSize && string(b[:4]) == "LZMA" }

// Unpack reads a block with Valve's header: "LZMA", unpacked size, packed size, 5 bytes of properties. Data after it is ignored.
// More than limit bytes is refused before anything is allocated.
func Unpack(b []byte, limit int) ([]byte, error) {
	if !Is(b) {
		return nil, errors.New("not an LZMA block")
	}
	size, packed := binary.LittleEndian.Uint32(b[4:]), binary.LittleEndian.Uint32(b[8:])
	if uint64(size) > uint64(limit) {
		return nil, fmt.Errorf("LZMA block of %d bytes, more than %d", size, limit)
	}
	if uint64(packed) > uint64(len(b)-headerSize) {
		return nil, errDamaged
	}
	return decode(b[12:17], b[headerSize:headerSize+int(packed)], int(size))
}

// The names below are those of the LZMA specification (7-zip.org/sdk.html).

const (
	states       = 12
	matchMinLen  = 2
	endPosModel  = 14
	fullDistance = 128
	alignBits    = 4
)

type prob = uint16

type rangeDecoder struct {
	in        []byte
	at        int
	rng, code uint32
	bad       bool
}

func (d *rangeDecoder) next() byte {
	if d.at >= len(d.in) {
		d.bad = true
		return 0
	}
	d.at++
	return d.in[d.at-1]
}

func (d *rangeDecoder) normalize() {
	if d.rng < 1<<24 {
		d.rng <<= 8
		d.code = d.code<<8 | uint32(d.next())
	}
}

func (d *rangeDecoder) bit(p *prob) int {
	bound := (d.rng >> 11) * uint32(*p)
	var b int
	if d.code < bound {
		*p += (1<<11 - *p) >> 5
		d.rng = bound
	} else {
		*p -= *p >> 5
		d.code -= bound
		d.rng -= bound
		b = 1
	}
	d.normalize()
	return b
}

func (d *rangeDecoder) direct(n int) (v uint32) {
	for ; n > 0; n-- {
		d.rng >>= 1
		d.code -= d.rng
		t := 0 - d.code>>31
		d.code += d.rng & t
		v = v<<1 + t + 1
		d.normalize()
	}
	return v
}

func (d *rangeDecoder) tree(p []prob, bits int) int {
	m := 1
	for range bits {
		m = m<<1 + d.bit(&p[m])
	}
	return m - 1<<bits
}

func (d *rangeDecoder) reverse(p []prob, bits int) (v int) {
	m := 1
	for i := range bits {
		b := d.bit(&p[m])
		m = m<<1 + b
		v |= b << i
	}
	return v
}

func half(p []prob) []prob {
	for i := range p {
		p[i] = 1 << 10
	}
	return p
}

type lengths struct {
	choice   [2]prob
	low, mid [16][8]prob
	high     [256]prob
}

func (l *lengths) init() {
	half(l.choice[:])
	for i := range l.low {
		half(l.low[i][:])
		half(l.mid[i][:])
	}
	half(l.high[:])
}

func (l *lengths) read(d *rangeDecoder, pos int) int {
	if d.bit(&l.choice[0]) == 0 {
		return d.tree(l.low[pos][:], 3)
	}
	if d.bit(&l.choice[1]) == 0 {
		return 8 + d.tree(l.mid[pos][:], 3)
	}
	return 16 + d.tree(l.high[:], 8)
}

func decode(props, in []byte, size int) ([]byte, error) {
	p := int(props[0])
	if p >= 9*5*5 || len(in) < 5 {
		return nil, errDamaged
	}
	lc, lp, pb := p%9, p/9%5, p/45
	literal := half(make([]prob, 0x300<<(lc+lp)))
	var isMatch, isRep0Long [states][16]prob
	var isRep, isRepG0, isRepG1, isRepG2 [states]prob
	for i := range states {
		half(isMatch[i][:])
		half(isRep0Long[i][:])
	}
	for _, x := range []*[states]prob{&isRep, &isRepG0, &isRepG1, &isRepG2} {
		half(x[:])
	}
	var slot [4][64]prob
	for i := range slot {
		half(slot[i][:])
	}
	var special [fullDistance]prob
	var align [1 << alignBits]prob
	half(special[:])
	half(align[:])
	var matchLen, repLen lengths
	matchLen.init()
	repLen.init()

	d := &rangeDecoder{in: in, rng: 0xFFFFFFFF}
	if d.next() != 0 {
		return nil, errDamaged
	}
	for range 4 {
		d.code = d.code<<8 | uint32(d.next())
	}
	out := make([]byte, 0, size)
	var rep [4]int
	state := 0
	for len(out) < size && !d.bad {
		pos := len(out) & (1<<pb - 1)
		if d.bit(&isMatch[state][pos]) == 0 {
			prev := 0
			if len(out) > 0 {
				prev = int(out[len(out)-1])
			}
			t := literal[0x300*((len(out)&(1<<lp-1))<<lc+prev>>(8-lc)):]
			sym := 1
			if state >= 7 {
				if rep[0] >= len(out) {
					return nil, errDamaged
				}
				match := int(out[len(out)-rep[0]-1])
				for sym < 0x100 {
					mb := match >> 7 & 1
					match <<= 1
					b := d.bit(&t[(1+mb)<<8+sym])
					sym = sym<<1 | b
					if mb != b {
						break
					}
				}
			}
			for sym < 0x100 {
				sym = sym<<1 | d.bit(&t[sym])
			}
			out = append(out, byte(sym))
			switch {
			case state < 4:
				state = 0
			case state < 10:
				state -= 3
			default:
				state -= 6
			}
			continue
		}
		var n int
		if d.bit(&isRep[state]) != 0 {
			if len(out) == 0 {
				return nil, errDamaged
			}
			if d.bit(&isRepG0[state]) == 0 {
				if d.bit(&isRep0Long[state][pos]) == 0 {
					if rep[0] >= len(out) {
						return nil, errDamaged
					}
					state = after(state, 9, 11)
					out = append(out, out[len(out)-rep[0]-1])
					continue
				}
			} else if d.bit(&isRepG1[state]) == 0 {
				rep[0], rep[1] = rep[1], rep[0]
			} else if d.bit(&isRepG2[state]) == 0 {
				rep[0], rep[1], rep[2] = rep[2], rep[0], rep[1]
			} else {
				rep[0], rep[1], rep[2], rep[3] = rep[3], rep[0], rep[1], rep[2]
			}
			n = repLen.read(d, pos)
			state = after(state, 8, 11)
		} else {
			rep[3], rep[2], rep[1] = rep[2], rep[1], rep[0]
			n = matchLen.read(d, pos)
			state = after(state, 7, 10)
			s := d.tree(slot[min(n, 3)][:], 6)
			dist := s
			if s >= 4 {
				bits := s>>1 - 1
				dist = (2 | s&1) << bits
				if s < endPosModel {
					dist += d.reverse(special[dist-s:], bits)
				} else {
					dist += int(d.direct(bits-alignBits)) << alignBits
					dist += d.reverse(align[:], alignBits)
				}
			}
			rep[0] = dist
		}
		n += matchMinLen
		if rep[0] >= len(out) || n > size-len(out) { // also the end marker, which can't come before everything is there
			return nil, errDamaged
		}
		for range n {
			out = append(out, out[len(out)-rep[0]-1])
		}
	}
	if d.bad {
		return nil, errDamaged
	}
	return out, nil
}

func after(state, literal, match int) int {
	if state < 7 {
		return literal
	}
	return match
}
