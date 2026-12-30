package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"surflauncher/internal/catalog"
)

func main() {
	log.SetFlags(0)
	names := flag.String("names", "", "ordered list of map names")
	raw := flag.String("raw", "", "folder of original screenshots")
	sheets := flag.Bool("sheets", false, "rebuild the picture sheets too")
	web := flag.String("web", "web/pictures", "where the sheets go")
	out := flag.String("out", "internal/catalog/pictures.json", "fingerprint file to write")
	flag.Parse()

	var list [][]string
	b, err := os.ReadFile(*names)
	check(err)
	check(json.Unmarshal(b, &list))
	prints := make([]catalog.PicturePrint, len(list))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i := range list {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			// ffmpeg reads them because some ".jpg" files in the source are really PNG or WebP.
			png, err := exec.Command("ffmpeg", "-loglevel", "error", "-i", filepath.Join(*raw, fmt.Sprintf("%04d.jpg", i)), "-vf", fit(440, 248), "-frames:v", "1", "-f", "image2pipe", "-c:v", "png", "-").Output()
			check(err)
			img, _, err := image.Decode(bytes.NewReader(png))
			check(err)
			prints[i] = catalog.PicturePrint{Name: list[i][0], Print: catalog.Print(img, img.Bounds())}
		})
	}
	wg.Wait()
	lines := make([]string, len(prints))
	for i, p := range prints {
		j, err := json.Marshal(p)
		check(err)
		lines[i] = string(j)
	}
	check(os.WriteFile(*out, []byte("[\n"+strings.Join(lines, ",\n")+"\n]\n"), 0o644))
	if *sheets {
		pack(*raw, len(list), 20, 4, 440, 248, filepath.Join(*web, "small"), ".jpg", "-q:v", "6")
		pack(*raw, len(list), 10, 1, 1280, 430, filepath.Join(*web, "wide"), ".webp", "-quality", "62")
	}
	fmt.Println(len(prints), "pictures")
}

func fit(w, h int) string {
	return fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d,setsar=1", w, h, w, h)
}

// pack places each picture at an explicit position. ffmpeg's tile filter shifted pictures into the wrong slots; don't use it.
func pack(raw string, total, per, cols, w, h int, dir, ext string, quality ...string) {
	check(os.MkdirAll(dir, 0o755))
	for s := 0; s*per < total; s++ {
		var args, filters, places []string
		args = append(args, "-loglevel", "error", "-y")
		rows := per / cols
		args = append(args, "-f", "lavfi", "-i", fmt.Sprintf("color=black:s=%dx%d", w*cols, h*rows))
		last := "0:v"
		for k := 0; k < per && s*per+k < total; k++ {
			args = append(args, "-i", filepath.Join(raw, fmt.Sprintf("%04d.jpg", s*per+k)))
			filters = append(filters, fmt.Sprintf("[%d:v]%s[p%d]", k+1, fit(w, h), k))
			places = append(places, fmt.Sprintf("[%s][p%d]overlay=%d:%d[o%d]", last, k, k%cols*w, k/cols*h, k))
			last = fmt.Sprintf("o%d", k)
		}
		args = append(args, "-filter_complex", strings.Join(append(filters, places...), ";"), "-map", "["+last+"]", "-frames:v", "1")
		args = append(append(args, quality...), filepath.Join(dir, fmt.Sprintf("%02d%s", s+1, ext)))
		if o, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			log.Fatalf("sheet %d: %v\n%s", s+1, err, o)
		}
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
