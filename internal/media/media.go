// Package media decodes encrypted hytte image/GIF attachments into crisp
// terminal graphics using github.com/blacktop/go-termimg (Kitty Graphics
// Protocol with U+10EEEE Unicode placeholders, Sixel, iTerm2 inline images,
// and automatic Unicode half-block fallback), optionally extracts a first-frame
// thumbnail for videos (via ffmpeg), and launches external media players.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/blacktop/go-termimg"
	_ "golang.org/x/image/webp"
)

const (
	// MaxInlineImageBytes caps automatic inline decoding so huge files don't
	// stall memory or bandwidth.
	MaxInlineImageBytes = 8 << 20
	// MaxVideoThumbBytes caps automatic video thumbnail extraction.
	MaxVideoThumbBytes = 25 << 20
	maxGIFFrames       = 36
	kittyChunkSize     = 3072 // raw bytes per base64 chunk (<= 4096 base64 chars)
)

// ErrNoFFmpeg is returned when ffmpeg is not available on PATH for video thumbnails.
var ErrNoFFmpeg = errors.New("ffmpeg not found")

var (
	gfxMu       sync.RWMutex
	gfxProtocol = termimg.Halfblocks
	gfxDisabled bool
	gfxFontW    = 8
	gfxFontH    = 16
	gfxInTmux   bool
	kittyNextID uint32 = 100
)

// InitGraphics detects (or overrides) the terminal image protocol and cell
// pixel dimensions. Must be called BEFORE Bubble Tea starts so terminal
// feature queries never collide with Bubble Tea's stdin reader.
//
// mode may be "", "auto", "kitty", "sixel", "iterm2", "halfblocks", or "off".
func InitGraphics(mode string) termimg.Protocol {
	m := strings.ToLower(strings.TrimSpace(mode))
	gfxMu.Lock()
	defer gfxMu.Unlock()

	gfxDisabled = false
	gfxInTmux = os.Getenv("TMUX") != ""

	if m == "off" || m == "none" {
		gfxDisabled = true
		gfxProtocol = termimg.Unsupported
		return gfxProtocol
	}

	// Query font dimensions and capabilities once while we still own /dev/tty.
	feats := termimg.QueryTerminalFeatures()
	if feats != nil {
		if feats.FontWidth > 0 {
			gfxFontW = feats.FontWidth
		}
		if feats.FontHeight > 0 {
			gfxFontH = feats.FontHeight
		}
		if feats.IsTmux {
			gfxInTmux = true
		}
	}

	switch m {
	case "kitty":
		gfxProtocol = termimg.Kitty
	case "sixel":
		gfxProtocol = termimg.Sixel
	case "iterm2", "iterm":
		gfxProtocol = termimg.ITerm2
	case "halfblocks", "half", "blocks":
		gfxProtocol = termimg.Halfblocks
	default:
		p := termimg.DetectProtocol()
		if p == termimg.Unsupported || p == termimg.Auto {
			p = termimg.Halfblocks
		}
		gfxProtocol = p
	}
	return gfxProtocol
}

// SetProtocolForTest sets the active graphics protocol without probing /dev/tty.
func SetProtocolForTest(p termimg.Protocol) {
	gfxMu.Lock()
	gfxDisabled = (p == termimg.Unsupported)
	gfxProtocol = p
	gfxFontW = 8
	gfxFontH = 16
	gfxMu.Unlock()
}

// ActiveProtocol returns the currently selected terminal image protocol.
func ActiveProtocol() termimg.Protocol {
	gfxMu.RLock()
	defer gfxMu.RUnlock()
	if gfxDisabled {
		return termimg.Unsupported
	}
	return gfxProtocol
}

// InlineEnabled reports whether inline image rendering is enabled.
func InlineEnabled() bool { return ActiveProtocol() != termimg.Unsupported }

// ProtocolName returns a short human-readable label for the active protocol.
func ProtocolName() string {
	switch ActiveProtocol() {
	case termimg.Kitty:
		return "kitty"
	case termimg.Sixel:
		return "sixel"
	case termimg.ITerm2:
		return "iterm2"
	case termimg.Halfblocks:
		return "halfblocks"
	default:
		return "off"
	}
}

