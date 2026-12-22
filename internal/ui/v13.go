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
	items  []*client.Scheduled
	err    error
	reload bool // after a change: keep the cursor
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
	"help", "logout", "quit", "act", "scheduled", "schedule", "dismiss", "quote",
	"fav", "move", "sections",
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

const quoteHint = "To quote a message: Esc, select it with j/k, press Q, then type your reply"

// startQuote puts the composer into quote-reply mode for msg.
func (m *Model) startQuote(msg *client.Message) tea.Cmd {
	if msg == nil {
		return m.setFlash("Select a message to quote first", true)
	}
	if msg.Err != nil || client.QuoteOf(msg) == nil {
		return m.setFlash("This message can't be quoted", true)
	}
	m.quoting = msg
	m.editingMsg = nil
	m.editingSched = nil
	m.focus = FocusComposer
	return m.composer.Focus()
}

func (m *Model) sendQuoteCmd(text string) tea.Cmd {
	q := m.quoting
	m.quoting = nil
	if q == nil || m.client == nil {
		return nil
	}
	ch, parent := m.composerConv()
	if q.Channel != ch {
		return m.setFlash("The quoted message is in another conversation", true)
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := c.SendQuote(ctx, ch, parent, text, q); err != nil {
			return actionResultMsg{err: err}
		}
		return nil
	}
}

// quoteLabel is the composer line shown while quoting.
func (m *Model) quoteLabel(width int) string {
	q := m.quoting
	author := q.Author
	if u, ok := m.userByName[q.Author]; ok {
		author = u.DisplayName()
	}
	text := q.Text
	if q.Forward != nil {
		text = q.Forward.T
	}
	if text == "" && len(q.Attachments) > 0 {
		text = "📎 " + q.Attachments[0].Name
	}
	text = strings.Join(strings.Fields(text), " ")
	return truncateStr("❝ Quoting "+author+": "+text, max(20, width-24)) + "  (Esc to cancel)"
}
