package lzma

import (
	"bytes"
	"encoding/base64"
	"math/rand/v2"
	"strings"
	"testing"

	"surflauncher/internal/testkit"
)

// Made with xz 5 (python3: lzma, FORMAT_ALONE) from the text below, with Valve's header put in front. It has matches of every kind.
const packed = "TFpNQTYcAABWAAAAXQAAAQAAOZ1KjKC7nwGRQEkiOGNcnkoRYwfxOfqi5PcmB9AW+c487FUXjTJZjGFkJMlu53lgXG0+yd6LJisHoV5AWFU7iEPBygqX537QC9VD3pInG///4Ci+YA=="

func TestUnpacksWhatAnotherProgramPacked(t *testing.T) {
	b, err := base64.StdEncoding.DecodeString(packed)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("surf_kitsune surf_kitsune2 abcabcabcabc ", 40) + strings.Repeat("\x00", 5000) + "surf_mesa" + strings.Repeat("xy", 300) + "surf_kitsune2"
	got, err := Unpack(append(b, "more"...), 1<<20)
	if err != nil || string(got) != want {
		t.Errorf("%d bytes, %v", len(got), err)
	}
	if _, err := Unpack(b, 100); err == nil {
		t.Error("more than the limit was unpacked")
	}
	for i := range len(b) {
		Unpack(b[:i], 1<<20)
		x := bytes.Clone(b)
		x[i] ^= 0x55
		Unpack(x, 1<<20)
	}
}

func TestUnpacksWhatTestkitPacks(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{0, 1, 100, 70000} {
		want := make([]byte, n)
		for i := range want {
			want[i] = byte(r.IntN(1 + i%256))
		}
		if got, err := Unpack(testkit.LZMA(want), n); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%d bytes: %v", n, err)
		}
	}
}
