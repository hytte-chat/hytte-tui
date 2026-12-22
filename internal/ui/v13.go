package ui

// hytte 1.3 features: quote-replies and forwards, voice messages (render),
// favourites from the synced sidebar layout, user-group mentions, bot slash
// commands with ephemeral replies, bot buttons as numbered actions (/act N)
// and the scheduled-messages view.

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte-tui/internal/theme"
	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

type evEphemeral struct{ e *client.Ephemeral }
type evPrefs struct{ prefs *client.SidebarPrefs }
type evGroupsChanged struct{}
type evBotCommandsChanged struct{}

type scheduledLoadedMsg struct {
	items []*client.Scheduled
	err   error
}

// ephemeralNote is a bot reply only this account sees (not stored), or the
// local echo of a command we sent.
type ephemeralNote struct {
	channel int64
	parent  int
	from    string
	text    string
	mine    bool
}

const maxEphemeralPerConv = 3

// ── Favourites ──────────────────────────────────────────────────────────────

// orderFavourites moves favourites to the front, in the order of favs.
func orderFavourites(chs []client.Channel, favs []int64) []client.Channel {
	if len(favs) == 0 {
		return chs
	}
	pos := make(map[int64]int, len(favs))
	for i, id := range favs {
		pos[id] = i
	}
	out := append([]client.Channel(nil), chs...)
	sort.SliceStable(out, func(i, j int) bool {
		pi, fi := pos[out[i].ID]
		pj, fj := pos[out[j].ID]
		if fi != fj {
			return fi
		}
		return fi && pi < pj
	})
	return out
}

func (m *Model) isFavourite(id int64) bool { return m.favSet[id] }

func (m *Model) setFavourites(p *client.SidebarPrefs) {
	m.favs = p.Favourites()
	m.favSet = make(map[int64]bool, len(m.favs))
	for _, id := range m.favs {
		m.favSet[id] = true
	}
	activeID := m.activeCh
	m.refreshFromClient()
	m.activeCh = activeID
}

func (m *Model) loadPrefsCmd() tea.Cmd {
	c := m.client
	if c == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		p, err := c.SidebarPrefs(ctx)
		if err != nil {
			return nil
		}
		return evPrefs{prefs: p}
	}
}

// sidebarSection names the sidebar group of a conversation.
func (m *Model) sidebarSection(ch client.Channel) string {
	switch {
	case m.isFavourite(ch.ID):
		return "FAVOURITES"
	case ch.Kind == client.KindDM || ch.Kind == client.KindGroup:
		return "DIRECT MESSAGES"
	default:
		return "CHANNELS"
	}
}

// ── User groups ─────────────────────────────────────────────────────────────

func (m *Model) refreshGroups() {
	if m.client == nil {
		return
	}
	m.groups = nil
	m.myGroups = nil
	for _, g := range m.client.Groups() {
		g.Handle = render.SanitizeInline(g.Handle)
		g.Name = render.SanitizeInline(g.Name)
		g.Description = render.SanitizeInline(g.Description)
		m.groups = append(m.groups, g)
		for _, mem := range g.Members {
			if strings.EqualFold(mem, m.me()) {
				m.myGroups = append(m.myGroups, strings.ToLower(g.Handle))
				break
			}
		}
	}
}

var mentionRE = regexp.MustCompile(`(?i)(^|[^\w@])@([a-z0-9_-]{1,32})\b`)

// MentionsMe reports whether text mentions me directly, through @channel,
// @all or @here, or through one of my user groups (handles, lower case).
func MentionsMe(text, me string, myGroups []string) bool {
	if text == "" || me == "" {
		return false
	}
	for _, mm := range mentionRE.FindAllStringSubmatch(text, -1) {
		who := strings.ToLower(mm[2])
		if who == strings.ToLower(me) || who == "channel" || who == "all" || who == "here" {
			return true
		}
		for _, g := range myGroups {
			if who == g {
				return true
			}
		}
	}
	return false
}

// groupCompletions offers user groups for an "@" token.
func groupCompletions(text string, groups []client.Group, start int) []Completion {
	idx := strings.LastIndexAny(text, " \t\n\r")
	tok := text[idx+1:]
	if len(tok) < 2 || tok[0] != '@' {
		return nil
	}
	q := strings.ToLower(tok[1:])
	var out []Completion
	for _, g := range groups {
		h := strings.ToLower(g.Handle)
		if strings.HasPrefix(h, q) || strings.Contains(strings.ToLower(g.Name), q) {
			out = append(out, Completion{
				Kind: "group", Start: idx + 1, Insert: "@" + g.Handle + " ",
				Display: fmt.Sprintf("@%s (%s · %d)", g.Handle, g.Name, len(g.Members)),
			})
		}
	}
	return out
}

