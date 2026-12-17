package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"hyttechat.com/hytte-tui/internal/media"
	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte-tui/internal/search"
	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

func TestFuzzyScoreOrdering(t *testing.T) {
	exact := FuzzyScore("general", "general")
	prefix := FuzzyScore("gen", "general")
	word := FuzzyScore("ops", "dev-ops")
	sub := FuzzyScore("ner", "general")
	seq := FuzzyScore("gnl", "general")
	none := FuzzyScore("xyz", "general")

	if !(exact > prefix && prefix > word && word > sub && sub > seq && seq > 0 && none == 0) {
		t.Fatalf("unexpected fuzzy scores: exact=%d prefix=%d word=%d sub=%d seq=%d none=%d",
			exact, prefix, word, sub, seq, none)
	}
}

func TestRankSwitcher(t *testing.T) {
	channels := []client.Channel{
		{ID: 1, Name: "general", Kind: client.KindChannel, Unread: 0},
		{ID: 2, Name: "alerts", Kind: client.KindChannel, Unread: 3},
		{ID: 3, Kind: client.KindDM, Members: []string{"me", "bob"}},
	}
	users := []client.User{
		{Name: "me", FullName: "Me"},
		{Name: "bob", FullName: "Bob", Status: "online"},
		{Name: "carol", FullName: "Carol", Status: "away"},
		{Name: "gone", FullName: "Gone", Deleted: true},
	}

	// Empty query puts unread channels first and includes people without open DMs.
	items := RankSwitcher("", channels, users, "me")
	if len(items) != 4 {
		t.Fatalf("got %d items, want 4: %+v", len(items), items)
	}
	if items[0].ChannelID != 2 {
		t.Fatalf("expected unread #alerts first, got %+v", items[0])
	}
	var hasCarol bool
	for _, it := range items {
		if it.Kind == "user" && it.Username == "carol" {
			hasCarol = true
		}
		if it.Username == "gone" {
			t.Fatalf("deleted user should be excluded")
		}
	}
	if !hasCarol {
		t.Fatalf("expected carol as DM candidate")
	}

	// Query filters cleanly.
	filtered := RankSwitcher("car", channels, users, "me")
	if len(filtered) != 1 || filtered[0].Username != "carol" {
		t.Fatalf("unexpected filter results: %+v", filtered)
	}
}

func TestActiveCompletions(t *testing.T) {
	users := []client.User{
		{Name: "alice", FullName: "Alice Anderson"},
		{Name: "bob", FullName: "Bob Brown"},
		{Name: "me", FullName: "Me"},
	}

	emojis := ActiveCompletions("ship it :rock", users, "me", 6)
	if len(emojis) == 0 || emojis[0].Insert != ":rocket: " || emojis[0].Start != 8 {
		t.Fatalf("unexpected emoji completions: %+v", emojis)
	}

	// Already closed shortcode produces no popup.
	if got := ActiveCompletions("ship it :rocket:", users, "me", 6); len(got) != 0 {
		t.Fatalf("expected no completions for completed emoji, got %+v", got)
	}

	mentions := ActiveCompletions("hey @al", users, "me", 6)
	if len(mentions) < 2 {
		t.Fatalf("expected @all and @alice completions, got %+v", mentions)
	}
	var sawAlice, sawAll bool
	for _, c := range mentions {
		if c.Insert == "@alice " {
			sawAlice = true
		}
		if c.Insert == "@all " {
			sawAll = true
		}
	}
	if !sawAlice || !sawAll {
		t.Fatalf("missing expected mention completions: %+v", mentions)
	}
}

func TestSlashCommandAndPollParsing(t *testing.T) {
	sc, ok := ParseSlashCommand(`/poll "Lunch?" "Pizza" "Tacos"`)
	if !ok || sc.Name != "poll" {
		t.Fatalf("ParseSlashCommand = (%+v, %v)", sc, ok)
	}
	q, opts := ParsePollArgs(sc.Args)
	if q != "Lunch?" || len(opts) != 2 || opts[0] != "Pizza" || opts[1] != "Tacos" {
		t.Fatalf("unexpected poll args: q=%q opts=%v", q, opts)
	}

	if _, ok := ParseSlashCommand("/unknown foo"); ok {
		t.Fatalf("expected unknown slash command to return ok=false")
	}
}

