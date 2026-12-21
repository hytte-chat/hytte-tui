package media

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"hash/crc32"
	"testing"

	"github.com/blacktop/go-termimg"
)

func pngChunk(b *bytes.Buffer, typ string, data []byte) {
	_ = binary.Write(b, binary.BigEndian, uint32(len(data)))
	b.WriteString(typ)
	b.Write(data)
	c := crc32.NewIEEE()
	c.Write([]byte(typ))
	c.Write(data)
	_ = binary.Write(b, binary.BigEndian, c.Sum32())
}

// M-8 regression (from audit-artefacts/clients/tui/internal/media/bomb_test.go):
// a ~1 MiB PNG declaring 16000x16000 RGBA must be rejected from its header,
// without allocating the ~1 GiB pixel buffer.
func TestDecodeImageRejectsBomb(t *testing.T) {
	const W, H = 16000, 16000
	var png bytes.Buffer
	png.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], W)
	binary.BigEndian.PutUint32(ihdr[4:], H)
	ihdr[8], ihdr[9] = 8, 6
	pngChunk(&png, "IHDR", ihdr)
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, 9)
	row := make([]byte, 1+W*4)
	for i := 0; i < 64; i++ { // header check must fire before IDAT is read
		_, _ = zw.Write(row)
	}
	_ = zw.Close()
	pngChunk(&png, "IDAT", z.Bytes())
	pngChunk(&png, "IEND", nil)

	SetProtocolForTest(termimg.Halfblocks)
	if _, err := DecodeImage(png.Bytes(), "image/png", "a.png", 58, 16); err == nil {
		t.Fatal("DecodeImage accepted a 16000x16000 image")
	}
	big := make([]byte, MaxInlineImageBytes+1)
	copy(big, png.Bytes())
	if _, err := DecodeImage(big, "image/png", "a.png", 58, 16); err == nil {
		t.Fatal("DecodeImage accepted oversized input")
	}
}

// A GIF with many large frames must be rejected before gif.DecodeAll.
func TestGIFFrameBudget(t *testing.T) {
	var g bytes.Buffer
	g.WriteString("GIF89a")
	_ = binary.Write(&g, binary.LittleEndian, uint16(2000))
	_ = binary.Write(&g, binary.LittleEndian, uint16(2000))
	g.Write([]byte{0, 0, 0}) // no global color table
	for i := 0; i < 20; i++ {
		g.WriteByte(0x2c)
		_ = binary.Write(&g, binary.LittleEndian, [4]uint16{0, 0, 2000, 2000})
		g.WriteByte(0)                 // no local color table
		g.Write([]byte{2, 1, 0x44, 0}) // tiny LZW body
	}
	g.WriteByte(0x3b)
	if _, _, err := gifFrameBudget(g.Bytes()); err != errImageTooLarge {
		t.Fatalf("gifFrameBudget err = %v, want errImageTooLarge", err)
	}
	SetProtocolForTest(termimg.Halfblocks)
	if _, err := DecodeImage(g.Bytes(), "image/gif", "x.gif", 30, 10); err == nil {
		t.Fatal("DecodeImage accepted GIF over frame budget")
	}
}

func TestSafeMediaKindAndSniff(t *testing.T) {
	for _, tc := range []struct{ mime, name, want string }{
		{"image/png", "a.png", KindImage},
		{"", "clip.webm", KindVideo},
		{"audio/ogg; codecs=opus", "v.opus", KindAudio},
		{"image/png", "", KindImage},
		{"text/html", "a.html", ""},
		{"image/svg+xml", "a.svg", ""},
		{"image/png", "x.desktop", ""},
		{"video/mp4", "a.png", ""},
		{"", "run.sh", ""},
		{"", "", ""},
	} {
		if got := SafeMediaKind(tc.mime, tc.name); got != tc.want {
			t.Errorf("SafeMediaKind(%q,%q) = %q, want %q", tc.mime, tc.name, got, tc.want)
		}
	}
	for _, tc := range []struct {
		data      string
		kind, ext string
	}{
		{"\x89PNG\r\n\x1a\nxxxx", KindImage, ".png"},
		{"GIF89a....", KindImage, ".gif"},
		{"RIFF\x00\x00\x00\x00WEBPVP8 ", KindImage, ".webp"},
		{"\x00\x00\x00\x18ftypisom", KindVideo, ".mp4"},
		{"\x1a\x45\xdf\xa3\x01\x00\x00\x00\x42\x82\x84webm", KindVideo, ".webm"},
		{"OggS\x00\x02", KindAudio, ".ogg"},
		{"ID3\x04", KindAudio, ".mp3"},
		{"<html><script>", "", ""},
		{"<svg xmlns=", "", ""},
		{"PK\x03\x04", "", ""},
		{"#!/bin/sh\n", "", ""},
		{"[Desktop Entry]\nExec=sh", "", ""},
		{"#EXTM3U\n", "", ""},
	} {
		if k, e := SniffMedia([]byte(tc.data)); k != tc.kind || e != tc.ext {
			t.Errorf("SniffMedia(%q) = %q,%q want %q,%q", tc.data, k, e, tc.kind, tc.ext)
		}
	}
}

// Non-video bytes (e.g. an HLS playlist named .mp4) never reach ffmpeg.
func TestExtractVideoThumbRejectsNonVideo(t *testing.T) {
	SetProtocolForTest(termimg.Halfblocks)
	_, err := ExtractVideoThumb(context.Background(), []byte("#EXTM3U\n#EXTINF:1,\nhttp://attacker.example/x\n"), 30, 10)
	if err == nil || err == ErrNoFFmpeg {
		t.Fatalf("ExtractVideoThumb err = %v, want container rejection", err)
	}
}

func TestTempVaultNoDotfiles(t *testing.T) {
	v := NewTempVault()
	defer v.Cleanup()
	for _, n := range []string{".bashrc", "../../x", "..", ""} {
		p, err := v.Write(n, []byte("x"))
		if err != nil {
			t.Fatal(err)
		}
		if base := p[len(v.dir)+1:]; base == "" || bytes.ContainsAny([]byte(base), "/") {
			t.Fatalf("Write(%q) -> %q escaped vault", n, p)
		}
	}
}
