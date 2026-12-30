package catalog

import (
	_ "embed"
	"encoding/json"
	"image"
)

//go:embed pictures.json
var pictureList []byte

// PicturePrint is a very small copy (4x3 average colours) of a map's original screenshot.
// The test compares it with what is in the sheets, so a picture in the wrong slot fails the build.
type PicturePrint struct {
	Name  string `json:"name"`
	Print []int  `json:"print"`
}

func PicturePrints() (p []PicturePrint, err error) { return p, json.Unmarshal(pictureList, &p) }

func Print(img image.Image, r image.Rectangle) []int {
	out := make([]int, 0, 36)
	for gy := range 3 {
		for gx := range 4 {
			var sum [3]int
			n := 0
			for y := r.Min.Y + gy*r.Dy()/3; y < r.Min.Y+(gy+1)*r.Dy()/3; y += 4 {
				for x := r.Min.X + gx*r.Dx()/4; x < r.Min.X+(gx+1)*r.Dx()/4; x += 4 {
					cr, cg, cb, _ := img.At(x, y).RGBA()
					sum[0], sum[1], sum[2], n = sum[0]+int(cr>>8), sum[1]+int(cg>>8), sum[2]+int(cb>>8), n+1
				}
			}
			out = append(out, sum[0]/n, sum[1]/n, sum[2]/n)
		}
	}
	return out
}