func newTestModel(t *testing.T) (*Model, *bytes.Buffer) {
	t.Helper()
	var clip bytes.Buffer
	idx := search.Open("", nil)
	m := New(Config{
		ServerURL:    "https://chat.example.com",
		Search:       idx,
		ClipboardOut: &clip,
	})
	m.ready = true
	m.connected = true
	m.width = 120
	m.height = 36
	m.channels = []client.Channel{
		{ID: 1, Name: "general", Kind: client.KindChannel, Topic: "Team chat"},
		{ID: 2, Name: "ops", Kind: client.KindChannel, Topic: "Deployments", Unread: 2},
	}
	m.users = []client.User{
		{Name: "alice", FullName: "Alice", Status: "online", Keys: []client.IdentityKey{{ID: 1, DH: "dh1", Sign: "s1"}}},
		{Name: "bob", FullName: "Bob", Status: "away", Keys: []client.IdentityKey{{ID: 2, DH: "dh2", Sign: "s2"}}},
	}
	m.userByName = map[string]client.User{
		"alice": m.users[0],
		"bob":   m.users[1],
	}
	m.activeCh = 1
	now := time.Now()
	m.messages[1] = []*client.Message{
		{
			ID:      10,
			Channel: 1,
			Author:  "alice",
			Time:    now.Add(-2 * time.Minute),
			Text:    "Hello **world** :rocket:",
			Reactions: []client.Reaction{
				{Emoji: "👍", Users: []string{"bob"}},
			},
			Replies: 1,
		},
		{
			ID:      11,
			Channel: 1,
			Author:  "bob",
			Time:    now.Add(-1 * time.Minute),
			Text:    "Check out " + render.BuildPermalink("https://chat.example.com", 1, 10, 0),
			Poll: &e2e.PollPayload{
				Question: "Ship v1.5?",
				Options: []e2e.PollOption{
					{ID: "a", Label: "Yes"},
					{ID: "b", Label: "Later"},
				},
			},
			PollState: &client.PollState{
				TotalVoters: 2,
				Votes: map[string]*client.PollOptionVote{
					"a": {Count: 2, Users: []string{"alice", "bob"}},
				},
			},
		},
	}
	for _, msg := range m.messages[1] {
		idx.Add(msg, "#general")
	}
	m.msgCursor = 1
	return m, &clip
}

