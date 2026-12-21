package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
)

// Media kinds returned by SafeMediaKind and SniffMedia.
const (
	KindImage = "image"
	KindVideo = "video"
	KindAudio = "audio"
)

// Only these extensions/MIME types are ever treated as viewable/playable
// media for attachments received from other users. Anything else (HTML,
// SVG, JAR, .desktop, scripts, executables, playlists…) is save-only.
var (
	safeExtKind = map[string]string{
		".png": KindImage, ".jpg": KindImage, ".jpeg": KindImage, ".gif": KindImage, ".webp": KindImage,
		".mp4": KindVideo, ".m4v": KindVideo, ".webm": KindVideo, ".mkv": KindVideo, ".mov": KindVideo,
		".mp3": KindAudio, ".ogg": KindAudio, ".oga": KindAudio, ".opus": KindAudio, ".wav": KindAudio,
		".flac": KindAudio, ".m4a": KindAudio,
	}
	safeMIMEKind = map[string]string{
		"image/png": KindImage, "image/jpeg": KindImage, "image/gif": KindImage, "image/webp": KindImage,
		"video/mp4": KindVideo, "video/webm": KindVideo, "video/x-matroska": KindVideo, "video/quicktime": KindVideo,
		"audio/mpeg": KindAudio, "audio/mp3": KindAudio, "audio/ogg": KindAudio, "audio/opus": KindAudio,
		"audio/wav": KindAudio, "audio/x-wav": KindAudio, "audio/wave": KindAudio, "audio/flac": KindAudio,
		"audio/x-flac": KindAudio, "audio/mp4": KindAudio, "audio/x-m4a": KindAudio,
	}
)

// SafeMediaKind classifies an attachment by its sender-supplied MIME type and
// filename. It returns "" unless both are consistent with one allowlisted
// media kind: a present-but-unknown extension or MIME type disqualifies it.
// This only drives UI hints; playback is gated on SniffMedia of the bytes.
func SafeMediaKind(mimeType, name string) string {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	kind := ""
	if ext != "" {
		if kind = safeExtKind[ext]; kind == "" {
			return ""
		}
	}
	if m != "" && m != "application/octet-stream" {
		mk := safeMIMEKind[m]
		if mk == "" || (kind != "" && mk != kind) {
			return ""
		}
		kind = mk
	}
	return kind
}

// SniffMedia identifies decrypted attachment bytes by their magic numbers and
// returns the media kind and a canonical file extension. It returns ("", "")
// for anything that is not an allowlisted image, video or audio container.
func SniffMedia(data []byte) (kind, ext string) {
	has := func(off int, sig string) bool {
		return len(data) >= off+len(sig) && string(data[off:off+len(sig)]) == sig
	}
	switch {
	case has(0, "\x89PNG\r\n\x1a\n"):
		return KindImage, ".png"
	case has(0, "\xff\xd8\xff"):
		return KindImage, ".jpg"
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return KindImage, ".gif"
	case has(0, "RIFF") && has(8, "WEBP"):
		return KindImage, ".webp"
	case has(0, "RIFF") && has(8, "WAVE"):
		return KindAudio, ".wav"
	case has(4, "ftyp"):
		switch {
		case has(8, "qt  "):
			return KindVideo, ".mov"
		case has(8, "M4A "), has(8, "M4B "):
			return KindAudio, ".m4a"
		}
		return KindVideo, ".mp4"
	case has(0, "\x1a\x45\xdf\xa3"):
		head := data[:min(len(data), 64)]
		if bytes.Contains(head, []byte("webm")) {
			return KindVideo, ".webm"
		}
		return KindVideo, ".mkv"
	case has(0, "OggS"):
		return KindAudio, ".ogg"
	case has(0, "fLaC"):
		return KindAudio, ".flac"
	case has(0, "ID3"):
		return KindAudio, ".mp3"
	case len(data) >= 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0 && data[1] != 0xff:
		return KindAudio, ".mp3"
	}
	return "", ""
}

// ffmpegDemuxer maps a sniffed video extension to the ffmpeg demuxer we force,
// so attacker-controlled content can never steer ffmpeg into playlist,
// concat or network-capable demuxers.
var ffmpegDemuxer = map[string]string{
	".mp4": "mov", ".mov": "mov", ".webm": "matroska", ".mkv": "matroska",
}

// Image decoding limits applied before any pixel buffer is allocated.
const (
	maxImageSide   = 4096
	maxImagePixels = 16_000_000
	maxGIFSide     = 2048
	maxGIFPixels   = 4_000_000
	// maxGIFFrameArea bounds the sum of all frame areas gif.DecodeAll would
	// allocate (one byte per pixel per frame).
	maxGIFFrameArea = 64_000_000
	maxGIFAllFrames = 500
)

var errImageTooLarge = errors.New("image too large for inline preview")

func checkDims(w, h, side, pixels int) error {
	if w <= 0 || h <= 0 || w > side || h > side || w*h > pixels {
		return errImageTooLarge
	}
	return nil
}

// gifFrameBudget walks a GIF's block structure without decoding pixels and
// returns the number of frames and the summed frame area.
func gifFrameBudget(data []byte) (frames, area int, err error) {
	bad := errors.New("malformed GIF")
	if len(data) < 13 {
		return 0, 0, bad
	}
	p := 13
	if flags := data[10]; flags&0x80 != 0 {
		p += 3 << ((flags & 7) + 1)
	}
	skipSub := func() error {
		for {
			if p >= len(data) {
				return bad
			}
			n := int(data[p])
			p++
			if n == 0 {
				return nil
			}
			p += n
		}
	}
	for p < len(data) {
		switch data[p] {
		case 0x21: // extension
			p += 2
			if err := skipSub(); err != nil {
				return frames, area, err
			}
		case 0x2c: // image descriptor
			if p+10 > len(data) {
				return frames, area, bad
			}
			w := int(binary.LittleEndian.Uint16(data[p+5:]))
			h := int(binary.LittleEndian.Uint16(data[p+7:]))
			flags := data[p+9]
			p += 10
			if flags&0x80 != 0 {
				p += 3 << ((flags & 7) + 1)
			}
			p++ // LZW minimum code size
			if err := skipSub(); err != nil {
				return frames, area, err
			}
			frames++
			area += w * h
			if frames > maxGIFAllFrames || area > maxGIFFrameArea {
				return frames, area, errImageTooLarge
			}
		case 0x3b: // trailer
			return frames, area, nil
		default:
			return frames, area, bad
		}
	}
	return frames, area, nil
}
