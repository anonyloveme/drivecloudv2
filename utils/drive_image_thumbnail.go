package utils

import (
	"errors"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/image/draw"
)

// Thumbnail only for an authenticated Google import whose source descriptor is
// already pinned by the guarded uploader. Do not run ffmpeg or open archive
// contents here. A malformed/oversized image does not fail the original upload.
const (
	driveThumbMaxBytes  = int64(32 << 20)
	driveThumbMaxPixels = int64(32_000_000)
	driveThumbMaxSide   = 8192
)

func CreateDriveImageThumbnail(source io.ReaderAt, size int64, mimeType string) (*string, error) {
	if !strings.HasPrefix(strings.ToLower(mimeType), "image/") || size <= 0 || size > driveThumbMaxBytes || ThumbsDir == "" {
		return nil, nil
	}
	cfg, _, err := image.DecodeConfig(io.NewSectionReader(source, 0, size))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > driveThumbMaxSide || cfg.Height > driveThumbMaxSide || int64(cfg.Width)*int64(cfg.Height) > driveThumbMaxPixels {
		return nil, errors.New("drive image dimensions exceed thumbnail budget")
	}
	img, _, err := image.Decode(io.NewSectionReader(source, 0, size))
	if err != nil {
		return nil, err
	}
	bounds := img.Bounds()
	if bounds.Dx() != cfg.Width || bounds.Dy() != cfg.Height {
		return nil, errors.New("drive image dimensions changed")
	}
	// Retain V1's 320px width and JPEG quality 85; clamp a rounded
	// zero-height result for very wide images.
	w, h := cfg.Width, cfg.Height
	if w > 320 {
		h = max(1, h*320/w)
		w = 320
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(dst, dst.Bounds(), img, bounds, draw.Src, nil)
	name := filepath.Join(ThumbsDir, strings.ReplaceAll(uuid.NewString(), "-", "")+".jpg")
	out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		_ = out.Close()
		if !success {
			_ = os.Remove(name)
		}
	}()
	if err = jpeg.Encode(out, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	if err = out.Close(); err != nil {
		return nil, err
	}
	success = true
	return &name, nil
}
