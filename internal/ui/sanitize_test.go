package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

// M-4 regression (from audit-artefacts/clients/tui/internal/ui/poc2_test.go).
func TestSanitizeDownloadName(t *testing.T) {
	for in, want := range map[string]string{
		"Q3 report.pdf\x1b[8m/.bash_profile": "bash_profile",
		"x/.gitconfig":                       "gitconfig",
		"..":                                 "hytte-attachment",
		".":                                  "hytte-attachment",
		"":                                   "hytte-attachment",
		"/":                                  "hytte-attachment",
		`..\..\Windows\evil.dll`:             "evil.dll",
		"...hidden":                          "hidden",
		"photo.jpg":                          "photo.jpg",
		"rtl\u202egnp.exe":                   "rtlgnp.exe",
	} {
		if got := sanitizeDownloadName(in); got != want {
			t.Errorf("sanitizeDownloadName(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("a", 500) + ".pdf"
	if got := sanitizeDownloadName(long); len(got) > maxDownloadNameBytes || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("long name not capped: %d %q", len(got), got[len(got)-8:])
	}
}

func TestCreateUniqueNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(first, []byte("orig"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst, err := createUnique(dir, "a.txt", []byte("new"))
	if err != nil {
		t.Fatal(err)
	}
	if dst != filepath.Join(dir, "a-1.txt") {
		t.Fatalf("dst = %s", dst)
	}
	if b, _ := os.ReadFile(first); string(b) != "orig" {
		t.Fatal("existing file overwritten")
	}
	if _, err := createUnique(dir, "../escape", []byte("x")); err == nil {
		t.Fatal("createUnique allowed a path outside dir")
	}
}

// H-4 regression (from audit-artefacts/clients/tui/internal/ui/poc_test.go):
// server/peer strings that enter the model must not reach View() raw.
func TestViewHasNoInjectedEscapes(t *testing.T) {
	m, _ := newTestModel(t)
	m.channels[0] = sanitizeChannel(client.Channel{ID: 1, Name: "general", Kind: client.KindChannel, Topic: "x\x1b]0;TOPIC-TITLE\x07y"})
	m.messages[1][0] = sanitizeMessage(&client.Message{
		ID: 10, Channel: 1, Author: "alice", Time: m.messages[1][0].Time,
		Text: "hi \x1b]52;c;ZWNobyBwd25lZAo=\x07 there",
	})
	m.messages[1][1] = sanitizeMessage(&client.Message{
		ID: 11, Channel: 1, Author: "bob", Time: m.messages[1][1].Time, Text: "file",
		Attachments: []e2e.Attachment{{Name: "report.pdf\x1b[8m/.bash_profile", Size: 5}},
		Poll:        &e2e.PollPayload{Question: "q\x1b]52;c;QUFB\x07", Options: []e2e.PollOption{{ID: "a", Label: "\x1b[2Jx"}}},
	})
	m.setFlash("server says \x1b]0;FLASH\x07", true)
	out := m.View()
	for _, needle := range []string{"\x1b]0;", "\x1b]52;", "\x1b[8m", "\x1b[2J", "\x07"} {
		if strings.Contains(out, needle) {
			t.Fatalf("View() contains injected %q", needle)
		}
	}
}

func TestSanitizeMessageDoesNotMutateOriginal(t *testing.T) {
	orig := &client.Message{Text: "a\x1b[2Jb", Attachments: []e2e.Attachment{{Name: "\x1b[8mx"}}}
	cp := sanitizeMessage(orig)
	if orig.Text != "a\x1b[2Jb" || orig.Attachments[0].Name != "\x1b[8mx" {
		t.Fatal("original message mutated")
	}
	if cp.Text != "ab" || cp.Attachments[0].Name != "x" {
		t.Fatalf("copy not sanitized: %+v", cp)
	}
}
