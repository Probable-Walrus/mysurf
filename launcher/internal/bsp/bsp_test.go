package bsp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"surflauncher/internal/testkit"
)

func TestRead(t *testing.T) {
	m, err := Read(testkit.CourseBSP(testkit.Course()))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Brushes) != 5 || len(m.Entities) != 4 || m.Entities[0].Class() != "worldspawn" {
		t.Fatalf("%d brushes, %d entities", len(m.Brushes), len(m.Entities))
	}
	tele := m.Brushes[4]
	if m.Entities[tele.Entity].Keys["target"] != "to_2" || tele.Min != (Vec{1500, -200, -300}) || tele.Max != (Vec{1600, 200, -100}) || len(tele.Planes) != 6 {
		t.Errorf("%+v", tele)
	}
	if g := m.Brushes[0].Gap(Vec{0, 0, 3}, Standing); math.Abs(g-3) > 1e-6 {
		t.Errorf("3 units above the floor is %v", g)
	}
	if g := m.Brushes[0].Gap(Vec{0, 0, -100}, Standing); math.Abs(g+26) > 1e-6 { // out through the bottom is nearest
		t.Errorf("from below: %v", g)
	}
}

func TestBrushEntitiesStandWhereTheyArePlaced(t *testing.T) {
	m, err := Read(testkit.BSP([]testkit.Box{{Min: [3]float64{-10, -20, 0}, Max: [3]float64{10, 20, 5},
		Keys: map[string]string{"classname": "func_brush", "origin": "100 200 300", "angles": "0 90 0"}}}, nil))
	if err != nil {
		t.Fatal(err)
	}
	b := m.Brushes[0]
	for k, want := range []float64{80, 190, 300} {
		if math.Abs(b.Min[k]-want) > 0.01 {
			t.Errorf("from %v", b.Min)
			break
		}
	}
}

func TestPackedPartsAndDamage(t *testing.T) {
	good := testkit.CourseBSP(testkit.Course())
	if _, err := Read(append([]byte("VBSP\x19"), good[5:]...)); err == nil {
		t.Error("a map for another game was read")
	}
	packed := bytes.Clone(good)
	h := packed[8+16*planes:]
	at, size := binary.LittleEndian.Uint32(h), binary.LittleEndian.Uint32(h[4:])
	lump := testkit.LZMA(good[at : at+size])
	binary.LittleEndian.PutUint32(h, uint32(len(packed)))
	binary.LittleEndian.PutUint32(h[4:], uint32(len(lump)))
	a, _ := Read(good)
	if b, err := Read(append(packed, lump...)); err != nil || !reflect.DeepEqual(a.Brushes, b.Brushes) {
		t.Error("the packed map is another one: ", err)
	}
	for i := 0; i < len(good); i += 7 {
		Read(good[:i])
		b := bytes.Clone(good)
		b[i] ^= 0xff
		Read(b)
	}
}

func TestMeshShowsWhatYouSee(t *testing.T) {
	read := func(boxes ...testkit.Box) ([]Face, error) {
		f := filepath.Join(t.TempDir(), "a.bsp")
		if err := os.WriteFile(f, testkit.BSP(boxes, nil), 0o644); err != nil {
			t.Fatal(err)
		}
		return ReadMesh(f)
	}
	world := testkit.Box{Min: [3]float64{0, 0, 0}, Max: [3]float64{100, 200, 50}}
	next := testkit.Box{Min: [3]float64{100, 0, 0}, Max: [3]float64{300, 200, 50}}
	box := func(keys map[string]string) testkit.Box {
		return testkit.Box{Min: [3]float64{-10, -10, -10}, Max: [3]float64{10, 10, 10}, Keys: keys}
	}
	all, err := read(world, next, box(map[string]string{"classname": "trigger_teleport"}),
		box(map[string]string{"classname": "func_brush", "origin": "1000 0 0", "angles": "60 0 0"}))
	if err != nil || len(all) != 18 {
		t.Fatalf("%d faces, %v", len(all), err)
	}
	surfable := 0
	for i, f := range all {
		if len(f.Points) != 4 || f.Points[2].Sub(f.Points[0]).Cross(f.Points[1].Sub(f.Points[0])).Dot(f.N) <= 0 {
			t.Errorf("face %d goes around the wrong way: %+v", i, f)
		}
		if f.Surfable() {
			surfable++
			if f.Points[0][0] < 900 {
				t.Errorf("not where it is placed: %v", f.Points)
			}
		}
	}
	if surfable != 1 { // of the turned box, one side is steep enough, and you could stand on the other
		t.Errorf("%d surfable", surfable)
	}
	seams := 0
	for _, f := range all[:12] {
		for k, p := range f.Points {
			if q := f.Points[(k+1)%4]; !f.Outer[k] {
				if seams++; p[0] != 100 || q[0] != 100 {
					t.Errorf("a real edge from %v to %v is left out", p, q)
				}
			}
		}
	}
	if seams == 0 {
		t.Error("the seam between the two boxes is drawn")
	}

	b := Pack(all)
	triangles, lines := binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint32(b[4:])
	if triangles != 18*6 || lines != uint32(2*(18*4-seams)) || len(b) != 8+12*int(triangles+lines) {
		t.Errorf("%d corners, %d ends, %d bytes", triangles, lines, len(b))
	}
	if _, err := read(box(map[string]string{"classname": "trigger_push"})); err == nil {
		t.Error("a map with nothing to see was drawn")
	}
}

func lower[T any](t *testing.T, limit *T, to T) {
	was := *limit
	*limit = to
	t.Cleanup(func() { *limit = was })
}