func TestModelNavigationOverlaysAndView(t *testing.T) {
	m, clip := newTestModel(t)

	// Initial render succeeds and contains expected channel + message content.
	out := m.View()
	if !strings.Contains(out, "#general") || !strings.Contains(out, "Ship v1.5?") {
		t.Fatalf("View missing expected channel/poll content")
	}

	// Esc switches focus from Composer -> Messages; 'k' moves cursor up to msg 10.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.focus != FocusMessages {
		t.Fatalf("focus = %v, want FocusMessages", m.focus)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if m.msgCursor != 0 {
		t.Fatalf("msgCursor = %d, want 0", m.msgCursor)
	}

	// 'y' copies permalink via OSC52.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if clip.Len() == 0 {
		t.Fatalf("expected OSC52 sequence written to clipboard output")
	}

	// 'g' and 'G' jump to top and bottom.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if m.msgCursor != 1 {
		t.Fatalf("G cursor = %d, want 1", m.msgCursor)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	if m.msgCursor != 0 {
		t.Fatalf("g cursor = %d, want 0", m.msgCursor)
	}

	// 't' opens thread pane for msg 10.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if !m.threadOpen || m.threadRoot == nil || m.threadRoot.ID != 10 {
		t.Fatalf("expected thread pane open for msg 10")
	}
	if !strings.Contains(m.View(), "THREAD") {
		t.Fatalf("expected THREAD header in rendered view")
	}
	// Close thread pane and test 'J' jump-mark from msg 11 -> msg 10.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	if m.threadOpen {
		t.Fatalf("expected Ctrl+T to close thread pane")
	}
	m.focus = FocusMessages
	m.msgCursor = 1
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'J'}})
	if m.msgCursor != 0 {
		t.Fatalf("expected J jump-mark on msg 11 to select msg 10 (cursor 0), got %d", m.msgCursor)
	}

	// Ctrl+K opens quick switcher overlay.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	if m.overlay != OverlaySwitcher || len(m.switcherItems) == 0 {
		t.Fatalf("expected switcher overlay open with items")
	}
	if !strings.Contains(m.View(), "Quick Switcher") {
		t.Fatalf("expected Quick Switcher in view")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone {
		t.Fatalf("expected Esc to close overlay")
	}

	// Ctrl+F opens local encrypted search overlay and finds indexed message.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlF})
	if m.overlay != OverlaySearch {
		t.Fatalf("expected search overlay open")
	}
	m.modalInput.SetValue("rocket")
	m.searchHits = m.search.Search("rocket", 25)
	if len(m.searchHits) != 1 || m.searchHits[0].ID != 10 {
		t.Fatalf("expected 1 search hit for 'rocket', got %+v", m.searchHits)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// Ctrl+V opens safety numbers overlay.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if m.overlay != OverlaySafety {
		t.Fatalf("expected safety overlay open")
	}
	if !strings.Contains(m.View(), "Safety Numbers") {
		t.Fatalf("expected Safety Numbers in view")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// '?' opens help overlay.
	m.focus = FocusMessages
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if m.overlay != OverlayHelp || !strings.Contains(m.View(), "hytte-tui Keybindings") {
		t.Fatalf("expected help overlay open")
	}
}

func TestShiftEnterNewlineSequences(t *testing.T) {
	type fakeCSI []byte
	for _, seq := range []string{"\x1b[13;2u", "\x1b[13;2:1u", "\x1b[27;2;13~", "\x1b[13;3u", "\x1b[106;5u"} {
		m, _ := newTestModel(t)
		m.focus = FocusComposer
		m.composer.SetValue("line1")
		m.composer.CursorEnd()
		m.Update(fakeCSI(seq))
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("line2")})
		if got := m.composer.Value(); got != "line1\nline2" {
			t.Fatalf("seq %q: composer = %q, want %q", seq, got, "line1\nline2")
		}
	}

	// Legacy Ctrl+J (0x0a) inserts a newline too.
	m, _ := newTestModel(t)
	m.focus = FocusComposer
	m.composer.SetValue("line1")
	m.composer.CursorEnd()
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlJ})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("line2")})
	if got := m.composer.Value(); got != "line1\nline2" {
		t.Fatalf("Ctrl+J: composer = %q, want %q", got, "line1\nline2")
	}

	// Verify Kitty CSI u decoding of standard keys while flag 1 is active.
	cases := []struct {
		seq  string
		want string
	}{
		{"\x1b[13u", "enter"},
		{"\x1b[27u", "esc"},
		{"\x1b[9u", "tab"},
		{"\x1b[9;2u", "shift+tab"},
		{"\x1b[127u", "backspace"},
		{"\x1b[99;5u", "ctrl+c"},
		{"\x1b[107;5u", "ctrl+k"},
		{"\x1b[113;5u", "ctrl+q"},
		{"\x1b[97:65;2u", "A"},
	}
	for _, tc := range cases {
		k, ok := decodeExtendedCSI(fakeCSI(tc.seq))
		if !ok || k.String() != tc.want {
			t.Errorf("decodeExtendedCSI(%q) = (%q, %v), want (%q, true)", tc.seq, k.String(), ok, tc.want)
		}
	}
}

