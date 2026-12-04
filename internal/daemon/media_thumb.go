package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	_ "image/gif" // screenshots come as PNG, JPEG, GIF or WebP
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"agentbox/internal/state"
)

// The Media views' cards show a thumbnail, not the item's file: a 1920x1080
// screenshot is a few hundred KB to read through the app's media protocol and
// decode, forty at a time, where its thumbnail is a 480px JPEG of 15-30 KB;
// and a recording's card showed a frame the renderer drew by opening the
// video itself, one player per card, where its thumbnail is that frame made
// once by ffmpeg. GET /v1/media/{id}/thumb makes it the first time it's
// asked for and keeps it beside the item's file, as .thumb.jpg in the item's
// own directory, so it moves and goes with the item. An item it can't make
// one for (no ffmpeg for a recording, a kind with no picture, a file it can't
// decode) is 404, and the card falls back to the file as before.

// mediaThumbWidth is a thumbnail's width: a card is at most about 460 CSS
// pixels wide, and the cards are drawn at 1x on most screens the app is on.
const mediaThumbWidth = 480

// mediaThumbMaxPixels is the largest picture a thumbnail is made of: past
// that, decoding it would take more memory than it's worth.
const mediaThumbMaxPixels = 64 << 20

// mediaThumbName is a thumbnail's file in its item's directory.
const mediaThumbName = ".thumb.jpg"

// thumbGate bounds how many thumbnails are made at once: a gallery asks for
// forty when it opens, and the daemon's machine is shared with the agents.
var thumbGate = make(chan struct{}, max(1, runtime.NumCPU()/2))

// errNoThumb is an item with no thumbnail to make.
var errNoThumb = fmt.Errorf("no thumbnail: %w", state.ErrNotFound)

func (s *Server) mediaThumb(w http.ResponseWriter, r *http.Request) error {
	item, err := s.store.MediaItem(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if item.Kind != "screenshot" && item.Kind != "recording" {
		return errNoThumb
	}
	file := s.manager(nil).MediaPath(item)
	if file == "" {
		return errNoThumb
	}
	// The item's own directory, which goes with it: never anywhere else.
	dir := filepath.Dir(file)
	if filepath.Base(dir) != item.ID {
		return errNoThumb
	}
	thumb := filepath.Join(dir, mediaThumbName)
	data, err := os.ReadFile(thumb)
	if errors.Is(err, os.ErrNotExist) {
		data, err = makeMediaThumb(r.Context(), item, file, thumb)
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	_, err = w.Write(data)
	return err
}

// makeMediaThumb makes an item's thumbnail and keeps it at thumb.
func makeMediaThumb(ctx context.Context, item state.Media, file, thumb string) ([]byte, error) {
	select {
	case thumbGate <- struct{}{}:
		defer func() { <-thumbGate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Made while this one waited for the gate.
	if data, err := os.ReadFile(thumb); err == nil {
		return data, nil
	}
	var data []byte
	var err error
	if item.Kind == "recording" {
		data, err = videoThumb(ctx, file)
	} else {
		data, err = imageThumb(file)
	}
	if err != nil {
		return nil, err
	}
	// Written whole or not at all, so a reader never gets half of one. One
	// that can't be kept is still answered.
	tmp := thumb + ".tmp" + strconv.Itoa(os.Getpid())
	if os.WriteFile(tmp, data, 0o644) == nil {
		if os.Rename(tmp, thumb) != nil {
			_ = os.Remove(tmp)
		}
	}
	return data, nil
}

// imageThumb scales a picture down to mediaThumbWidth wide, as a JPEG.
func imageThumb(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(file), state.ErrNotFound)
	}
	defer func() { _ = f.Close() }()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > mediaThumbMaxPixels {
		return nil, errNoThumb
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, errNoThumb
	}
	w, h := cfg.Width, cfg.Height
	if w > mediaThumbWidth {
		w, h = mediaThumbWidth, max(1, cfg.Height*mediaThumbWidth/cfg.Width)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	// ApproxBiLinear is a tenth of CatmullRom's time on a 1920x1080 screenshot
	// and, at a quarter of its width, reads the same on a card.
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// videoThumb is a recording's frame at 0.5 s (its first is often still
// black), scaled to mediaThumbWidth wide, by ffmpeg. Without ffmpeg there is
// none, and the renderer draws its own as it did before.
func videoThumb(ctx context.Context, file string) ([]byte, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errNoThumb
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// -ss before -i seeks by the index instead of decoding up to it; a
	// recording shorter than that gets its last frame from the second try.
	for _, at := range []string{"0.5", "0"} {
		cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-ss", at, "-i", file,
			"-frames:v", "1", "-vf", fmt.Sprintf("scale='min(%d,iw)':-2", mediaThumbWidth), "-q:v", "5", "-f", "mjpeg", "pipe:1")
		out, err := cmd.Output()
		if err == nil && len(out) > 0 {
			return out, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, errNoThumb
}