// ClearKittySequence returns the escape sequence that deletes all uploaded
// Kitty graphics images from terminal memory (empty if Kitty isn't active).
func ClearKittySequence() string {
	if ActiveProtocol() != termimg.Kitty {
		return ""
	}
	seq := "\x1b_Ga=d,d=A,q=2\x1b\\"
	gfxMu.RLock()
	tmux := gfxInTmux
	gfxMu.RUnlock()
	if tmux {
		return wrapTmuxPassthrough(seq)
	}
	return seq
}

// Preview holds one or more pre-rendered terminal graphics frames.
// For Kitty Unicode placeholder mode, UploadSeq holds the one-time transmit +
// virtual-placement escape sequences (written once to the TTY), while Frames
// hold lightweight U+10EEEE placeholder grids for Bubble Tea's View().
type Preview struct {
	UploadSeq    string
	Frames       []string
	Delays       []time.Duration
	OrigW        int
	OrigH        int
	Cols         int
	Rows         int
	Protocol     string
	Animated     bool
	IsVideoThumb bool
}

// FrameAt returns the rendered ANSI block for the given global tick index.
func (p *Preview) FrameAt(tick int) string {
	if p == nil || len(p.Frames) == 0 {
		return ""
	}
	if len(p.Frames) == 1 {
		return p.Frames[0]
	}
	return p.Frames[tick%len(p.Frames)]
}

