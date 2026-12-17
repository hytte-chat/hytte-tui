package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"hyttechat.com/hytte-tui/internal/media"
	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte/pkg/e2e"
)

// PickerMode controls whether the file browser selects a file to upload or a
// destination folder for saving a decrypted attachment.
type PickerMode int

const (
	PickerUpload PickerMode = iota
	PickerDownload
)

// PickerEntry is one row inside the TUI file/folder browser.
type PickerEntry struct {
	Name       string
	Path       string
	IsDir      bool
	IsParent   bool
	IsSaveHere bool
	Size       int64
}

// FilePicker holds state for the interactive TUI file/folder picker overlay.
type FilePicker struct {
	Mode       PickerMode
	Dir        string
	ShowHidden bool
	Filter     string
	Entries    []PickerEntry
	Cursor     int
	Err        string

	// Upload caption step (after picking a file).
	CaptionStep  bool
	SelectedFile string

	// Download target attachment.
	Attachment e2e.Attachment
}

func newFilePicker(mode PickerMode, startDir string, att e2e.Attachment) *FilePicker {
	dir := startDir
	if dir == "" {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		} else if home, err := os.UserHomeDir(); err == nil {
			dir = home
		} else {
			dir = "."
		}
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	fp := &FilePicker{
		Mode:       mode,
		Dir:        dir,
		Attachment: att,
	}
	fp.Reload()
	return fp
}

// Reload reads fp.Dir and populates fp.Entries according to mode and filter.
func (fp *FilePicker) Reload() {
	fp.Err = ""
	fp.Entries = nil

	if fp.Mode == PickerDownload {
		name := filepath.Base(strings.TrimSpace(fp.Attachment.Name))
		if name == "" || name == "." || name == "/" {
			name = "hytte-attachment"
		}
		fp.Entries = append(fp.Entries, PickerEntry{
			Name:       fmt.Sprintf("Save %q in this folder", name),
			Path:       fp.Dir,
			IsSaveHere: true,
		})
	}

	parent := filepath.Dir(fp.Dir)
	if parent != fp.Dir {
		fp.Entries = append(fp.Entries, PickerEntry{
			Name:     "..",
			Path:     parent,
			IsDir:    true,
			IsParent: true,
		})
	}

	raw, err := os.ReadDir(fp.Dir)
	if err != nil {
		fp.Err = err.Error()
		fp.Cursor = 0
		return
	}

	q := strings.ToLower(strings.TrimSpace(fp.Filter))
	var dirs, files []PickerEntry
	for _, de := range raw {
		name := de.Name()
		if !fp.ShowHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		full := filepath.Join(fp.Dir, name)
		isDir := de.IsDir()
		var size int64
		if info, err := de.Info(); err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				if target, err := os.Stat(full); err == nil {
					isDir = target.IsDir()
					size = target.Size()
				}
			} else {
				size = info.Size()
			}
		}
		if isDir {
			dirs = append(dirs, PickerEntry{Name: name, Path: full, IsDir: true})
		} else if fp.Mode == PickerUpload {
			files = append(files, PickerEntry{Name: name, Path: full, Size: size})
		}
	}

	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	sort.Slice(files, func(i, j int) bool {
		return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name)
	})
	fp.Entries = append(fp.Entries, dirs...)
	fp.Entries = append(fp.Entries, files...)
	if fp.Cursor >= len(fp.Entries) {
		fp.Cursor = max(0, len(fp.Entries)-1)
	}
}

func (fp *FilePicker) EnterDir(dir string) {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	fp.Dir = dir
	fp.Filter = ""
	fp.Cursor = 0
	fp.Reload()
}

func (fp *FilePicker) GoUp() {
	parent := filepath.Dir(fp.Dir)
	if parent == fp.Dir {
		return
	}
	prev := filepath.Base(fp.Dir)
	fp.EnterDir(parent)
	for i, e := range fp.Entries {
		if e.IsDir && e.Name == prev {
			fp.Cursor = i
			break
		}
	}
}

