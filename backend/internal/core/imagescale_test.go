package core

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 128, 255})
		}
	}
	return img
}

func TestDownscaleImage(t *testing.T) {
	t.Parallel()
	var pb, jb bytes.Buffer
	png.Encode(&pb, gradient(400, 200))
	jpeg.Encode(&jb, gradient(200, 500), nil)

	out, w, h, ok := DownscaleImage(pb.Bytes(), "image/png", 100)
	if !ok || w != 100 || h != 50 {
		t.Fatalf("png: ok=%v %dx%d", ok, w, h)
	}
	if cfg, f, err := image.DecodeConfig(bytes.NewReader(out)); err != nil || f != "png" || cfg.Width != 100 || cfg.Height != 50 {
		t.Fatalf("png result: %v %s %+v", err, f, cfg)
	}
	out, w, h, ok = DownscaleImage(jb.Bytes(), "image/jpeg", 250)
	if !ok || w != 100 || h != 250 {
		t.Fatalf("jpeg: ok=%v %dx%d", ok, w, h)
	}
	if _, f, err := image.DecodeConfig(bytes.NewReader(out)); err != nil || f != "jpeg" {
		t.Fatalf("jpeg result: %v %s", err, f)
	}
	// untouched: fits, exactly the limit, disabled, other types, garbage
	for name, c := range map[string]struct {
		data []byte
		mime string
		max  int
	}{
		"fits":     {pb.Bytes(), "image/png", 1568},
		"exact":    {pb.Bytes(), "image/png", 400},
		"disabled": {pb.Bytes(), "image/png", 0},
		"gif":      {pb.Bytes(), "image/gif", 100},
		"garbage":  {[]byte("not an image"), "image/png", 100},
	} {
		if _, _, _, ok := DownscaleImage(c.data, c.mime, c.max); ok {
			t.Errorf("%s: should be untouched", name)
		}
	}
}
