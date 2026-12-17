package media

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/blacktop/go-termimg"
)

func synthPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 0x88, G: 0xC0, B: 0xD0, A: 0xFF})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func synthGIF(t *testing.T) []byte {
	t.Helper()
	pal := color.Palette{
		color.RGBA{R: 0x2E, G: 0x34, B: 0x40, A: 0xFF},
		color.RGBA{R: 0xBF, G: 0x61, B: 0x6A, A: 0xFF},
		color.RGBA{R: 0xA3, G: 0xBE, B: 0x8C, A: 0xFF},
	}
	f1 := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
	f2 := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
	for i := range f1.Pix {
		f1.Pix[i] = 1
		f2.Pix[i] = 2
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{
		Image: []*image.Paletted{f1, f2},
		Delay: []int{10, 10},
	}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeKittySixelITerm2AndHalfblocks(t *testing.T) {
	pngData := synthPNG(t, 64, 32)
	gifData := synthGIF(t)

	// Kitty Graphics Protocol with U+10EEEE Unicode placeholders.
	SetProtocolForTest(termimg.Kitty)
	kp, err := DecodeImage(pngData, "image/png", "frost.png", 30, 12)
	if err != nil {
		t.Fatalf("Kitty PNG: %v", err)
	}
	if !strings.Contains(kp.UploadSeq, "\x1b_Gf=100") || !strings.Contains(kp.UploadSeq, "a=p,U=1") {
		t.Fatalf("expected Kitty PNG transmit + U=1 virtual placement, got %q", kp.UploadSeq)
	}
	if !strings.Contains(kp.FrameAt(0), termimg.PLACEHOLDER_CHAR) {
		t.Fatalf("expected U+10EEEE Unicode placeholders in Kitty frame")
	}
	kg, err := DecodeImage(gifData, "image/gif", "anim.gif", 24, 10)
	if err != nil || !kg.Animated || len(kg.Frames) != 2 {
		t.Fatalf("expected 2-frame Kitty animated GIF, got err=%v frames=%d", err, len(kg.Frames))
	}

	// Sixel Protocol.
	SetProtocolForTest(termimg.Sixel)
	sp, err := DecodeImage(pngData, "image/png", "frost.png", 30, 12)
	if err != nil {
		t.Fatalf("Sixel PNG: %v", err)
	}
	if !strings.Contains(sp.FrameAt(0), "\x1bPq") {
		t.Fatalf("expected Sixel DCS header")
	}

	// iTerm2 Protocol.
	SetProtocolForTest(termimg.ITerm2)
	ip, err := DecodeImage(pngData, "image/png", "frost.png", 30, 12)
	if err != nil {
		t.Fatalf("iTerm2 PNG: %v", err)
	}
	if !strings.Contains(ip.FrameAt(0), "1337;") {
		t.Fatalf("expected iTerm2 OSC 1337 sequence")
	}

	// Halfblocks Fallback.
	SetProtocolForTest(termimg.Halfblocks)
	hp, err := DecodeImage(pngData, "image/png", "frost.png", 30, 12)
	if err != nil {
		t.Fatalf("Halfblocks PNG: %v", err)
	}
	if hp.FrameAt(0) == "" {
		t.Fatalf("expected non-empty halfblocks output")
	}
}

func TestMediaTypeDetectionAndTempVault(t *testing.T) {
	if !IsImage("image/webp", "pic.bin") || !IsImage("", "photo.JPG") {
		t.Fatal("expected image detection to succeed")
	}
	if !IsGIF("image/gif", "x") || !IsGIF("", "cat.GIF") {
		t.Fatal("expected GIF detection to succeed")
	}
	if !IsVideo("video/mp4", "x") || !IsVideo("", "clip.webm") {
		t.Fatal("expected video detection to succeed")
	}
	if !IsAudio("audio/ogg", "x") || !IsAudio("", "voice.opus") {
		t.Fatal("expected audio detection to succeed")
	}

	vault := NewTempVault()
	p, err := vault.Write("../evil/clip.mp4", []byte("fakevideo"))
	if err != nil {
		t.Fatalf("TempVault.Write: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("expected temp file to exist: %v", err)
	}
	vault.Cleanup()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("expected TempVault.Cleanup to remove temp file")
	}
}
