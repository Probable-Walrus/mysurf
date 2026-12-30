package zones

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// Zone types the app needs to know. The timer has 20; the rest pass through as they are.
const (
	Start      = 0
	End        = 1
	Stage      = 2
	Checkpoint = 3
)

type Zone struct {
	Map        string
	Type       int
	Box        [9]float64 // corner 1, corner 2, destination
	Track      int        // 0 is the main course, 1 and up are bonuses
	Flags      int
	Data       int // stage or checkpoint number
	SpeedLimit int
	Form       int // 0 is a box; others attach to something in the map named by Target
	Target     string
}

//go:embed zones.tsv.gz
var data []byte

var builtIn = sync.OnceValues(func() ([]Zone, error) { return Decode(data) })

func Complete(zs []Zone) map[string]bool {
	ends, out := map[string]int{}, map[string]bool{}
	for _, z := range zs {
		if z.Track == 0 && (z.Type == Start || z.Type == End) {
			if ends[z.Map] |= 1 << z.Type; ends[z.Map] == 3 {
				out[z.Map] = true
			}
		}
	}
	return out
}

func (z Zone) line() string {
	f := []string{z.Map, strconv.Itoa(z.Type)}
	for _, v := range z.Box {
		f = append(f, strconv.FormatFloat(v, 'g', -1, 64))
	}
	for _, v := range []int{z.Track, z.Flags, z.Data, z.SpeedLimit, z.Form} {
		f = append(f, strconv.Itoa(v))
	}
	return strings.Join(append(f, z.Target), "\t")
}

func Encode(zs []Zone) []byte {
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	for _, z := range zs {
		io.WriteString(w, z.line()+"\n")
	}
	w.Close()
	return b.Bytes()
}

func Decode(file []byte) ([]Zone, error) {
	r, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		return nil, err
	}
	text, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var out []Zone
	for _, line := range strings.Split(strings.TrimSuffix(string(text), "\n"), "\n") {
		z, err := FromColumns(strings.Split(line, "\t"))
		if err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	return out, nil
}

func FromColumns(f []string) (z Zone, err error) {
	if len(f) != 17 || f[0] == "" {
		return z, fmt.Errorf("bad zone: %q", f)
	}
	z.Map, z.Target = f[0], f[16]
	for i := range z.Box {
		if z.Box[i], err = strconv.ParseFloat(f[2+i], 64); err != nil {
			return z, fmt.Errorf("bad zone: %q", f)
		}
	}
	for i, p := range map[int]*int{1: &z.Type, 11: &z.Track, 12: &z.Flags, 13: &z.Data, 14: &z.SpeedLimit, 15: &z.Form} {
		if *p, err = strconv.Atoi(f[i]); err != nil {
			return z, fmt.Errorf("bad zone: %q", f)
		}
	}
	return z, nil
}