func (fp *FilePicker) Move(delta int) {
	if len(fp.Entries) == 0 {
		return
	}
	fp.Cursor += delta
	if fp.Cursor < 0 {
		fp.Cursor = 0
	}
	if fp.Cursor >= len(fp.Entries) {
		fp.Cursor = len(fp.Entries) - 1
	}
}

func (fp *FilePicker) Selected() (PickerEntry, bool) {
	if fp.Cursor < 0 || fp.Cursor >= len(fp.Entries) {
		return PickerEntry{}, false
	}
	return fp.Entries[fp.Cursor], true
}

func pickerIcon(e PickerEntry) string {
	switch {
	case e.IsSaveHere:
		return "💾"
	case e.IsParent:
		return "↩ "
	case e.IsDir:
		return "📁"
	case media.IsImage("", e.Name):
		return "🖼 "
	case media.IsVideo("", e.Name):
		return "🎬"
	case media.IsAudio("", e.Name):
		return "🎵"
	default:
		return "📄"
	}
}

func formatPickerRow(e PickerEntry, maxWidth int) string {
	icon := pickerIcon(e)
	name := e.Name
	if e.IsDir && !e.IsParent {
		name += "/"
	}
	right := ""
	if !e.IsDir && !e.IsSaveHere {
		right = render.HumanBytes(e.Size)
	}
	avail := maxWidth - len(right) - 6
	if avail < 12 {
		avail = 12
	}
	left := icon + " " + truncateStr(name, avail)
	if right == "" {
		return left
	}
	pad := maxWidth - len([]rune(left)) - len(right) - 2
	if pad < 2 {
		pad = 2
	}
	return left + strings.Repeat(" ", pad) + right
}

func (m *Model) handlePickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	fp := m.picker
	if fp == nil {
		m.closeOverlay()
		return m, nil
	}
	key := msg.String()

	// Step 2 of upload: optional caption for the chosen file.
	if fp.CaptionStep {
		if key == "enter" {
			filePath := fp.SelectedFile
			caption := strings.TrimSpace(m.modalInput.Value())
			m.uploadDir = fp.Dir
			m.closeOverlay()
			return m, tea.Batch(
				m.setFlash("Encrypting & uploading "+filepath.Base(filePath)+"…", false),
				m.uploadFileCmd(m.activeCh, filePath, caption),
			)
		}
		var cmd tea.Cmd
		m.modalInput, cmd = m.modalInput.Update(msg)
		return m, cmd
	}

	// Step 1: browse directories & files.
	switch key {
	case "up", "ctrl+p":
		fp.Move(-1)
		return m, nil
	case "down", "ctrl+n":
		fp.Move(1)
		return m, nil
	case "pgup":
		fp.Move(-10)
		return m, nil
	case "pgdown":
		fp.Move(10)
		return m, nil
	case "enter":
		sel, ok := fp.Selected()
		if !ok {
			return m, nil
		}
		if sel.IsSaveHere {
			destDir := fp.Dir
			att := fp.Attachment
			m.downloadDir = destDir
			m.closeOverlay()
			return m, tea.Batch(
				m.setFlash("Decrypting & saving "+att.Name+"…", false),
				m.downloadAttachmentCmd(att, destDir),
			)
		}
		if sel.IsDir {
			fp.EnterDir(sel.Path)
			m.modalInput.Reset()
			return m, nil
		}
		// Upload file selected -> optional caption step.
		fp.CaptionStep = true
		fp.SelectedFile = sel.Path
		m.modalInput.Reset()
		m.modalInput.Placeholder = "Optional caption (Enter to encrypt & upload, Esc to go back)…"
		return m, nil
	}

	// Single-key shortcuts when the filter box is empty.
	if m.modalInput.Value() == "" {
		switch key {
		case "j":
			fp.Move(1)
			return m, nil
		case "k":
			fp.Move(-1)
			return m, nil
		case "backspace", "h", "left":
			fp.GoUp()
			return m, nil
		case "l", "right":
			if sel, ok := fp.Selected(); ok && sel.IsDir {
				fp.EnterDir(sel.Path)
			}
			return m, nil
		case "~":
			if home, err := os.UserHomeDir(); err == nil {
				fp.EnterDir(home)
			}
			return m, nil
		case ".":
			fp.ShowHidden = !fp.ShowHidden
			fp.Reload()
			return m, nil
		case "s":
			if fp.Mode == PickerDownload {
				destDir := fp.Dir
				att := fp.Attachment
				m.downloadDir = destDir
				m.closeOverlay()
				return m, tea.Batch(
					m.setFlash("Decrypting & saving "+att.Name+"…", false),
					m.downloadAttachmentCmd(att, destDir),
				)
			}
		}
	}

	var cmd tea.Cmd
	m.modalInput, cmd = m.modalInput.Update(msg)
	if fp.Filter != m.modalInput.Value() {
		fp.Filter = m.modalInput.Value()
		fp.Cursor = 0
		fp.Reload()
	}
	return m, cmd
}

