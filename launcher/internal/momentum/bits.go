package momentum

import "math"

// bits reads a bit stream as the Source engine writes it, lowest bit first. Reading past the end sets bad and gives zeros, so
// callers check once per frame.
type bits struct {
	b   []byte
	at  int
	bad bool
}

func (r *bits) read(n int) (v uint32) {
	if r.at+n > len(r.b)*8 {
		r.bad = true
		return 0
	}
	for got := 0; got < n; {
		take := min(8-r.at&7, n-got)
		v |= uint32(r.b[r.at>>3]>>(r.at&7)) & (1<<take - 1) << got
		got += take
		r.at += take
	}
	return v
}

func (r *bits) flag() bool { return r.read(1) == 1 }

func (r *bits) float() float32 { return math.Float32frombits(r.read(32)) }

// short is the engine's UBitVar: 6 bits, the top two of which say how many more follow.
func (r *bits) short() int {
	v := r.read(6)
	if more := [4]int{0, 4, 8, 28}[v>>4]; more > 0 {
		v = v&15 | r.read(more)<<4
	}
	return int(v)
}

func (r *bits) varint() int {
	var v uint32
	for shift := 0; shift < 35; shift += 7 {
		b := r.read(8)
		v |= b & 0x7f << shift
		if b&0x80 == 0 {
			return int(v)
		}
	}
	r.bad = true
	return 0
}

func (r *bits) skip(n int) {
	if n < 0 || n > len(r.b)*8-r.at {
		r.bad = true
		return
	}
	r.at += n
}

func (r *bits) align() { r.at = (r.at + 7) &^ 7 }
