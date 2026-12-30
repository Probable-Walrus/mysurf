package testkit

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

type Box struct {
	Min, Max [3]float64
	Keys     map[string]string
}

func BSP(boxes []Box, points []map[string]string) []byte { return BSPWithProps(boxes, points, nil) }

type Prop struct {
	Model          string
	Origin, Angles [3]float64
	Shape          []Box
}

func PHY(shape []Box) []byte {
	le := binary.LittleEndian
	f := func(b []byte, v float64) []byte { return le.AppendUint32(b, math.Float32bits(float32(v))) }
	body := append([]byte("VPHY"), 0, 1, 0, 0) // version, made of convex pieces
	body = append(body, make([]byte, 20)...)
	surface := len(body)
	body = append(body, make([]byte, 48)...)
	copy(body[surface+44:], "IVPS")
	var ledges []int
	for _, box := range shape {
		ledges = append(ledges, len(body))
		header := le.AppendUint32(nil, 16+12*16) // the points follow the triangles
		header = le.AppendUint32(header, 0)
		header = le.AppendUint32(header, 0)
		header = le.AppendUint16(header, 12)
		body = append(body, le.AppendUint16(header, 0)...)
		for _, t := range [12][3]uint32{{0, 1, 3}, {0, 3, 2}, {4, 7, 5}, {4, 6, 7}, {0, 5, 1}, {0, 4, 5}, {2, 3, 7}, {2, 7, 6}, {0, 2, 6}, {0, 6, 4}, {1, 5, 7}, {1, 7, 3}} {
			body = le.AppendUint32(body, 0)
			for _, corner := range t {
				body = le.AppendUint32(body, corner)
			}
		}
		for corner := range 8 {
			at := box.Min
			for k := range 3 {
				if corner>>k&1 == 1 {
					at[k] = box.Max[k]
				}
			}
			for _, v := range []float64{at[0] * 0.0254, -at[2] * 0.0254, at[1] * 0.0254, 0} { // metres, with up and sideways the other way round
				body = f(body, v)
			}
		}
	}
	le.PutUint32(body[surface+32:], uint32(len(body)-surface))
	for i, ledge := range ledges { // every piece but the last hangs to the left of a node of its own
		if i < len(ledges)-1 {
			body = le.AppendUint32(body, 56)
			body = append(body, make([]byte, 24)...)
		}
		body = le.AppendUint32(body, 0)
		body = le.AppendUint32(body, uint32(int32(ledge-(len(body)-4))))
		body = append(body, make([]byte, 20)...)
	}
	out := le.AppendUint32(nil, 16)
	out = le.AppendUint32(out, 0)
	out = le.AppendUint32(out, 1)
	out = le.AppendUint32(out, 0)
	return append(le.AppendUint32(out, uint32(len(body))), body...)
}

