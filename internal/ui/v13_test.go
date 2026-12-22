package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

func TestLayoutSidebar(t *testing.T) {
	chs := []client.Channel{
		{ID: 1, Name: "general", Kind: client.KindChannel, LastID: 10},
		{ID: 2, Name: "ops", Kind: client.KindChannel, LastID: 30},
		{ID: 3, Name: "alpha", Kind: client.KindChannel, LastID: 20},
		{ID: 4, Kind: client.KindDM, Members: []string{"me", "bob"}},
	}
	label := func(ch client.Channel) string { return ch.Name }
	ids := func(chs []client.Channel) (out []int64) {
		for _, c := range chs {
			out = append(out, c.ID)
		}
		return out
	}
	// No layout: Channels then Direct messages, no empty Favourites.
	out, groups := LayoutSidebar(chs, client.ApplySidebarOps(nil), label)
	if !equalIDs(ids(out), []int64{1, 2, 3, 4}) || len(groups) != 2 || groups[0].title != "CHANNELS" || groups[1].title != "DIRECT MESSAGES" {
		t.Fatalf("default: %v %+v", ids(out), groups)
	}
	p := client.ApplySidebarOps(nil, client.PlaceChannel(4, client.FavouritesSection), client.AddSection("w", "Work"),
		client.PlaceChannel(1, "w"), client.PlaceChannel(2, "w"), client.PlaceChannel(3, "w"), client.PlaceChannel(99, "w"),
		client.AddSection("e", "Empty"))
	out, groups = LayoutSidebar(chs, p, label)
	if !equalIDs(ids(out), []int64{4, 1, 2, 3}) {
		t.Fatalf("manual: %v", ids(out))
	}
	var titles []string
	for _, g := range groups {
		titles = append(titles, g.title)
	}
	// Empty custom sections stay (to move conversations there); Direct
	// messages is gone (its only conversation is a favourite).
	if strings.Join(titles, ",") != "FAVOURITES,WORK,EMPTY,CHANNELS" || len(groups[2].idxs) != 0 {
		t.Fatalf("groups = %v", titles)
	}
	out, _ = LayoutSidebar(chs, client.ApplySidebarOps(p, client.SortSection("w", client.SortAlpha)), label)
	if !equalIDs(ids(out), []int64{4, 3, 1, 2}) {
		t.Fatalf("A–Z: %v", ids(out))
	}
	out, _ = LayoutSidebar(chs, client.ApplySidebarOps(p, client.SortSection("w", client.SortRecent)), label)
	if !equalIDs(ids(out), []int64{4, 2, 3, 1}) {
		t.Fatalf("recent: %v", ids(out))
	}
}

func TestMentionsMeWithGroups(t *testing.T) {
	groups := []string{"backend"}
	for text, want := range map[string]bool{
		"hi @alice":               true,
		"ping @Backend please":    true,
		"@here standup":           true,
		"hi @frontend":            false,
		"mail me at x@backend.io": false,
		"":                        false,
	} {
		if got := MentionsMe(text, "alice", groups); got != want {
			t.Errorf("MentionsMe(%q) = %v", text, got)
		}
	}
}

