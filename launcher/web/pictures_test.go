package web

import (
	"fmt"
	"image"
	_ "image/jpeg"
	"io/fs"
	"os"
	"sync"
	"testing"

	"surflauncher/internal/catalog"
)

func TestPicturesAreInTheRightSlots(t *testing.T) {
	prints, err := catalog.PicturePrints()
	if err != nil || len(prints) == 0 {
		t.Fatal("no fingerprints", err)
	}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range prints {
		if m, ok := cat.ByName(p.Name); !ok || m.Picture != i {
			t.Errorf("%s should use picture %d, catalog says %d", p.Name, i, m.Picture)
		}
	}
	var wg sync.WaitGroup
	for s := 0; s*20 < len(prints); s++ {
		wg.Go(func() {
			f, err := os.Open(fmt.Sprintf("pictures/small/%02d.jpg", s+1))
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			img, _, err := image.Decode(f)
			if err != nil {
				t.Error(err)
				return
			}
			for k := 0; k < 20 && s*20+k < len(prints); k++ {
				p := prints[s*20+k]
				x, y := k%4*440, k/4*248
				diff := 0
				for i, v := range catalog.Print(img, image.Rect(x, y, x+440, y+248)) {
					diff += max(v-p.Print[i], p.Print[i]-v)
				}
				if avg := float64(diff) / 36; avg > 6 {
					t.Errorf("%s: sheet %d slot %d shows a different picture (difference %.1f)", p.Name, s+1, k, avg)
				}
			}
		})
	}
	wg.Wait()
}

func TestWideSheetsExist(t *testing.T) {
	prints, _ := catalog.PicturePrints()
	got, _ := fs.Glob(os.DirFS("pictures/wide"), "*.webp")
	if want := (len(prints) + 9) / 10; len(got) != want {
		t.Errorf("got %d wide sheets, want %d", len(got), want)
	}
}