// ── Bot slash commands ──────────────────────────────────────────────────────

// BotCmd is a bot command offered in a conversation. Label is "/name", or
// "/name@bot" when the name clashes with a built-in or another bot's command.
type BotCmd struct {
	Bot, Name, Description, Usage, Label string
}

// IndexBotCommands lists the commands of the bots here.
func IndexBotCommands(byBot map[string][]client.BotCommand, here []string, builtins []string) []BotCmd {
	count := map[string]int{}
	var out []BotCmd
	for _, bot := range here {
		for _, c := range byBot[bot] {
			name := strings.ToLower(render.SanitizeInline(c.Name))
			if !botCmdName.MatchString(name) {
				continue
			}
			count[name]++
			out = append(out, BotCmd{
				Bot: render.SanitizeInline(bot), Name: name,
				Description: render.SanitizeInline(c.Description), Usage: render.SanitizeInline(c.Usage),
			})
		}
	}
	builtin := map[string]bool{}
	for _, b := range builtins {
		builtin[b] = true
	}
	for i := range out {
		out[i].Label = "/" + out[i].Name
		if count[out[i].Name] > 1 || builtin[out[i].Name] {
			out[i].Label += "@" + out[i].Bot
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Bot < out[j].Bot
	})
	return out
}

var (
	botCmdName = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	botCmdLine = regexp.MustCompile(`(?is)^/([a-z0-9_-]{1,32})(?:@([a-z0-9_.-]{1,64}))?(?:\s+(.*))?$`)
)

// ResolveBotCommand matches a composer line against cmds. ok is false when
// it isn't a bot command (send it as text); errText explains an ambiguous
// or unknown /name@bot.
func ResolveBotCommand(raw string, cmds []BotCmd) (cmd BotCmd, args string, ok bool, errText string) {
	mm := botCmdLine.FindStringSubmatch(strings.TrimSpace(raw))
	if mm == nil {
		return BotCmd{}, "", false, ""
	}
	name, bot := strings.ToLower(mm[1]), strings.ToLower(mm[2])
	var hits []BotCmd
	for _, c := range cmds {
		if c.Name == name && (bot == "" || strings.ToLower(c.Bot) == bot) {
			hits = append(hits, c)
		}
	}
	switch {
	case len(hits) == 1:
		return hits[0], strings.TrimSpace(mm[3]), true, ""
	case len(hits) > 1:
		var alts []string
		for _, h := range hits {
			alts = append(alts, "/"+h.Name+"@"+h.Bot)
		}
		return BotCmd{}, "", false, "Several bots here have /" + name + ": use " + strings.Join(alts, " or ")
	case bot != "":
		return BotCmd{}, "", false, "@" + bot + " has no /" + name + " command here"
	}
	return BotCmd{}, "", false, ""
}

// builtinSlash are hytte-tui's own commands (ParseSlashCommand).
var builtinSlash = []string{
	"upload", "download", "play", "open", "poll", "dm", "verify", "approve", "react", "search", "jump",
	"help", "logout", "quit", "act", "scheduled", "dismiss", "quote",
}

// commandsHere lists bot commands for the conversation the composer targets.
func (m *Model) commandsHere() []BotCmd {
	if m.client == nil || m.activeCh == 0 {
		return nil
	}
	return IndexBotCommands(m.client.BotCommands(), m.client.BotsIn(m.activeCh), builtinSlash)
}