func BSPWithProps(boxes []Box, points []map[string]string, props []Prop) []byte {
	le := binary.LittleEndian
	var lumps [64][]byte
	entity := func(keys map[string]string) {
		lumps[0] = append(lumps[0], "{\n"...)
		for k, v := range keys {
			lumps[0] = fmt.Appendf(lumps[0], "%q %q\n", k, v)
		}
		lumps[0] = append(lumps[0], "}\n"...)
	}
	f := func(b []byte, v float64) []byte { return le.AppendUint32(b, math.Float32bits(float32(v))) }
	models := [][]Box{nil}
	for _, b := range boxes {
		if b.Keys == nil {
			models[0] = append(models[0], b)
		} else {
			models = append(models, []Box{b})
		}
	}
	entity(map[string]string{"classname": "worldspawn"})
	lumps[6] = make([]byte, 72)
	lumps[12] = make([]byte, 4) // edge 0 is never used
	for n, m := range models {
		faces := len(lumps[7]) / 56
		leaf := make([]byte, 32)
		le.PutUint16(leaf[24:], uint16(len(lumps[17])/2))
		le.PutUint16(leaf[26:], uint16(len(m)))
		lumps[10] = append(lumps[10], leaf...)
		model := make([]byte, 48)
		le.PutUint32(model[36:], uint32(int32(-1-n)))
		le.PutUint32(model[40:], uint32(faces))
		le.PutUint32(model[44:], uint32(len(m)*6))
		lumps[14] = append(lumps[14], model...)
		for _, b := range m {
			lumps[17] = le.AppendUint16(lumps[17], uint16(len(lumps[18])/12))
			for _, v := range []int{len(lumps[19]) / 8, 6, 1} { // first side, sides, solid
				lumps[18] = le.AppendUint32(lumps[18], uint32(v))
			}
			for k := range 6 {
				lumps[7] = append(lumps[7], side(lumps[:], b, k)...)
				lumps[19] = le.AppendUint64(lumps[19], uint64(len(lumps[1])/20))
				var normal [3]float64
				d := b.Max[k/2]
				if normal[k/2] = 1; k%2 == 1 {
					normal[k/2], d = -1, -b.Min[k/2]
				}
				for _, v := range append(normal[:], d) {
					lumps[1] = f(lumps[1], v)
				}
				lumps[1] = le.AppendUint32(lumps[1], 0)
			}
			if b.Keys != nil {
				keys := map[string]string{"model": fmt.Sprint("*", n)}
				for k, v := range b.Keys {
					keys[k] = v
				}
				entity(keys)
			}
		}
	}
	for _, p := range points {
		entity(p)
	}
	if len(props) > 0 {
		var names, placed, carried bytes.Buffer
		z := zip.NewWriter(&carried)
		for i, p := range props {
			name := make([]byte, 128)
			copy(name, p.Model)
			names.Write(name)
			one := make([]byte, 72)
			for k := range 3 {
				le.PutUint32(one[4*k:], math.Float32bits(float32(p.Origin[k])))
				le.PutUint32(one[12+4*k:], math.Float32bits(float32(p.Angles[k])))
			}
			le.PutUint16(one[24:], uint16(i))
			one[30] = 6 // stops things with the shape in its own file
			placed.Write(one)
			if p.Shape != nil {
				w, _ := z.CreateHeader(&zip.FileHeader{Name: strings.TrimSuffix(p.Model, ".mdl") + ".phy", Method: zip.Store})
				w.Write(PHY(p.Shape))
			}
		}
		z.Close()
		data := le.AppendUint32(nil, uint32(len(props)))
		data = append(data, names.Bytes()...)
		data = le.AppendUint32(data, 0)
		data = le.AppendUint32(data, uint32(len(props)))
		data = append(data, placed.Bytes()...)
		start := 1036
		for _, l := range lumps[:35] {
			start += len(l)
		}
		lumps[35] = le.AppendUint32(nil, 1)
		lumps[35] = append(lumps[35], "prps"...)
		lumps[35] = le.AppendUint32(lumps[35], 10<<16)
		lumps[35] = le.AppendUint32(lumps[35], uint32(start+20))
		lumps[35] = le.AppendUint32(lumps[35], uint32(len(data)))
		lumps[35] = append(lumps[35], data...)
		lumps[40] = carried.Bytes()
	}
	out := append([]byte("VBSP"), 20, 0, 0, 0)
	at := 1036
	for i, l := range lumps {
		version := 0
		if i == 10 {
			version = 1
		}
		for _, v := range []int{at, len(l), version, 0} {
			out = le.AppendUint32(out, uint32(v))
		}
		at += len(l)
	}
	return append(append(out, 0, 0, 0, 0), bytes.Join(lumps[:], nil)...)
}

func side(lumps [][]byte, b Box, k int) []byte {
	le := binary.LittleEndian
	face := make([]byte, 56)
	le.PutUint16(face, uint16(len(lumps[1])/20))
	le.PutUint32(face[4:], uint32(len(lumps[13])/4))
	le.PutUint16(face[8:], 4)
	le.PutUint16(face[12:], 0xFFFF)
	x, y, z := k/2, (k/2+1)%3, (k/2+2)%3
	first := len(lumps[3]) / 12
	for i := range 4 {
		c := i
		if k%2 == 0 {
			c = 3 - i // the game's tools go around clockwise, seen from outside
		}
		var p [3]float64
		p[x], p[y], p[z] = b.Max[x], b.Min[y], b.Min[z]
		if k%2 == 1 {
			p[x] = b.Min[x]
		}
		if c == 1 || c == 2 {
			p[y] = b.Max[y]
		}
		if c >= 2 {
			p[z] = b.Max[z]
		}
		for _, v := range p {
			lumps[3] = le.AppendUint32(lumps[3], math.Float32bits(float32(v)))
		}
		lumps[13] = le.AppendUint32(lumps[13], uint32(len(lumps[12])/4))
		lumps[12] = le.AppendUint16(le.AppendUint16(lumps[12], uint16(first+i)), uint16(first+(i+1)%4))
	}
	return face
}

type Tick struct {
	Pos, Vel [3]float32
	Wish     [2]float32
	Flags    uint32
}

type Run struct {
	Map, Player   string
	Time          float64
	Start, Finish int
	Ticks         []Tick
}

type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) put(v uint32, bits int) {
	for i := range bits {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>i&1) << (w.n % 8)
		w.n++
	}
}

func (w *bitWriter) short(v int) {
	if v < 16 {
		w.put(uint32(v), 6)
	} else {
		w.put(uint32(v&15|32), 6)
		w.put(uint32(v>>4), 8)
	}
}

var playerProps = []string{"m_vecOrigin", "m_vecOrigin[2]", "m_vecVelocity[0]", "m_vecVelocity[1]", "m_vecVelocity[2]", "wishVel", "m_fFlags", "m_nModelIndex"}

