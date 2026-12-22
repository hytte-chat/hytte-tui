package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

func TestOrderFavourites(t *testing.T) {
	chs := []client.Channel{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
	got := orderFavourites(chs, []int64{4, 2, 99})
	var ids []int64
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	if want := []int64{4, 2, 1, 3}; !equalIDs(ids, want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	if got := orderFavourites(chs, nil); got[0].ID != 1 {
		t.Fatal("no favourites changed the order")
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
	if comp := slashCompletions("/sch", cmds, 6); len(comp) != 1 || comp[0].Insert != "/scheduled " {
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
	m.favs = []int64{2}
	m.favSet = map[int64]bool{2: true}
	m.channels = orderFavourites(m.channels, m.favs)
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
	m.handleScheduledKey("down")
	if m.modalCursor != 1 {
		t.Fatal("cursor didn't move")
	}
	m.handleScheduledKey("q")
	if m.overlay != OverlayNone {
		t.Fatal("q didn't close")
	}
}