// IsImage reports whether the MIME type or filename extension is a supported
// inline image format (PNG, JPEG, WebP, GIF).
func IsImage(mimeType, name string) bool {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if strings.HasPrefix(m, "image/") && m != "image/svg+xml" {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

// IsGIF reports whether the attachment is a GIF image.
func IsGIF(mimeType, name string) bool {
	return strings.EqualFold(strings.TrimSpace(mimeType), "image/gif") ||
		strings.EqualFold(filepath.Ext(name), ".gif")
}

// IsVideo reports whether the MIME type or filename extension is a video.
func IsVideo(mimeType, name string) bool {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if strings.HasPrefix(m, "video/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".webm", ".mkv", ".mov", ".avi", ".m4v", ".ogv":
		return true
	}
	return false
}

// IsAudio reports whether the MIME type or filename extension is audio.
func IsAudio(mimeType, name string) bool {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if strings.HasPrefix(m, "audio/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp3", ".ogg", ".opus", ".wav", ".flac", ".m4a", ".aac":
		return true
	}
	return false
}

// fitCells computes aspect-ratio-preserving (cols, rows) inside (maxCols, maxRows)
// taking the terminal's actual cell pixel ratio (fontW x fontH) into account.
func fitCells(imgW, imgH, maxCols, maxRows int) (cols, rows int) {
	if imgW <= 0 || imgH <= 0 {
		return min(maxCols, 24), min(maxRows, 10)
	}
	gfxMu.RLock()
	fw, fh := gfxFontW, gfxFontH
	gfxMu.RUnlock()
	if fw <= 0 {
		fw = 8
	}
	if fh <= 0 {
		fh = 16
	}
	maxPixW := float64(maxCols * fw)
	maxPixH := float64(maxRows * fh)
	scale := min(maxPixW/float64(imgW), maxPixH/float64(imgH))
	if scale > 1.0 {
		// Don't upscale tiny icons/stickers past 2x native size.
		scale = min(scale, 2.0)
	}
	cols = max(2, int((float64(imgW)*scale)/float64(fw)+0.5))
	rows = max(2, int((float64(imgH)*scale)/float64(fh)+0.5))
	if cols > maxCols {
		cols = maxCols
	}
	if rows > maxRows {
		rows = maxRows
	}
	return cols, rows
}

// DecodeImage decodes PNG, JPEG, WebP, or (animated) GIF bytes and renders
// crisp terminal graphics using the active protocol (Kitty / Sixel / iTerm2 /
// Halfblocks), bounded to maxCols x maxRows character cells.
func DecodeImage(data []byte, mimeType, name string, maxCols, maxRows int) (*Preview, error) {
	proto := ActiveProtocol()
	if proto == termimg.Unsupported {
		return nil, errors.New("inline images disabled")
	}
	if maxCols < 12 {
		maxCols = 12
	}
	if maxRows < 4 {
		maxRows = 4
	}
	// M-8: bound memory before any pixel buffer is allocated. Header
	// dimensions are checked with DecodeConfig, and GIF frame counts/areas
	// by walking the block structure, so decompression bombs never decode.
	if len(data) > MaxInlineImageBytes {
		return nil, errImageTooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if format == "gif" {
		if err := checkDims(cfg.Width, cfg.Height, maxGIFSide, maxGIFPixels); err != nil {
			return nil, err
		}
		if _, _, err := gifFrameBudget(data); err != nil {
			return nil, err
		}
		if g, err := gif.DecodeAll(bytes.NewReader(data)); err == nil && len(g.Image) > 0 {
			return renderGIF(g, proto, maxCols, maxRows)
		}
	} else if err := checkDims(cfg.Width, cfg.Height, maxImageSide, maxImagePixels); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	cols, rows := fitCells(b.Dx(), b.Dy(), maxCols, maxRows)
	upload, frame, err := encodeFrame(img, proto, cols, rows)
	if err != nil {
		return nil, err
	}
	return &Preview{
		UploadSeq: upload,
		Frames:    []string{frame},
		OrigW:     b.Dx(),
		OrigH:     b.Dy(),
		Cols:      cols,
		Rows:      rows,
		Protocol:  ProtocolName(),
	}, nil
}

func renderGIF(g *gif.GIF, proto termimg.Protocol, maxCols, maxRows int) (*Preview, error) {
	w, h := g.Config.Width, g.Config.Height
	if w <= 0 || h <= 0 {
		b := g.Image[0].Bounds()
		w, h = b.Dx(), b.Dy()
	}
	cols, rows := fitCells(w, h, maxCols, maxRows)
	rect := image.Rect(0, 0, w, h)
	canvas := image.NewRGBA(rect)
	bg := color.RGBA{R: 0x2E, G: 0x34, B: 0x40, A: 0xFF} // Nord Polar0
	draw.Draw(canvas, rect, &image.Uniform{C: bg}, image.Point{}, draw.Src)

	// Sixel & iTerm2 stream full pixel payloads inside View() on every frame,
	// so animate only on Kitty (pre-uploaded U+10EEEE placeholders) and Halfblocks.
	animate := proto == termimg.Kitty || proto == termimg.Halfblocks
	maxFrames := 1
	if animate {
		maxFrames = maxGIFFrames
	}
	step := 1
	if len(g.Image) > maxFrames {
		step = (len(g.Image) + maxFrames - 1) / maxFrames
	}

	var uploads strings.Builder
	var frames []string
	var delays []time.Duration
	var prevCanvas *image.RGBA

	for i, src := range g.Image {
		var disp byte
		if i < len(g.Disposal) {
			disp = g.Disposal[i]
		}
		if disp == gif.DisposalPrevious {
			prevCanvas = image.NewRGBA(rect)
			copy(prevCanvas.Pix, canvas.Pix)
		}
		draw.Draw(canvas, src.Bounds(), src, src.Bounds().Min, draw.Over)

		if i%step == 0 {
			snap := image.NewRGBA(rect)
			copy(snap.Pix, canvas.Pix)
			up, fr, err := encodeFrame(snap, proto, cols, rows)
			if err == nil && fr != "" {
				uploads.WriteString(up)
				frames = append(frames, fr)
				d := 100 * time.Millisecond
				if i < len(g.Delay) && g.Delay[i] > 0 {
					d = time.Duration(g.Delay[i]*10*step) * time.Millisecond
				}
				if d < 60*time.Millisecond {
					d = 60 * time.Millisecond
				}
				delays = append(delays, d)
			}
			if !animate {
				break
			}
		}

		switch disp {
		case gif.DisposalBackground:
			draw.Draw(canvas, src.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			if prevCanvas != nil {
				copy(canvas.Pix, prevCanvas.Pix)
			}
		}
	}
	if len(frames) == 0 {
		up, fr, err := encodeFrame(g.Image[0], proto, cols, rows)
		if err != nil {
			return nil, err
		}
		uploads.WriteString(up)
		frames = []string{fr}
	}
	return &Preview{
		UploadSeq: uploads.String(),
		Frames:    frames,
		Delays:    delays,
		OrigW:     w,
		OrigH:     h,
		Cols:      cols,
		Rows:      rows,
		Protocol:  ProtocolName(),
		Animated:  len(frames) > 1,
	}, nil
}

// encodeFrame encodes a single image frame for proto at cols x rows cells.
func encodeFrame(img image.Image, proto termimg.Protocol, cols, rows int) (uploadSeq, frame string, err error) {
	switch proto {
	case termimg.Kitty:
		return encodeKittyUnicode(img, cols, rows)
	case termimg.Sixel:
		out, err := termimg.New(img).
			Protocol(termimg.Sixel).
			Width(cols).
			Height(rows).
			Scale(termimg.ScaleFit).
			Dither(true).
			Render()
		if err != nil {
			return "", "", err
		}
		// Reserve vertical rows beneath the inline Sixel block so following
		// chat lines don't overwrite the image.
		if rows > 1 {
			out += strings.Repeat("\n", rows-1)
		}
		return "", out, nil
	case termimg.ITerm2:
		out, err := termimg.New(img).
			Protocol(termimg.ITerm2).
			Width(cols).
			Height(rows).
			Scale(termimg.ScaleFit).
			Render()
		if err != nil {
			return "", "", err
		}
		if rows > 1 {
			out += strings.Repeat("\n", rows-1)
		}
		return "", out, nil
	default:
		out, err := termimg.New(img).
			Protocol(termimg.Halfblocks).
			Width(cols).
			Height(rows).
			Scale(termimg.ScaleFit).
			Render()
		if err != nil {
			return "", "", err
		}
		return "", strings.TrimRight(out, "\n"), nil
	}
}

// encodeKittyUnicode encodes img as a PNG transmitted once via Kitty graphics
// protocol with a virtual placement (a=p,U=1) and returns:
//   - uploadSeq: one-time escape sequence to send to TTY stdout
//   - placeholders: lightweight U+10EEEE Unicode grid for Bubble Tea View()
func encodeKittyUnicode(img image.Image, cols, rows int) (uploadSeq, placeholders string, err error) {
	gfxMu.RLock()
	fw, fh := gfxFontW, gfxFontH
	tmux := gfxInTmux
	gfxMu.RUnlock()
	if fw <= 0 {
		fw = 8
	}
	if fh <= 0 {
		fh = 16
	}

	// Downscale only when larger than the target pixel box (keep full native
	// pixel density of the terminal cell area so text/screenshots look sharp!).
	targetW := uint(cols * fw)
	targetH := uint(rows * fh)
	scaled := img
	b := img.Bounds()
	if uint(b.Dx()) > targetW || uint(b.Dy()) > targetH {
		scaled = termimg.FastResize(img, targetW, targetH)
	}

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, scaled); err != nil {
		return "", "", fmt.Errorf("encode kitty png: %w", err)
	}
	imageID := atomic.AddUint32(&kittyNextID, 1)
	if imageID == 0 || imageID > 0xFFFFFF {
		atomic.StoreUint32(&kittyNextID, 100)
		imageID = 100
	}

	var up strings.Builder
	chunks := termimg.ChunkedBase64Encode(pngBuf.Bytes(), kittyChunkSize)
	for i, chunk := range chunks {
		more := 0
		if i < len(chunks)-1 {
			more = 1
		}
		var seq string
		if i == 0 {
			seq = fmt.Sprintf("\x1b_Gf=100,t=d,i=%d,q=2,m=%d;%s\x1b\\", imageID, more, chunk)
		} else {
			seq = fmt.Sprintf("\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
		if tmux {
			seq = wrapTmuxPassthrough(seq)
		}
		up.WriteString(seq)
	}

	place := fmt.Sprintf("\x1b_Ga=p,U=1,i=%d,c=%d,r=%d,q=2\x1b\\", imageID, cols, rows)
	if tmux {
		place = wrapTmuxPassthrough(place)
	}
	up.WriteString(place)

	area := termimg.CreatePlaceholderArea(imageID, uint16(rows), uint16(cols))
	ph := termimg.RenderPlaceholderAreaWithImageID(area, imageID)
	return up.String(), ph, nil
}

func wrapTmuxPassthrough(seq string) string {
	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}

// ExtractVideoThumb extracts the first frame of a decrypted video attachment
// using ffmpeg (if installed on PATH) and renders it using the active protocol.
//
// M-8: the container is identified from the bytes (never the sender's
// filename), ffmpeg is pinned to that demuxer and to local file/pipe
// protocols, probing is bounded, and its output is size-capped.
func ExtractVideoThumb(ctx context.Context, data []byte, maxCols, maxRows int) (*Preview, error) {
	if ActiveProtocol() == termimg.Unsupported {
		return nil, errors.New("inline images disabled")
	}
	if len(data) > MaxVideoThumbBytes {
		return nil, errors.New("video too large for thumbnail")
	}
	kind, ext := SniffMedia(data)
	demuxer := ffmpegDemuxer[ext]
	if kind != KindVideo || demuxer == "" {
		return nil, errors.New("not a supported video container")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, ErrNoFFmpeg
	}
	tmp, err := os.CreateTemp("", "hytte-vthumb-*"+ext)
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}

	tctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, ffmpeg,
		"-nostdin",
		"-hide_banner",
		"-loglevel", "error",
		"-protocol_whitelist", "file,pipe",
		"-probesize", "5M",
		"-analyzeduration", "2M",
		"-f", demuxer,
		"-i", "file:"+tmpPath,
		"-frames:v", "1",
		"-vf", "scale='min(1280,iw)':-2",
		"-f", "image2pipe",
		"-vcodec", "png",
		"pipe:1",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("extracting video thumbnail: %w", err)
	}
	pngBytes, readErr := io.ReadAll(io.LimitReader(stdout, MaxInlineImageBytes+1))
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	switch {
	case readErr != nil:
		return nil, fmt.Errorf("extracting video thumbnail: %w", readErr)
	case waitErr != nil:
		return nil, fmt.Errorf("extracting video thumbnail: %w", waitErr)
	case len(pngBytes) == 0:
		return nil, errors.New("extracting video thumbnail: no frame")
	case len(pngBytes) > MaxInlineImageBytes:
		return nil, errImageTooLarge
	}
	prev, err := DecodeImage(pngBytes, "image/png", "frame.png", maxCols, maxRows)
	if err != nil {
		return nil, err
	}
	prev.IsVideoThumb = true
	return prev, nil
}

// TempVault stores decrypted temporary media files for playback in a private
// 0700 directory that is removed cleanly on TUI exit.
type TempVault struct {
	dir string
}

// NewTempVault creates a TempVault lazily on first Write.
func NewTempVault() *TempVault { return &TempVault{} }

// Write writes decrypted bytes under a sanitized filename with mode 0600.
func (v *TempVault) Write(name string, data []byte) (string, error) {
	if v.dir == "" {
		d, err := os.MkdirTemp("", "hytte-tui-media-*")
		if err != nil {
			return "", err
		}
		_ = os.Chmod(d, 0o700)
		v.dir = d
	}
	base := strings.TrimLeft(filepath.Base(strings.TrimSpace(name)), ".")
	if base == "" || base == "/" || strings.ContainsAny(base, "/\\\x00") {
		base = "media.bin"
	}
	dst := filepath.Join(v.dir, fmt.Sprintf("%d-%s", time.Now().UnixNano(), base))
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

// Cleanup removes all decrypted temporary playback files.
func (v *TempVault) Cleanup() {
	if v != nil && v.dir != "" {
		_ = os.RemoveAll(v.dir)
		v.dir = ""
	}
}

// OpenExternal launches the best available player/viewer for path without
// blocking the TUI, returning the name of the launched command.
func OpenExternal(path string, isAV bool) (string, error) {
	switch runtime.GOOS {
	case "darwin":
		if isAV {
			if p, err := exec.LookPath("mpv"); err == nil {
				return "mpv", startDetached(p, "--force-window=yes", path)
			}
		}
		return "open", startDetached("open", path)
	case "windows":
		return "rundll32", startDetached("rundll32", "url.dll,FileProtocolHandler", path)
	default:
		if isAV {
			for _, candidate := range []struct {
				bin  string
				args []string
			}{
				{"mpv", []string{"--force-window=yes", path}},
				{"ffplay", []string{"-autoexit", path}},
				{"vlc", []string{path}},
			} {
				if p, err := exec.LookPath(candidate.bin); err == nil {
					return candidate.bin, startDetached(p, candidate.args...)
				}
			}
		}
		if p, err := exec.LookPath("xdg-open"); err == nil {
			return "xdg-open", startDetached(p, path)
		}
		return "", errors.New("no media player (mpv/ffplay/vlc/xdg-open) found on PATH")
	}
}

// OpenURL opens an http(s) URL in the default browser.
func OpenURL(rawURL string) error {
	u := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return errors.New("only http(s) URLs can be opened")
	}
	switch runtime.GOOS {
	case "darwin":
		return startDetached("open", u)
	case "windows":
		return startDetached("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		if p, err := exec.LookPath("xdg-open"); err == nil {
			return startDetached(p, u)
		}
		return errors.New("xdg-open not found on PATH")
	}
}

func startDetached(bin string, args ...string) error {
	cmd := exec.Command(bin, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