// MTV writes a run as Momentum does: its header, and a packed body with a class table, a keyframe and one frame per tick.
func (r Run) MTV() []byte {
	le := binary.LittleEndian
	player := func(w *bitWriter, t Tick) {
		bits := math.Float32bits
		w.short(len(playerProps))
		for i := range playerProps {
			w.put(uint32(i), 6)
		}
		for _, v := range []float32{t.Pos[0], t.Pos[1], t.Pos[2], t.Vel[0], t.Vel[1], t.Vel[2], t.Wish[0], t.Wish[1]} {
			w.put(bits(v), 32)
		}
		w.put(t.Flags, 11)
		w.put(12345, 32)
	}

	var body []byte
	body = le.AppendUint16(body, 2)
	body = append(le.AppendUint32(body, uint32(r.Start)), 0)
	body = append(le.AppendUint32(body, uint32(r.Finish)), 1)
	body = append(append(body, 0), "CMomentumPlayer\x00"...)
	body = append(body, byte(len(playerProps)))
	for _, p := range playerProps {
		body = append(append(body, p...), 0)
	}
	var payload bitWriter
	player(&payload, r.Ticks[0])
	base := bitWriter{}
	base.put(0, 32)
	base.put(1, 8)
	base.short(0)
	base.put(uint32(payload.n), 16)
	for i := range payload.n {
		base.put(uint32(payload.b[i/8]>>(i%8)&1), 1)
	}
	body = append(le.AppendUint32(body, uint32(len(base.b))), base.b...)
	body = le.AppendUint32(body, 0)

	var frames []byte
	anchor := 0
	for i, t := range r.Ticks {
		if i == r.Start+1 {
			anchor = len(frames)
		}
		var w bitWriter
		w.put(0, 2) // flag, nothing created
		w.short(1)
		w.short(0)
		player(&w, t)
		w.put(0, 5) // nothing removed, no messages
		frames = append(frames, w.b...)
	}
	var key bitWriter
	key.put(2, 2) // something created
	key.short(1)
	for _, v := range []uint32{1, 0, 7} { // from baseline 1, in slot 0
		key.put(v, 8)
	}
	key.short(0)
	key.put(0, 5)
	body = le.AppendUint64(body, 0)
	for _, v := range []int{r.Start, 0, anchor, len(key.b)} {
		body = le.AppendUint32(body, uint32(v))
	}
	body = append(body, key.b...)
	body = append(le.AppendUint32(body, uint32(len(frames))), frames...)

	h := make([]byte, 195)
	copy(h, "MMTV")
	le.PutUint32(h[4:], 2)
	le.PutUint64(h[8:], 1700000000000)
	copy(h[16:], r.Map)
	h[122] = 1
	le.PutUint32(h[123:], math.Float32bits(0.015))
	copy(h[135:167], r.Player)
	le.PutUint64(h[169:], math.Float64bits(r.Time))
	le.PutUint32(h[177:], uint32(len(r.Ticks)))
	le.PutUint32(h[181:], 2)
	le.PutUint32(h[185:], 1)
	h[189], h[192] = 1, 6 // classes, bits of a property number
	h = append(h, 3, 0, 0, 0, '{', '}', 0)
	return append(h, LZMA(body)...)
}

func LZMA(data []byte) []byte {
	var out []byte
	low, rng, cache, pending := uint64(0), uint32(0xFFFFFFFF), byte(0), 1
	shift := func() {
		if low < 0xFF000000 || low >= 1<<32 {
			for ; pending > 0; pending-- {
				out = append(out, cache+byte(low>>32))
				cache = 0xFF
			}
			cache = byte(low >> 24)
		}
		pending++
		low = low & 0x00FFFFFF << 8
	}
	encode := func(p *uint16, bit int) {
		bound := rng >> 11 * uint32(*p)
		if bit == 0 {
			rng = bound
			*p += (1<<11 - *p) >> 5
		} else {
			low += uint64(bound)
			rng -= bound
			*p -= *p >> 5
		}
		for rng < 1<<24 {
			rng <<= 8
			shift()
		}
	}
	var match [4]uint16
	var literal [8][0x300]uint16
	for i := range match {
		match[i] = 1 << 10
	}
	for i := range literal {
		for k := range literal[i] {
			literal[i][k] = 1 << 10
		}
	}
	prev := byte(0)
	for i, b := range data {
		encode(&match[i%4], 0)
		for sym, k := 1, 7; k >= 0; k-- {
			bit := int(b >> k & 1)
			encode(&literal[prev>>5][sym], bit)
			sym = sym<<1 | bit
		}
		prev = b
	}
	for range 5 {
		shift()
	}
	h := []byte("LZMA")
	h = binary.LittleEndian.AppendUint32(h, uint32(len(data)))
	h = binary.LittleEndian.AppendUint32(h, uint32(len(out)))
	return append(append(h, 3+9*(0+5*2), 0, 0, 1, 0), out...)
}
