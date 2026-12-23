package site

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image/png"
	"maps"
	"slices"
)

// ImageKinds are the pictures an owner can replace: the logo at the top of every
// page, and the small square one for the narrow menu and the browser tab.
var ImageKinds = []string{"logo", "icon"}

const (
	MaxImageBytes = 1 << 20
	maxImageSide  = 1024
)

type Image struct {
	Data    []byte
	Version string // changes with the picture, so browsers can keep it for good
}

// cleanImage draws the picture again from its pixels. Whatever else the file
// held, such as metadata or appended content, does not survive that. Only PNG is
// read: the settings page turns other formats, SVG included, into one first.
func cleanImage(data []byte) ([]byte, error) {
	if len(data) > MaxImageBytes {
		return nil, settingsError("the picture is too large")
	}
	// The size is checked before any pixels are unpacked.
	c, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, settingsError("the picture must be a PNG file")
	}
	if c.Width < 1 || c.Height < 1 || c.Width > maxImageSide || c.Height > maxImageSide {
		return nil, settingsError("the picture can be at most 1024 pixels wide and high")
	}
	picture, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, settingsError("the picture is damaged")
	}
	var out bytes.Buffer
	if err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, picture); err != nil {
		return nil, err
	}
	if out.Len() > MaxImageBytes {
		return nil, settingsError("the picture is too detailed; use a simpler or smaller one")
	}
	return out.Bytes(), nil
}

func newImage(data []byte) Image {
	sum := sha256.Sum256(data)
	return Image{data, hex.EncodeToString(sum[:8])}
}

func (s *Service) loadImages(ctx context.Context) error {
	stored, err := s.store.SiteImages(ctx)
	if err != nil {
		return err
	}
	images := map[string]Image{}
	for kind, data := range stored {
		images[kind] = newImage(data)
	}
	s.images.Store(&images)
	return nil
}

// Image returns the owner's own picture, if there is one.
func (s *Service) Image(kind string) (Image, bool) {
	v, ok := (*s.images.Load())[kind]
	return v, ok
}

// SaveImage checks, stores and shows a new picture. Empty data brings the
// HiveOps one back.
func (s *Service) SaveImage(ctx context.Context, actor, kind string, data []byte) error {
	if !slices.Contains(ImageKinds, kind) {
		return settingsError("there is no such picture")
	}
	if len(data) > 0 {
		var err error
		if data, err = cleanImage(data); err != nil {
			return err
		}
	}
	s.saving.Lock()
	defer s.saving.Unlock()
	if err := s.store.SaveSiteImage(ctx, actor, kind, data); err != nil {
		return err
	}
	images := maps.Clone(*s.images.Load())
	delete(images, kind)
	if len(data) > 0 {
		images[kind] = newImage(data)
	}
	s.images.Store(&images)
	return nil
}