func (m *Model) renderPickerModal(boxW int) string {
	fp := m.picker
	if fp == nil {
		return ""
	}
	innerW := boxW - 6
	if innerW < 28 {
		innerW = 28
	}

	if fp.CaptionStep {
		return strings.Join([]string{
			m.styles.ModalTitle.Render("Encrypt & Upload File  (Enter to send · Esc to go back)"),
			m.styles.MsgAttach.Render("📄 " + filepath.Base(fp.SelectedFile) + "  (" + truncateStr(fp.Dir, innerW-20) + ")"),
			"",
			m.modalInput.View(),
		}, "\n")
	}

	title := "Upload Encrypted File"
	hint := "↑/↓/j/k:move · Enter:open/select · Backspace/h:up · ~:home · .:hidden · type:filter"
	if fp.Mode == PickerDownload {
		title = "Choose Download Folder  (" + truncateStr(fp.Attachment.Name, 26) + ")"
		hint = "Enter/s:save here · ↑/↓/j/k:move · Enter on folder:open · Backspace/h:up · ~:home"
	}

	var lines []string
	lines = append(lines,
		m.styles.ModalTitle.Render(title),
		m.styles.MsgTimestamp.Render("📂 "+truncateStr(fp.Dir, innerW-4)),
		m.modalInput.View(),
		"",
	)

	if fp.Err != "" {
		lines = append(lines, m.styles.MsgWarn.Render("Error: "+fp.Err))
	} else if len(fp.Entries) == 0 {
		lines = append(lines, m.styles.MsgTimestamp.Render("  (empty folder or no matches)"))
	} else {
		const maxVisible = 14
		start := 0
		if fp.Cursor >= maxVisible {
			start = fp.Cursor - maxVisible + 1
		}
		end := min(len(fp.Entries), start+maxVisible)
		if start > 0 {
			lines = append(lines, m.styles.MsgTimestamp.Render(fmt.Sprintf("  ↑ %d more above", start)))
		}
		for i := start; i < end; i++ {
			row := formatPickerRow(fp.Entries[i], innerW)
			if i == fp.Cursor {
				lines = append(lines, m.styles.ModalSelected.Width(innerW).Render(row))
			} else {
				lines = append(lines, m.styles.ModalItem.Width(innerW).Render(row))
			}
		}
		if end < len(fp.Entries) {
			lines = append(lines, m.styles.MsgTimestamp.Render(fmt.Sprintf("  ↓ %d more below", len(fp.Entries)-end)))
		}
	}

	lines = append(lines, "", m.styles.MsgTimestamp.Render(truncateStr(hint, innerW)))
	return strings.Join(lines, "\n")
}