func TestFilePickerUploadAndDownload(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "photos")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	photo := filepath.Join(sub, "cabin.png")
	if err := os.WriteFile(photo, []byte("pngdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".secret"), []byte("hidden"), 0o644); err != nil {
		t.Fatal(err)
	}

	m, _ := newTestModel(t)
	m.uploadDir = root
	m.downloadDir = root

	// Open upload picker via Ctrl+U.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if m.overlay != OverlayUpload || m.picker == nil {
		t.Fatalf("expected OverlayUpload with picker")
	}
	if !strings.Contains(m.View(), "photos/") {
		t.Fatalf("expected photos/ folder listed in upload picker")
	}
	if strings.Contains(m.View(), ".secret") {
		t.Fatalf("hidden files should be omitted by default")
	}
	// Toggle hidden files with '.'.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'.'}})
	if !strings.Contains(m.View(), ".secret") {
		t.Fatalf("expected .secret after toggling hidden files")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'.'}})

	// Navigate into photos/ and pick cabin.png -> enters caption step.
	for i, e := range m.picker.Entries {
		if e.Name == "photos" {
			m.picker.Cursor = i
			break
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.picker.Dir != sub {
		t.Fatalf("expected picker inside %q, got %q", sub, m.picker.Dir)
	}
	for i, e := range m.picker.Entries {
		if e.Name == "cabin.png" {
			m.picker.Cursor = i
			break
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.picker.CaptionStep || m.picker.SelectedFile != photo {
		t.Fatalf("expected caption step for %q, got step=%v file=%q", photo, m.picker.CaptionStep, m.picker.SelectedFile)
	}
	// Esc from caption step returns to file list (does not close overlay).
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayUpload || m.picker.CaptionStep {
		t.Fatalf("expected Esc from caption step to return to file list")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone {
		t.Fatalf("expected second Esc to close picker")
	}

	// Open download folder picker via 'o' on a message with an attachment.
	att := e2e.Attachment{URL: "/uploads/0123456789abcdef0123456789abcdef", Name: "clip.mp4", Type: "video/mp4", Size: 2048}
	m.messages[1][0].Attachments = []e2e.Attachment{att}
	m.previews[att.URL] = &media.Preview{Frames: []string{"\x1b[38;2;136;192;208m▀\x1b[0m"}, OrigW: 640, OrigH: 360, IsVideoThumb: true}
	if !strings.Contains(m.View(), "640x360 video preview") {
		t.Fatalf("expected inline video preview metadata in message view")
	}
	m.focus = FocusMessages
	m.msgCursor = 0
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if m.overlay != OverlayDownload || m.picker == nil || len(m.picker.Entries) == 0 || !m.picker.Entries[0].IsSaveHere {
		t.Fatalf("expected OverlayDownload with Save Here top row")
	}
	if !strings.Contains(m.View(), "Choose Download Folder") {
		t.Fatalf("expected Choose Download Folder title")
	}
}

func BenchmarkModelView50Messages(b *testing.B) {
	var clip bytes.Buffer
	m := New(Config{
		ServerURL:    "https://chat.example.com",
		ClipboardOut: &clip,
	})
	m.ready = true
	m.connected = true
	m.width = 120
	m.height = 40
	m.channels = []client.Channel{
		{ID: 1, Name: "general", Kind: client.KindChannel, Topic: "Team chat"},
	}
	m.users = []client.User{
		{Name: "alice", FullName: "Alice", Status: "online"},
	}
	m.userByName = map[string]client.User{"alice": m.users[0]}
	m.activeCh = 1
	samples := []string{
		"Hello **world**! Check out https://chat.example.com/#c/1/m/1",
		"Here is some code:\n```go\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n```",
		"- item one\n- item two with `inline code`\n- item three",
		"> quoted message\n\nSounds great! :rocket:",
		"This is a longer plain message that wraps beyond the narrow pane width so it exercises markdown rendering every time.",
	}
	now := time.Now()
	for i := 0; i < 50; i++ {
		m.messages[1] = append(m.messages[1], &client.Message{
			ID:      i + 1,
			Channel: 1,
			Author:  "alice",
			Time:    now.Add(time.Duration(i-50) * time.Minute),
			Text:    samples[i%len(samples)],
		})
	}
	m.msgCursor = 49
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.View()
	}
}
