package replay

import (
	"bytes"
	"math"
	"reflect"
	"testing"
	"time"
)

func run(pre, count, post int) *Replay {
	r := &Replay{Map: "surf_x", Seconds: float32(count) * 0.015, Tickrate: 1 / 0.015, When: time.Unix(1700000000, 0), Pre: pre, Post: post}
	for i := range pre + count + post {
		f := Frame{Pos: [3]float32{float32(i) * 15, 0, 64}, Yaw: 179, Buttons: 8, MoveType: Walk, Stage: 1}
		if i%2 == 1 {
			f.Yaw = -179
		}
		if i >= pre+count/2 {
			f.Pos[2], f.Stage = 5000, 2
		}
		r.Frames = append(r.Frames, f)
	}
	return r
}

func TestWhatIsWrittenCanBeRead(t *testing.T) {
	for _, r := range []*Replay{run(10, 200, 5), run(0, 20, 0)} {
		for _, skipped := range [][]Skip{nil, {{1, 2, 3.5}, {40, 1, 9}}} {
			r.Skipped = skipped
			var b bytes.Buffer
			if err := r.Write(&b); err != nil {
				t.Fatal(err)
			}
			got, err := Read(b.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, r) {
				t.Errorf("%+v", got)
			}
		}
	}
}

// What the timer reads, field by field: see ReadReplayHeader in its replay-file.inc.
func TestLayout(t *testing.T) {
	var b bytes.Buffer
	if err := run(1, 12, 0).Write(&b); err != nil {
		t.Fatal(err)
	}
	start := "12:{SHAVITREPLAYFORMAT}{FINAL}\nsurf_x\x00" + "\x00\x00" + "\x01\x00\x00\x00" + "\x0c\x00\x00\x00"
	if !bytes.HasPrefix(b.Bytes(), []byte(start)) {
		t.Errorf("%q", b.Bytes()[:60])
	}
	if want := len(start) + 4*6 + 1 + 4 + 1 + 13*44; b.Len() != want {
		t.Errorf("%d bytes, want %d", b.Len(), want)
	}
}

func TestDamagedFilesGiveAnError(t *testing.T) {
	var b bytes.Buffer
	run(3, 30, 3).Write(&b)
	for n := range b.Len() {
		if _, err := Read(b.Bytes()[:n]); err == nil {
			t.Fatalf("cut off at %d, and no error", n)
		}
	}
	for i := range 80 {
		x := bytes.Clone(b.Bytes())
		x[i] ^= 0xff
		Read(x)
	}
}

func TestAnotherTickrate(t *testing.T) {
	r := run(20, 400, 4)
	q := r.At(100)
	if q.Tickrate != 100 || q.Pre != 30 || len(q.Frames)-q.Pre-q.Post != 600 || q.Seconds != r.Seconds {
		t.Fatalf("pre %d, post %d, of %d", q.Pre, q.Post, len(q.Frames))
	}
	if q.Frames[q.Pre] != r.Frames[r.Pre] {
		t.Error("the run starts somewhere else")
	}
	for i, f := range q.Frames {
		if f.Pos[2] != 64 && f.Pos[2] != 5000 {
			t.Fatalf("frame %d is in the middle of a teleport: %v", i, f.Pos)
		}
		if math.Abs(float64(f.Yaw)) < 178.9 {
			t.Fatalf("frame %d turned the long way round: %v", i, f.Yaw)
		}
		if i > 0 && f.Pos[2] == q.Frames[i-1].Pos[2] && f.Pos[0] < q.Frames[i-1].Pos[0] {
			t.Fatalf("frame %d goes back", i)
		}
	}
	if r.At(67) == r || r.At(66) == nil {
		t.Error("67 is another tickrate")
	}
}