func TestAMapMayOnlyUseWhatARealOneNeeds(t *testing.T) {
	boxes, points := testkit.Course()
	good := testkit.CourseBSP(boxes, points)
	file := filepath.Join(t.TempDir(), "surf_course.bsp")
	if err := os.WriteFile(file, good, 0o644); err != nil {
		t.Fatal(err)
	}
	fine := func(when string) {
		t.Helper()
		if _, err := Open(file); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if _, err := ReadMesh(file); err != nil {
			t.Fatalf("%s, drawing: %v", when, err)
		}
	}
	tooBig := func(what string) {
		t.Helper()
		if _, err := Open(file); !errors.Is(err, ErrTooBig) {
			t.Errorf("%s: reading gave %v", what, err)
		}
		if _, err := ReadMesh(file); !errors.Is(err, ErrTooBig) {
			t.Errorf("%s: drawing gave %v", what, err)
		}
	}
	fine("with the usual limits")

	t.Run("file size", func(t *testing.T) { lower(t, &maxFile, int64(len(good)-1)); tooBig("a file over the limit") })
	t.Run("memory", func(t *testing.T) { lower(t, &maxParsed, 2000); tooBig("more entities and brushes than the limit") })
	t.Run("time", func(t *testing.T) { lower(t, &maxTime, -time.Second); tooBig("no time left") })
	fine("afterwards")

	f := file2(100)
	if b, err := f.unpacked(testkit.LZMA(make([]byte, 60))); err != nil || len(b) != 60 || f.left.lumps != 40 {
		t.Errorf("a part within the allowance: %d bytes, %v, %d left", len(b), err, f.left.lumps)
	}
	if _, err := f.unpacked(testkit.LZMA(make([]byte, 60))); err == nil {
		t.Error("a second part went over the allowance and was unpacked")
	}
}

func file2(lumps int) file {
	return file{left: &budget{lumps: lumps, parsed: 1 << 20, until: time.Now().Add(time.Minute)}}
}

func TestTooManyEntities(t *testing.T) {
	lower(t, &maxParsed, 1<<20)
	defer func() {
		if r := recover(); r != any(ErrTooBig) {
			t.Errorf("stopped by %v", r)
		}
	}()
	parseEntities(strings.Repeat("{", 100_000), newBudget())
	t.Error("a hundred thousand entities fitted into one megabyte")
}

func TestAPropBecomesBrushes(t *testing.T) {
	box := testkit.Box{Min: [3]float64{-100, -50, 0}, Max: [3]float64{100, 50, 20}}
	m, err := Read(testkit.BSPWithProps([]testkit.Box{{Min: [3]float64{-900, -900, -964}, Max: [3]float64{-800, -800, -900}}}, nil,
		[]testkit.Prop{{Model: "models/a.mdl", Origin: [3]float64{1000, 0, 500}, Angles: [3]float64{0, 90, 0}, Shape: []testkit.Box{box, {Min: [3]float64{300, 300, 300}, Max: [3]float64{310, 310, 310}}}},
			{Model: "models/gone.mdl", Origin: [3]float64{0, 0, 0}}}))
	if err != nil {
		t.Fatal(err)
	}
	if m.Props != 1 || m.Unseen != 1 || len(m.Brushes) != 3 {
		t.Fatalf("props %d, unseen %d, brushes %d", m.Props, m.Unseen, len(m.Brushes))
	}
	var b Brush // the large piece, whichever place it has: turned a quarter, so 200 long along y now
	for _, x := range m.Brushes {
		if math.Abs(x.Max[1]-x.Min[1]-200) < 0.01 {
			b = x
		}
	}
	for k, want := range [2]Vec{{950, -100, 500}, {1050, 100, 520}} {
		if got := [2]Vec{b.Min, b.Max}[k]; got.Sub(want).Len() > 0.01 {
			t.Errorf("box around it: %v, want %v", got, want)
		}
	}
	for _, c := range []struct {
		at   Vec
		want float64
	}{{Vec{1000, 0, 530}, 10}, {Vec{1000, 0, 519}, -1}, {Vec{1000, 0, 430}, 70 - Standing.High}, {Vec{1076, 0, 500}, 26 - Standing.Wide}, {Vec{1000, 130, 510}, 30 - Standing.Wide}} {
		if got := b.Gap(c.at, Standing); math.Abs(got-c.want) > 0.01 {
			t.Errorf("gap at %v: %.3f, want %.3f", c.at, got, c.want)
		}
	}
}

func TestADamagedShapeFileIsNoShape(t *testing.T) {
	good := testkit.PHY([]testkit.Box{{Min: [3]float64{0, 0, 0}, Max: [3]float64{10, 10, 10}}, {Min: [3]float64{20, 0, 0}, Max: [3]float64{30, 10, 10}}})
	if got := safeShape(good, newBudget()); len(got) != 2 || len(got[0].points) != 8 || len(got[0].faces) != 12 {
		t.Fatalf("the whole file: %d pieces", len(got))
	}
	for cut := range len(good) {
		safeShape(good[:cut], newBudget())
	}
	for at := 0; at+4 <= len(good); at += 4 {
		for _, v := range []uint32{0, 1, 28, 0x7fffffff, 0x80000000, 0xffffffff, uint32(len(good))} {
			bad := bytes.Clone(good)
			binary.LittleEndian.PutUint32(bad[at:], v)
			for _, p := range safeShape(bad, newBudget()) {
				p.brush(placement{}, newBudget())
			}
		}
	}
}