func TestBotCommandsResolveAndComplete(t *testing.T) {
	byBot := map[string][]client.BotCommand{
		"deploybot": {{Name: "deploy", Description: "Ship it", Usage: "<env>"}, {Name: "poll"}},
		"dice":      {{Name: "roll"}, {Name: "deploy"}, {Name: "Bad Name"}},
		"absent":    {{Name: "zzz"}},
	}
	cmds := IndexBotCommands(byBot, []string{"deploybot", "dice"}, builtinSlash)
	var labels []string
	for _, c := range cmds {
		labels = append(labels, c.Label)
	}
	if got := strings.Join(labels, " "); got != "/deploy@deploybot /deploy@dice /poll@deploybot /roll" {
		t.Fatalf("labels = %s", got)
	}

	if c, args, ok, _ := ResolveBotCommand("/roll 2d6", cmds); !ok || c.Bot != "dice" || args != "2d6" {
		t.Fatalf("roll: %+v %q %v", c, args, ok)
	}
	if c, args, ok, _ := ResolveBotCommand("/deploy@DICE prod", cmds); !ok || c.Bot != "dice" || args != "prod" {
		t.Fatalf("deploy@dice: %+v %q %v", c, args, ok)
	}
	if _, _, ok, e := ResolveBotCommand("/deploy prod", cmds); ok || !strings.Contains(e, "/deploy@deploybot or /deploy@dice") {
		t.Fatalf("ambiguous: %v %q", ok, e)
	}
	if _, _, ok, e := ResolveBotCommand("/roll@deploybot", cmds); ok || !strings.Contains(e, "has no /roll") {
		t.Fatalf("wrong bot: %v %q", ok, e)
	}
	if _, _, ok, e := ResolveBotCommand("/shrug", cmds); ok || e != "" {
		t.Fatal("unknown command should be plain text")
	}

	comp := slashCompletions("/ro", cmds, 6)
	if len(comp) != 1 || comp[0].Insert != "/roll " {
		t.Fatalf("completions = %+v", comp)
	}
	if comp := slashCompletions("/sch", cmds, 6); len(comp) != 2 || comp[0].Insert != "/scheduled " || comp[1].Insert != "/schedule " {
		t.Fatalf("built-in completion = %+v", comp)
	}
	if slashCompletions("/roll 2", cmds, 6) != nil || slashCompletions("hi /ro", cmds, 6) != nil {
		t.Fatal("completed after the command name or mid-text")
	}
	for _, name := range []string{"act", "scheduled", "dismiss", "quote"} {
		if _, ok := ParseSlashCommand("/" + name + " x"); !ok {
			t.Fatalf("/%s isn't a built-in", name)
		}
	}
}

func botMessage() *client.Message {
	return &client.Message{
		ID: 20, Channel: 1, Author: "bob", Time: time.Now(), Verified: true,
		Text: "Deploy prod?",
		UI: &e2e.UI{
			Buttons: []e2e.UIButton{{ID: "approve", Label: "Approve", Style: "primary"}, {ID: "deny", Label: "Deny", Style: "danger", Confirm: "Deny it?"}},
			Select:  &e2e.UISelect{ID: "env", Placeholder: "Environment", Options: []e2e.UISelectItem{{Value: "prod", Label: "Production"}, {Value: "dev"}}},
		},
	}
}

func TestBotActionsNumberedAndConfirmed(t *testing.T) {
	acts := UIActions(botMessage().UI)
	if len(acts) != 4 || acts[2].ID != "env" || acts[2].Value != "prod" || acts[3].Label != "dev" {
		t.Fatalf("actions = %+v", acts)
	}
	m, _ := newTestModel(t)
	msg := botMessage()
	out := ansi.Strip(m.renderOneMessage(msg, 100, false))
	for _, want := range []string{"[1 Approve]", "[2 Deny]", "Environment:", "[3 Production]", "[4 dev]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}

	// Out of range, then a confirmation: the first press only asks.
	m.actOn(msg, 9)
	if !m.flashErr || !strings.Contains(m.flash, "no action 9") {
		t.Fatalf("flash = %q", m.flash)
	}
	if cmd := m.actOn(msg, 2); cmd == nil || m.pendingAct.n != 2 || !strings.Contains(m.flash, "Deny it?") {
		t.Fatalf("confirm: %+v %q", m.pendingAct, m.flash)
	}
	m.actOn(msg, 2) // confirmed (the client call itself runs in the returned command)
	if m.pendingAct.msg != 0 || !strings.Contains(m.flash, "Deny → bob") {
		t.Fatalf("after confirm: %+v %q", m.pendingAct, m.flash)
	}
}

func TestQuoteForwardVoiceRenderSafely(t *testing.T) {
	m, _ := newTestModel(t)
	raw := &client.Message{
		ID: 30, Channel: 1, Author: "bob", Time: time.Now(), Verified: true, Text: "agreed",
		Quote:       &e2e.Quote{ID: 999, A: "alice", X: "the old \x1b]52;c;cGF3bmVk\x07plan"},
		Attachments: []e2e.Attachment{{Name: "voice.webm", Type: "audio/webm", Size: 9000, Voice: &e2e.VoiceMeta{D: 42.4}}},
	}
	out := m.renderOneMessage(sanitizeMessage(raw), 100, false)
	if strings.Contains(out, "\x1b]52") {
		t.Fatal("escape sequence from a quote reached the terminal")
	}
	plain := ansi.Strip(out)
	for _, want := range []string{"│ @alice: the old", "plan", "🎤 Voice message 0:42", "agreed"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in:\n%s", want, plain)
		}
	}
	// A loaded original wins over the embedded excerpt.
	raw.Quote.ID = 10
	if plain := ansi.Strip(m.renderOneMessage(sanitizeMessage(raw), 100, false)); !strings.Contains(plain, "│ @alice: Hello") {
		t.Fatalf("quote of a loaded message:\n%s", plain)
	}

	fwd := &client.Message{
		ID: 31, Channel: 1, Author: "bob", Time: time.Now(), Verified: true, Text: "fallback text",
		Forward: &e2e.Forward{A: "alice", T: "original words", From: "#ops", C: "fyi \x1b[2J"},
	}
	out = m.renderOneMessage(sanitizeMessage(fwd), 100, false)
	if strings.Contains(out, "\x1b[2J") {
		t.Fatal("escape sequence from a forward comment reached the terminal")
	}
	plain = ansi.Strip(out)
	for _, want := range []string{"fyi", "↪ Forwarded from @alice · #ops", "│ ", "original words"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "fallback text") {
		t.Fatal("forward shown with its fallback text too")
	}
}

