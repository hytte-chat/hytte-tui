package render

import (
	"strings"
	"testing"

	"hyttechat.com/hytte-tui/internal/theme"
	"hyttechat.com/hytte/pkg/e2e"
)

// H-4 regression tests (from audit-artefacts/clients/tui/internal/render/poc_test.go).

func TestSanitizeStripsEscapes(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"osc52_bel":    {"hi \x1b]52;c;ZWNobyBwd25lZAo=\x07 there", "hi  there"},
		"osc_title_st": {"\x1b]0;pwned\x1b\\ok", "ok"},
		"csi_clear":    {"a\x1b[2J\x1b[Hb", "ab"},
		"osc8_spoof":   {"\x1b]8;;https://evil.example/\x1b\\https://bank.example/\x1b]8;;\x1b\\", "https://bank.example/"},
		"dcs":          {"x\x1bPq#0;2;0;0;0\x1b\\y", "xy"},
		"c1_csi":       {"x\u009b31my", "xy"},
		"c1_osc":       {"x\u009d0;t\u009cy", "xy"},
		"two_byte":     {"x\x1bcy\x1b7z", "xyz"},
		"bidi":         {"evil\u202etxt.exe", "eviltxt.exe"},
		"controls":     {"a\x00b\x07c\x7fd\re", "abcde"},
		"invalid_utf8": {"a\xffb", "ab"},
		"unterminated": {"ok\x1b]52;c;AAAA", "ok"},
		"keeps_nl_tab": {"line1\n\tline2", "line1\n\tline2"},
		"plain":        {"héllo 👋", "héllo 👋"},
	}
	for name, tc := range cases {
		if got := SanitizeText(tc.in); got != tc.want {
			t.Errorf("%s: SanitizeText(%q) = %q, want %q", name, tc.in, got, tc.want)
		}
	}
	if got := SanitizeInline("a\n\nb\t c\x1b[31m"); got != "a b c" {
		t.Errorf("SanitizeInline = %q", got)
	}
}

func assertNoInjected(t *testing.T, label, out string) {
	t.Helper()
	for _, bad := range []string{"\x1b]52", "\x1b]0;", "\x1b[2J", "evil.example", "\x07", "\u009b"} {
		if strings.Contains(out, bad) {
			t.Fatalf("%s: output contains %q: %q", label, bad, out)
		}
	}
}

func TestRenderDoesNotPassEscapes(t *testing.T) {
	var m Markdown
	for name, in := range map[string]string{
		"fastpath_osc52": "hi \x1b]52;c;ZWNobyBwd25lZAo=\x07 there",
		"fastpath_title": "\x1b]0;pwned\x07ok",
		"glamour_osc52":  "**bold** \x1b]52;c;ZWNobyBwd25lZAo=\x07 text",
		"glamour_csi":    "# head\n\x1b[2J\x1b[Hfake",
		"osc8_spoof":     "\x1b]8;;https://evil.example/\x1b\\https://bank.example/\x1b]8;;\x1b\\",
	} {
		assertNoInjected(t, name, m.Render(in, 80))
	}
	st := theme.Default()
	att := FormatAttachment(st, e2e.Attachment{Name: "report.pdf\x1b[8m/.bash_profile", Size: 10})
	if strings.Contains(att, "\x1b[8m") {
		t.Fatalf("attachment name kept escape: %q", att)
	}
	assertNoInjected(t, "osc8 label", OSC8Link("https://ok.example/", "x\x1b]52;c;QUFB\x07y"))
}

// M-9: only allowlisted media gets a p:open/p:play hint.
func TestFormatAttachmentHints(t *testing.T) {
	st := theme.Default()
	for _, a := range []e2e.Attachment{
		{Name: "page.html", Type: "text/html"},
		{Name: "logo.svg", Type: "image/svg+xml"},
		{Name: "evil.desktop", Type: "image/png"},
		{Name: "app.jar", Type: "video/mp4"},
		{Name: "pic.png", Type: "text/html"},
	} {
		if out := FormatAttachment(st, a); strings.Contains(out, "p:") {
			t.Errorf("%s (%s) offered play/open: %q", a.Name, a.Type, out)
		}
	}
	if out := FormatAttachment(st, e2e.Attachment{Name: "cat.png", Type: "image/png"}); !strings.Contains(out, "p:open") {
		t.Errorf("png should be openable: %q", out)
	}
}