// slashCompletions offers built-in and bot commands for "/…" at the start.
func slashCompletions(text string, cmds []BotCmd, limit int) []Completion {
	if !strings.HasPrefix(text, "/") || strings.ContainsAny(text, " \t\n") {
		return nil
	}
	q := strings.ToLower(text[1:])
	var out []Completion
	for _, c := range cmds {
		if strings.HasPrefix(strings.ToLower(c.Label[1:]), q) {
			d := c.Label
			if c.Usage != "" {
				d += " " + c.Usage
			}
			if c.Description != "" {
				d += " — " + c.Description
			}
			out = append(out, Completion{Kind: "command", Start: 0, Insert: c.Label + " ", Display: d + " (" + c.Bot + ")"})
		}
	}
	for _, b := range builtinSlash {
		if strings.HasPrefix(b, q) {
			out = append(out, Completion{Kind: "command", Start: 0, Insert: "/" + b + " ", Display: "/" + b})
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (m *Model) runBotCommandCmd(cmd BotCmd, args string, channel int64, parent int) tea.Cmd {
	c := m.client
	m.addEphemeral(ephemeralNote{channel: channel, parent: parent, from: cmd.Bot, mine: true,
		text: strings.TrimSpace("/" + cmd.Name + " " + args)})
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := c.RunCommand(ctx, cmd.Bot, channel, parent, cmd.Name, args); err != nil {
			return actionResultMsg{err: err}
		}
		return nil
	}
}

func (m *Model) addEphemeral(e ephemeralNote) {
	m.ephemerals = append(m.ephemerals, e)
	var same []int
	for i, x := range m.ephemerals {
		if x.channel == e.channel && x.parent == e.parent {
			same = append(same, i)
		}
	}
	if len(same) > maxEphemeralPerConv {
		drop := same[0]
		m.ephemerals = append(m.ephemerals[:drop], m.ephemerals[drop+1:]...)
	}
}

// composerConv is the conversation (channel, thread root) the composer posts to.
func (m *Model) composerConv() (int64, int) {
	if m.composerTargetsThread() {
		return m.threadCh, m.threadRoot.ID
	}
	return m.activeCh, 0
}

func (m *Model) dismissEphemerals() int {
	ch, parent := m.composerConv()
	kept := m.ephemerals[:0]
	n := 0
	for _, e := range m.ephemerals {
		if e.channel == ch && e.parent == parent {
			n++
			continue
		}
		kept = append(kept, e)
	}
	m.ephemerals = kept
	return n
}

func (m *Model) renderEphemerals(width int) string {
	ch, parent := m.composerConv()
	var lines []string
	for _, e := range m.ephemerals {
		if e.channel != ch || e.parent != parent {
			continue
		}
		var head string
		if e.mine {
			head = "You sent a command to " + e.from
		} else {
			head = e.from + " " + m.styles.BotBadge.Render("BOT")
		}
		lines = append(lines, m.styles.MsgTimestamp.Render("  🤖 "+head+" · only visible to you (/dismiss)"))
		body := e.text
		if !e.mine {
			body = strings.TrimRight(m.md.Render(e.text, width-6), "\n")
		}
		for _, l := range strings.Split(body, "\n") {
			lines = append(lines, "  "+m.styles.MsgThreadLink.Render("┊ ")+l)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n"))
}

// ── Bot buttons (/act N) ────────────────────────────────────────────────────

// UIAction is one numbered action of a bot message: a button, or an option
// of its select.
type UIAction struct {
	ID, Value, Label, Style, Confirm string
}

// UIActions numbers a bot message's buttons, then its select's options.
func UIActions(ui *e2e.UI) []UIAction {
	if ui == nil {
		return nil
	}
	var out []UIAction
	for _, b := range ui.Buttons {
		out = append(out, UIAction{ID: b.ID, Label: b.Label, Style: b.Style, Confirm: b.Confirm})
	}
	if s := ui.Select; s != nil {
		for _, o := range s.Options {
			label := o.Label
			if label == "" {
				label = o.Value
			}
			out = append(out, UIAction{ID: s.ID, Value: o.Value, Label: label})
		}
	}
	return out
}

func (m *Model) formatUI(ui *e2e.UI, width int) string {
	acts := UIActions(ui)
	if len(acts) == 0 {
		return ""
	}
	var chips []string
	nButtons := len(ui.Buttons)
	for i, a := range acts {
		if i == nButtons && ui.Select != nil {
			ph := ui.Select.Placeholder
			if ph == "" {
				ph = "Choose"
			}
			chips = append(chips, m.styles.MsgTimestamp.Render(strings.TrimSuffix(ph, "…")+":"))
		}
		st := lipgloss.NewStyle().Foreground(theme.Snow1)
		switch a.Style {
		case "primary":
			st = st.Foreground(theme.Frost1).Bold(true)
		case "danger":
			st = st.Foreground(theme.Red)
		}
		chips = append(chips, st.Render(fmt.Sprintf("[%d %s]", i+1, a.Label)))
	}
	line := strings.Join(chips, " ")
	hint := m.styles.MsgTimestamp.Render("  /act N or 1–9")
	return lipgloss.NewStyle().Width(width).Render(line + hint)
}

// actOn runs action n (1-based) of message msg; one with a confirmation
// asks first: the same action again within 15 s confirms it.
func (m *Model) actOn(msg *client.Message, n int) tea.Cmd {
	acts := UIActions(msg.UI)
	if msg.UI == nil || n < 1 || n > len(acts) {
		return m.setFlash("The selected message has no action "+fmt.Sprint(n), true)
	}
	a := acts[n-1]
	if a.Confirm != "" && !(m.pendingAct.msg == msg.ID && m.pendingAct.n == n && time.Now().Before(m.pendingAct.until)) {
		m.pendingAct.msg, m.pendingAct.n, m.pendingAct.until = msg.ID, n, time.Now().Add(15*time.Second)
		return m.setFlash(a.Confirm+fmt.Sprintf(" — repeat action %d to confirm", n), true)
	}
	m.pendingAct.msg = 0
	c := m.client
	return tea.Batch(m.setFlash(a.Label+" → "+msg.Author, false), func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := c.Interact(ctx, msg, a.ID, a.Value); err != nil {
			return actionResultMsg{err: err}
		}
		return nil
	})
}

// ── Quotes and forwards ─────────────────────────────────────────────────────

func (m *Model) formatQuote(msg *client.Message, width int) string {
	q := msg.Quote
	if q == nil {
		return ""
	}
	text := q.X
	// Prefer the real message when it is loaded from this conversation.
	if real := m.findMessage(msg.Channel, q.ID); real != nil && real.Err == nil {
		text = real.Text
		if real.Forward != nil {
			text = real.Forward.T
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		text = "(message)"
	}
	line := "│ @" + q.A + ": " + truncateStr(text, max(10, width-len(q.A)-6))
	return m.styles.MsgTimestamp.Render(line)
}

func (m *Model) formatForward(msg *client.Message, width int) []string {
	f := msg.Forward
	var parts []string
	if f.C != "" {
		if md := m.md.Render(f.C, width); md != "" {
			parts = append(parts, md)
		}
	}
	head := "↪ Forwarded from @" + f.A
	if f.From != "" {
		head += " · " + f.From
	}
	if f.TS > 0 {
		head += " · " + time.UnixMilli(f.TS).Local().Format("Jan 2 15:04")
	}
	parts = append(parts, m.styles.MsgThreadLink.Render(head))
	body := strings.TrimRight(m.md.Render(f.T, max(10, width-2)), "\n")
	var quoted []string
	for _, l := range strings.Split(body, "\n") {
		quoted = append(quoted, m.styles.MsgTimestamp.Render("│ ")+l)
	}
	return append(parts, strings.Join(quoted, "\n"))
}

// ── Scheduled messages ──────────────────────────────────────────────────────

func (m *Model) loadScheduledCmd() tea.Cmd {
	c := m.client
	if c == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		items, err := c.ListScheduled(ctx)
		for _, it := range items {
			it.Text = render.SanitizeText(it.Text)
			it.Error = render.SanitizeInline(it.Error)
		}
		return scheduledLoadedMsg{items: items, err: err}
	}
}

func (m *Model) cancelScheduledCmd(id int64) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := c.CancelScheduled(ctx, id); err != nil {
			return scheduledLoadedMsg{err: err}
		}
		items, err := c.ListScheduled(ctx)
		for _, it := range items {
			it.Text = render.SanitizeText(it.Text)
			it.Error = render.SanitizeInline(it.Error)
		}
		return scheduledLoadedMsg{items: items, err: err}
	}
}

func (m *Model) renderScheduledOverlay(boxW int) string {
	lines := []string{m.styles.ModalTitle.Render("Scheduled messages  (↑/↓ move · x cancel · Esc close)"), ""}
	if m.scheduled == nil {
		lines = append(lines, m.styles.MsgTimestamp.Render("  Loading…"))
	} else if len(m.scheduled) == 0 {
		lines = append(lines, m.styles.MsgTimestamp.Render("  No scheduled messages. Schedule them in the web app."))
	}
	for i, s := range m.scheduled {
		where := "#?"
		if ch, ok := m.channelByID(s.Channel); ok {
			where = ChannelLabel(ch, m.userByName, m.me())
		}
		if s.Parent > 0 {
			where += " (thread)"
		}
		status := ""
		switch s.Status {
		case "failed":
			status = " " + m.styles.MsgWarn.Render("✗ failed: "+s.Error)
		case "reencrypt":
			status = " " + m.styles.MsgTimestamp.Render("(re-encrypting)")
		}
		text := strings.Join(strings.Fields(s.Text), " ")
		if text == "" {
			text = "🔒 (can't be read on this device)"
		}
		row := fmt.Sprintf("%s · %s%s\n   %s", s.SendAt.Local().Format("Mon Jan 2 15:04"), where, status, truncateStr(text, boxW-10))
		if i == m.modalCursor {
			lines = append(lines, m.styles.ModalSelected.Width(boxW-6).Render(row))
		} else {
			lines = append(lines, m.styles.ModalItem.Width(boxW-6).Render(row))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) handleScheduledKey(key string) tea.Cmd {
	switch key {
	case "up", "k":
		if m.modalCursor > 0 {
			m.modalCursor--
		}
	case "down", "j":
		if m.modalCursor < len(m.scheduled)-1 {
			m.modalCursor++
		}
	case "x", "delete", "d":
		if m.modalCursor >= 0 && m.modalCursor < len(m.scheduled) {
			return m.cancelScheduledCmd(m.scheduled[m.modalCursor].ID)
		}
	case "q", "enter":
		m.closeOverlay()
	}
	return nil
}