func TestFavouritesEphemeralsAndScheduledView(t *testing.T) {
	m, _ := newTestModel(t)
	m.changeSidebar(client.PlaceChannel(2, client.FavouritesSection))
	side := ansi.Strip(m.renderSidebar(30, 20))
	fi, ci := strings.Index(side, "FAVOURITES"), strings.Index(side, "CHANNELS")
	if fi < 0 || ci < fi || strings.Index(side, "ops") > ci {
		t.Fatalf("sidebar:\n%s", side)
	}

	m.addEphemeral(ephemeralNote{channel: 1, from: "deploybot", text: "Deploying **prod**"})
	m.addEphemeral(ephemeralNote{channel: 2, from: "deploybot", text: "elsewhere"})
	view := ansi.Strip(m.renderMainColumn(100, 30))
	if !strings.Contains(view, "only visible to you") || !strings.Contains(view, "Deploying") || strings.Contains(view, "elsewhere") {
		t.Fatalf("ephemerals in view:\n%s", view)
	}
	for i := 0; i < 5; i++ {
		m.addEphemeral(ephemeralNote{channel: 1, from: "deploybot", text: "more"})
	}
	if n := m.dismissEphemerals(); n != maxEphemeralPerConv {
		t.Fatalf("dismissed %d", n)
	}
	if len(m.ephemerals) != 1 || m.ephemerals[0].channel != 2 {
		t.Fatalf("left: %+v", m.ephemerals)
	}

	m.overlay = OverlayScheduled
	m.scheduled = []*client.Scheduled{
		{ID: 1, Channel: 1, SendAt: time.Now().Add(time.Hour), Status: "pending", Text: "standup notes"},
		{ID: 2, Channel: 2, Parent: 5, SendAt: time.Now().Add(2 * time.Hour), Status: "failed", Error: "you left"},
	}
	ov := ansi.Strip(m.renderScheduledOverlay(70))
	for _, want := range []string{"standup notes", "#general", "#ops (thread)", "failed: you left"} {
		if !strings.Contains(ov, want) {
			t.Fatalf("missing %q in:\n%s", want, ov)
		}
	}
	m.handleScheduledKey(tea.KeyMsg{Type: tea.KeyDown})
	if m.modalCursor != 1 {
		t.Fatal("cursor didn't move")
	}
	m.handleScheduledKey(runes("q"))
	if m.overlay != OverlayNone {
		t.Fatal("q didn't close")
	}
}

