package core

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Uploaded images are downscaled so big screenshots do not burn context tokens.

const (
	// ImageMaxSideKey is the node setting holding the longest side (px) an uploaded png/jpeg may keep.
	ImageMaxSideKey = "image_max_side"
	// DefaultImageMaxSide is the limit when the setting is unset; 0 in the setting disables downscaling.
	DefaultImageMaxSide = 1568
)

// ImageMaxSide is the configured longest side; 0 means "never downscale".
func (m *Manager) ImageMaxSide(ctx context.Context) int {
	if v, err := m.DB.GetSetting(ctx, ImageMaxSideKey); err == nil && strings.TrimSpace(v) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			return n
		}
	}
	return DefaultImageMaxSide
}

// StoreUpload stores an uploaded file as an attachment; png and jpeg images whose longest side exceeds the limit
// are downscaled first (aspect and format kept). The row records the original and the stored size.
func (m *Manager) StoreUpload(ctx context.Context, mimeType string, data []byte) (string, error) {
	info := store.AttachmentInfo{OrigSize: int64(len(data))}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		info.OrigWidth, info.OrigHeight = cfg.Width, cfg.Height
		info.Width, info.Height = cfg.Width, cfg.Height
	}
	if max := m.ImageMaxSide(ctx); max > 0 {
		if out, w, h, ok := DownscaleImage(data, mimeType, max); ok {
			data, info.Width, info.Height = out, w, h
		}
	}
	return m.DB.PutAttachmentInfo(ctx, mimeType, data, info)
}

// DownscaleImage shrinks a png or jpeg whose longest side exceeds maxSide to fit it, keeping aspect and format.
// ok is false (data untouched) for other types, undecodable data, images that already fit, and results that are
// not smaller than the input.
func DownscaleImage(data []byte, mimeType string, maxSide int) (out []byte, w, h int, ok bool) {
	mt, _, _ := mime.ParseMediaType(mimeType)
	if maxSide <= 0 || (mt != "image/png" && mt != "image/jpeg") {
		return nil, 0, 0, false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") || (cfg.Width <= maxSide && cfg.Height <= maxSide) {
		return nil, 0, 0, false
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, false
	}
	w, h = cfg.Width, cfg.Height
	if w >= h {
		h = max(1, h*maxSide/w)
		w = maxSide
	} else {
		w = max(1, w*maxSide/h)
		h = maxSide
	}
	dst := resizeArea(src, w, h)
	var buf bytes.Buffer
	if format == "png" {
		err = png.Encode(&buf, dst)
	} else {
		err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85})
	}
	if err != nil || buf.Len() >= len(data) {
		return nil, 0, 0, false
	}
	return buf.Bytes(), w, h, true
}

// resizeArea scales by averaging the source pixels under each destination pixel (premultiplied alpha).
func resizeArea(src image.Image, w, h int) *image.NRGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := y*sh/h, (y+1)*sh/h
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < w; x++ {
			x0, x1 := x*sw/w, (x+1)*sw/w
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, b, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					pr, pg, pb, pa := src.At(sb.Min.X+sx, sb.Min.Y+sy).RGBA()
					r, g, b, a, n = r+uint64(pr), g+uint64(pg), b+uint64(pb), a+uint64(pa), n+1
				}
			}
			dst.SetNRGBA(x, y, color.NRGBAModel.Convert(color.RGBA64{uint16(r / n), uint16(g / n), uint16(b / n), uint16(a / n)}).(color.NRGBA))
		}
	}
	return dst
}