func runes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func TestParseWhen(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	now := time.Date(2026, 12, 22, 14, 10, 30, 0, loc) // a Tuesday
	for in, want := range map[string]string{
		"in 30m hello":           "2026-12-22 14:40 hello",
		"in 2h hello":            "2026-12-22 16:10 hello",
		"IN 1d x":                "2026-12-23 14:10 x",
		"in 1.5h x":              "2026-12-22 15:40 x",
		"15:30 hi there":         "2026-12-22 15:30 hi there",
		"9:00 later":             "2026-12-23 09:00 later",
		"9am x":                  "2026-12-23 09:00 x",
		"5:15pm x":               "2026-12-22 17:15 x",
		"12am x":                 "2026-12-23 00:00 x",
		"tomorrow standup notes": "2026-12-23 09:00 standup notes",
		"tomorrow 14:00 x":       "2026-12-23 14:00 x",
		"today 17:00 x":          "2026-12-22 17:00 x",
		"mon 9:00 x":             "2026-12-28 09:00 x",
		"tue 15:00 x":            "2026-12-22 15:00 x",
		"tuesday 9:00 x":         "2026-12-29 09:00 x",
		"sun x":                  "2026-12-27 09:00 x",
		"2027-01-05 08:00 x":     "2027-01-05 08:00 x",
		"2027-01-05 x":           "2027-01-05 09:00 x",
		"2027-01-05T08:30 x":     "2027-01-05 08:30 x",
		"in 3h":                  "2026-12-22 17:10 ",
	} {
		got, rest, err := ParseWhen(in, now)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if s := got.Format("2006-01-02 15:04") + " " + rest; s != want {
			t.Errorf("%q = %q, want %q", in, s, want)
		}
	}
	for _, in := range []string{"", "soon x", "in x", "in 5 years", "today x", "13pm x", "25:00 x", "9 x", "2026-12-01 09:00 x", "2028-01-01 x", "today 9:00 x"} {
		if _, _, err := ParseWhen(in, now); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
}

func TestQuoteFlow(t *testing.T) {
	m, _ := newTestModel(t)
	m.focus = FocusMessages
	m.msgCursor = 0 // alice's "Hello **world**"
	m.Update(runes("Q"))
	if m.quoting == nil || m.quoting.ID != 10 || m.focus != FocusComposer {
		t.Fatalf("Q: quoting=%v focus=%v", m.quoting, m.focus)
	}
	label := ansi.Strip(m.renderComposer(100))
	if !strings.Contains(label, "Quoting Alice: Hello **world**") || !strings.Contains(label, "Esc to cancel") {
		t.Fatalf("composer:\n%s", label)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.quoting != nil || !strings.Contains(m.flash, "Quote cancelled") {
		t.Fatalf("esc: %v %q", m.quoting, m.flash)
	}
	// /quote no longer guesses a message.
	m.composer.SetValue("/quote The quote")
	m.submitComposer()
	if m.quoting != nil || !strings.Contains(m.flash, "press Q") {
		t.Fatalf("/quote: %q", m.flash)
	}
	// Undecryptable messages can't be quoted.
	if m.startQuote(&client.Message{ID: 5, Author: "bob", Err: errors.New("no key")}); m.quoting != nil {
		t.Fatal("quoted an undecryptable message")
	}
}

func TestSidebarEditingKeys(t *testing.T) {
	m, _ := newTestModel(t)
	m.relayout()
	m.focus = FocusSidebar
	m.sideCursor = 1 // ops
	m.Update(runes("f"))
	if !m.isFavourite(2) || m.channels[0].ID != 2 || m.sideCursor != 0 {
		t.Fatalf("f: fav=%v order=%v cursor=%d", m.isFavourite(2), m.channels, m.sideCursor)
	}
	// Sections overlay: new section through the prompt.
	m.Update(runes("S"))
	if m.overlay != OverlaySections {
		t.Fatal("S didn't open sections")
	}
	m.Update(runes("n"))
	for _, r := range "Projects" {
		m.Update(runes(string(r)))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.prefs.Sections) != 2 || m.prefs.Sections[1].Name != "Projects" || m.prompt != "" {
		t.Fatalf("new section: %+v prompt=%q", m.prefs.Sections, m.prompt)
	}
	proj := m.prefs.Sections[1].ID
	m.modalCursor = 1
	m.Update(runes("s"))
	if m.prefs.Section(proj).Sort != client.SortAlpha {
		t.Fatal("s didn't sort A–Z")
	}
	m.Update(runes("s"))
	m.Update(runes("s"))
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone {
		t.Fatal("esc didn't close")
	}

	// Move general (now second) into Projects with m.
	m.focus = FocusSidebar
	m.sideCursor = 1
	m.Update(runes("m"))
	if m.overlay != OverlayMove {
		t.Fatal("m didn't open move")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.prefs.SectionOf(1) != proj || m.overlay != OverlayNone {
		t.Fatalf("move: section=%q", m.prefs.SectionOf(1))
	}
	// Reorder in a manual section: ops after general, then ops up again.
	m.changeSidebar(client.PlaceChannel(2, proj))
	m.focus = FocusSidebar
	for i, ch := range m.channels {
		if ch.ID == 2 {
			m.sideCursor = i
		}
	}
	m.Update(runes("K"))
	if s := m.prefs.Section(proj); len(s.Channels) != 2 || s.Channels[0] != 2 || m.channels[m.sideCursor].ID != 2 {
		t.Fatalf("K: %v cursor on %d", s.Channels, m.channels[m.sideCursor].ID)
	}
	side := ansi.Strip(m.renderSidebar(30, 20))
	if !strings.Contains(side, "PROJECTS") || strings.Index(side, "ops") > strings.Index(side, "general") {
		t.Fatalf("sidebar:\n%s", side)
	}
	// A sorted section can't be reordered by hand.
	m.changeSidebar(client.SortSection(proj, client.SortAlpha))
	m.Update(runes("J"))
	if !strings.Contains(m.flash, "sorted A–Z") {
		t.Fatalf("J in a sorted section: %q", m.flash)
	}
	// Delete asks first.
	m.openSectionsOverlay()
	m.modalCursor = 1
	m.Update(runes("d"))
	if m.prefs.Section(proj) == nil || !strings.Contains(m.flash, "Press d again") {
		t.Fatal("deleted without asking")
	}
	m.Update(runes("d"))
	if m.prefs.Section(proj) != nil || m.prefs.SectionOf(1) != "" {
		t.Fatal("not deleted")
	}
}

func TestScheduledListKeys(t *testing.T) {
	m, _ := newTestModel(t)
	s := &client.Scheduled{ID: 7, Channel: 1, SendAt: time.Now().Add(2 * time.Hour), Status: "pending", Text: "draft", Editable: true}
	m.overlay = OverlayScheduled
	m.scheduled = []*client.Scheduled{s}
	m.Update(runes("x"))
	if !strings.Contains(m.flash, "Press x again") || m.confirmSched != 7 {
		t.Fatalf("x: %q", m.flash)
	}
	m.Update(runes("j")) // anything else forgets the confirmation
	if m.confirmSched != 0 {
		t.Fatal("confirmation kept")
	}
	m.Update(runes("r"))
	if m.prompt != "reschedule" {
		t.Fatal("r didn't prompt")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.prompt != "" || m.overlay != OverlayScheduled {
		t.Fatal("esc should leave the prompt only")
	}
	m.Update(runes("e"))
	if m.editingSched != s || m.composer.Value() != "draft" || m.overlay != OverlayNone {
		t.Fatalf("e: %v %q", m.editingSched, m.composer.Value())
	}
	if l := ansi.Strip(m.renderComposer(100)); !strings.Contains(l, "Editing the message scheduled for") {
		t.Fatalf("composer:\n%s", l)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.editingSched != nil {
		t.Fatal("esc didn't cancel the edit")
	}
	// /schedule explains itself.
	m.composer.SetValue("/schedule soon hello")
	m.submitComposer()
	if !strings.Contains(m.flash, "can't read") {
		t.Fatalf("flash = %q", m.flash)
	}
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
