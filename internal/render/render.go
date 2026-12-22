// Package render formats decrypted hytte messages for the terminal:
// Nord-styled Markdown & syntax-highlighted code blocks via Glamour,
// :shortcode: emoji replacement, hytte permalink/jump-mark parsing,
// encrypted polls, reactions, and attachment cards.
package render

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"

	"hyttechat.com/hytte-tui/internal/media"
	"hyttechat.com/hytte-tui/internal/theme"
	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

// EmojiEntry pairs a shortcode (without colons) with its Unicode glyph.
type EmojiEntry struct {
	Code  string
	Glyph string
}

// CommonEmoji is a fast built-in catalog used for :shortcode: rendering and
// composer autocomplete.
var CommonEmoji = []EmojiEntry{
	{"100", "💯"}, {"alert", "🚨"}, {"angry", "😠"}, {"applause", "👏"}, {"art", "🎨"},
	{"bell", "🔔"}, {"book", "📖"}, {"bookmark", "🔖"}, {"boom", "💥"}, {"bug", "🐛"},
	{"bulb", "💡"}, {"cabin", "🏡"}, {"calendar", "📅"}, {"camera", "📷"}, {"check", "✅"},
	{"clap", "👏"}, {"clock", "🕒"}, {"coffee", "☕"}, {"computer", "💻"}, {"confetti", "🎊"},
	{"cool", "😎"}, {"cry", "😢"}, {"deploy", "🚀"}, {"done", "✅"}, {"eyes", "👀"},
	{"fire", "🔥"}, {"flag", "🚩"}, {"gear", "⚙️"}, {"gem", "💎"}, {"gift", "🎁"},
	{"globe", "🌍"}, {"grin", "😁"}, {"hammer", "🔨"}, {"handshake", "🤝"}, {"heart", "❤️"},
	{"house", "🏠"}, {"hourglass", "⏳"}, {"hug", "🤗"}, {"info", "ℹ️"}, {"joy", "😂"},
	{"key", "🔑"}, {"laugh", "😆"}, {"leaf", "🍃"}, {"lightning", "⚡"}, {"link", "🔗"},
	{"lock", "🔒"}, {"log", "🪵"}, {"mail", "✉️"}, {"memo", "📝"}, {"mic", "🎙️"},
	{"mindblown", "🤯"}, {"money", "💰"}, {"moon", "🌙"}, {"mountain", "🏔️"}, {"music", "🎵"},
	{"new", "🆕"}, {"no", "❌"}, {"ok", "👌"}, {"package", "📦"}, {"paperclip", "📎"},
	{"party", "🎉"}, {"pencil", "✏️"}, {"phone", "📱"}, {"pin", "📌"}, {"pine", "🌲"},
	{"pizza", "🍕"}, {"plus1", "👍"}, {"minus1", "👎"}, {"poop", "💩"}, {"pray", "🙏"},
	{"question", "❓"}, {"rainbow", "🌈"}, {"ramen", "🍜"}, {"recycle", "♻️"}, {"robot", "🤖"},
	{"rocket", "🚀"}, {"sad", "😞"}, {"salute", "🫡"}, {"search", "🔍"}, {"shield", "🛡️"},
	{"ship", "🚢"}, {"shrug", "🤷"}, {"skull", "💀"}, {"sleep", "😴"}, {"smile", "😄"},
	{"snow", "❄️"}, {"sparkles", "✨"}, {"star", "⭐"}, {"stop", "🛑"}, {"sun", "☀️"},
	{"taco", "🌮"}, {"tada", "🎉"}, {"tea", "🍵"}, {"thinking", "🤔"}, {"thumbsdown", "👎"},
	{"thumbsup", "👍"}, {"tools", "🛠️"}, {"trash", "🗑️"}, {"tree", "🌲"}, {"trophy", "🏆"},
	{"unlock", "🔓"}, {"up", "⬆️"}, {"warning", "⚠️"}, {"wave", "👋"}, {"white_check_mark", "✅"},
	{"wink", "😉"}, {"wrench", "🔧"}, {"x", "❌"}, {"zap", "⚡"}, {"zzz", "💤"},
}

var emojiByCode = func() map[string]string {
	m := make(map[string]string, len(CommonEmoji))
	for _, e := range CommonEmoji {
		m[e.Code] = e.Glyph
	}
	return m
}()

var shortcodeRE = regexp.MustCompile(`:([a-z0-9_+-]{1,32}):`)

// ReplaceShortcodes expands known :shortcode: tokens outside fenced/inline code.
func ReplaceShortcodes(s string) string {
	if !strings.Contains(s, ":") {
		return s
	}
	// Preserve fenced code blocks untouched.
	parts := strings.Split(s, "```")
	for i := 0; i < len(parts); i += 2 {
		inline := strings.Split(parts[i], "`")
		for j := 0; j < len(inline); j += 2 {
			inline[j] = shortcodeRE.ReplaceAllStringFunc(inline[j], func(tok string) string {
				code := strings.ToLower(tok[1 : len(tok)-1])
				if g, ok := emojiByCode[code]; ok {
					return g
				}
				return tok
			})
		}
		parts[i] = strings.Join(inline, "`")
	}
	return strings.Join(parts, "```")
}

// MatchEmoji returns emoji shortcodes matching prefix (or containing it), up to limit.
func MatchEmoji(query string, limit int) []EmojiEntry {
	q := strings.ToLower(strings.TrimPrefix(query, ":"))
	var prefix, sub []EmojiEntry
	for _, e := range CommonEmoji {
		if q == "" || strings.HasPrefix(e.Code, q) {
			prefix = append(prefix, e)
		} else if strings.Contains(e.Code, q) {
			sub = append(sub, e)
		}
	}
	out := append(prefix, sub...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ── Permalinks & Jump Marks ─────────────────────────────────────────────────

// PermalinkRef identifies a message referenced by a canonical hytte fragment URL.
type PermalinkRef struct {
	Channel int64
	Parent  int
	ID      int
	Raw     string
}

var (
	hashRefRE = regexp.MustCompile(`^#/?c/(\d+)(?:/t/(\d+))?/m/(\d+)$`)
	urlRE     = regexp.MustCompile(`https?://[^\s<>()]+`)
	mdLinkRE  = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^\s)]+)\)`)
)

// OSC8Link wraps label in an OSC 8 terminal hyperlink pointing to targetURL,
// styled with Nord Frost underline. Control bytes are stripped from targetURL
// to prevent escape sequence injection, and the label is sanitized.
func OSC8Link(targetURL, label string) string {
	label = SanitizeInline(label)
	cleanURL := sanitizeOSC8URL(targetURL)
	if cleanURL == "" {
		return label
	}
	styled := lipgloss.NewStyle().Foreground(theme.Frost1).Underline(true).Render(label)
	return "\x1b]8;;" + cleanURL + "\x1b\\" + styled + "\x1b]8;;\x1b\\"
}

func sanitizeOSC8URL(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || isBidiControl(r) || r == utf8.RuneError {
			continue
		}
		b.WriteRune(r)
	}
	s := b.String()
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		return ""
	}
	return s
}

func trimTrailingURLPunct(raw string) (cleaned, trailing string) {
	end := len(raw)
	for end > 0 {
		switch raw[end-1] {
		case '.', ',', ';', ':', '!', '?', ')', ']':
			end--
		default:
			return raw[:end], raw[end:]
		}
	}
	return raw, ""
}

// shortLinkLabel turns a potentially very long URL into a single-line compact
// display label (e.g. "github.com/hytte-chat/hytte/pull/42…") that never wraps
// across multiple terminal lines.
func shortLinkLabel(rawURL string, maxWidth int) string {
	if maxWidth < 16 {
		maxWidth = 16
	}
	if maxWidth > 54 {
		maxWidth = 54
	}
	s := strings.TrimPrefix(strings.TrimPrefix(rawURL, "https://"), "http://")
	s = strings.TrimRight(s, "/")
	if s == "" {
		s = rawURL
	}
	return truncateRunes(s, maxWidth)
}

// ExtractLinks returns all unique http(s) URLs in text outside code blocks.
func ExtractLinks(text string) []string {
	if !strings.Contains(text, "http://") && !strings.Contains(text, "https://") {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		u, _ = trimTrailingURLPunct(u)
		u = sanitizeOSC8URL(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	parts := strings.Split(text, "```")
	for i := 0; i < len(parts); i += 2 {
		inline := strings.Split(parts[i], "`")
		for j := 0; j < len(inline); j += 2 {
			seg := mdLinkRE.ReplaceAllStringFunc(inline[j], func(m string) string {
				if sub := mdLinkRE.FindStringSubmatch(m); len(sub) == 3 {
					add(sub[2])
				}
				return " "
			})
			for _, u := range urlRE.FindAllString(seg, -1) {
				add(u)
			}
		}
	}
	return out
}

type linkPlaceholder struct {
	token string
	out   string
}

// stashLinks replaces Markdown links and bare URLs outside code blocks with
// width-matched ASCII tokens so Glamour wraps around them cleanly, then
// restores each token as a single-line OSC 8 hyperlink with the full intact URL.
func stashLinks(text string, width int) (string, []linkPlaceholder) {
	if !strings.Contains(text, "http://") && !strings.Contains(text, "https://") {
		return text, nil
	}
	maxLabel := width - 4
	if maxLabel < 18 {
		maxLabel = 18
	}
	if maxLabel > 54 {
		maxLabel = 54
	}
	var links []linkPlaceholder
	makeToken := func(fullURL, label string) string {
		clean := sanitizeOSC8URL(fullURL)
		if clean == "" {
			return label
		}
		lbl := truncateRunes(strings.TrimSpace(label), maxLabel)
		if lbl == "" {
			lbl = shortLinkLabel(clean, maxLabel)
		}
		prefix := fmt.Sprintf("HYTLNK%02d", len(links))
		targetLen := len([]rune(lbl))
		if targetLen < len(prefix)+1 {
			targetLen = len(prefix) + 1
		}
		tok := prefix + strings.Repeat("Z", targetLen-len(prefix))
		links = append(links, linkPlaceholder{
			token: tok,
			out:   OSC8Link(clean, lbl),
		})
		return tok
	}

	parts := strings.Split(text, "```")
	for i := 0; i < len(parts); i += 2 {
		inline := strings.Split(parts[i], "`")
		for j := 0; j < len(inline); j += 2 {
			seg := mdLinkRE.ReplaceAllStringFunc(inline[j], func(m string) string {
				sub := mdLinkRE.FindStringSubmatch(m)
				if len(sub) != 3 {
					return m
				}
				return makeToken(sub[2], sub[1])
			})
			seg = urlRE.ReplaceAllStringFunc(seg, func(m string) string {
				clean, trail := trimTrailingURLPunct(m)
				return makeToken(clean, shortLinkLabel(clean, maxLabel)) + trail
			})
			inline[j] = seg
		}
		parts[i] = strings.Join(inline, "`")
	}
	return strings.Join(parts, "```"), links
}

// BuildPermalink builds a canonical hytte fragment permalink matching refs.js.
func BuildPermalink(serverBase string, channelID int64, msgID, parentID int) string {
	base := strings.TrimRight(strings.TrimSpace(serverBase), "/")
	if parentID > 0 {
		return fmt.Sprintf("%s/#c/%d/t/%d/m/%d", base, channelID, parentID, msgID)
	}
	return fmt.Sprintf("%s/#c/%d/m/%d", base, channelID, msgID)
}

// ParsePermalink parses a hytte permalink matching serverBase (or bare #c/... fragment).
func ParsePermalink(raw, serverBase string) (PermalinkRef, bool) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimRight(raw, ".,;:!?)")
	if strings.HasPrefix(raw, "#") {
		return parseHash(raw, raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Fragment == "" {
		return PermalinkRef{}, false
	}
	if serverBase != "" {
		b, err := url.Parse(serverBase)
		if err != nil || !strings.EqualFold(u.Scheme, b.Scheme) || !strings.EqualFold(u.Host, b.Host) {
			return PermalinkRef{}, false
		}
	}
	return parseHash("#"+u.Fragment, raw)
}

func parseHash(frag, raw string) (PermalinkRef, bool) {
	m := hashRefRE.FindStringSubmatch(frag)
	if m == nil {
		return PermalinkRef{}, false
	}
	ch, err1 := strconv.ParseInt(m[1], 10, 64)
	var parent int
	if m[2] != "" {
		p, err := strconv.Atoi(m[2])
		if err != nil || p <= 0 {
			return PermalinkRef{}, false
		}
		parent = p
	}
	id, err2 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || ch <= 0 || id <= 0 {
		return PermalinkRef{}, false
	}
	return PermalinkRef{Channel: ch, Parent: parent, ID: id, Raw: raw}, true
}

// ExtractPermalinks finds up to 3 unique same-server hytte permalinks in text
// outside fenced code blocks.
func ExtractPermalinks(text, serverBase string) []PermalinkRef {
	if !strings.Contains(text, "#") {
		return nil
	}
	seen := map[string]bool{}
	var out []PermalinkRef
	parts := strings.Split(text, "```")
	for i := 0; i < len(parts); i += 2 {
		for _, tok := range urlRE.FindAllString(parts[i], -1) {
			ref, ok := ParsePermalink(tok, serverBase)
			if !ok {
				continue
			}
			key := fmt.Sprintf("%d:%d:%d", ref.Channel, ref.Parent, ref.ID)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, ref)
			if len(out) >= 3 {
				return out
			}
		}
	}
	return out
}

// ── Nord Markdown Renderer (Glamour) ────────────────────────────────────────

// Markdown caches Glamour renderers per wrap width and rendered message output
// so Bubble Tea View() calls stay sub-millisecond while typing or scrolling.
type Markdown struct {
	mu        sync.Mutex
	renderers map[int]*glamour.TermRenderer
	cache     map[mdCacheKey]string
}

type mdCacheKey struct {
	width int
	text  string
}

const (
	maxCachedWidths  = 8
	maxCachedRenders = 1024
)

func strPtr(s string) *string { return &s }
func uintPtr(u uint) *uint    { return &u }
func boolPtr(b bool) *bool    { return &b }

func nordGlamourStyle() ansi.StyleConfig {
	st := styles.DarkStyleConfig
	st.Document.Margin = uintPtr(0)
	st.Document.BlockPrefix = ""
	st.Document.BlockSuffix = ""
	st.Document.Color = strPtr("#D8DEE9")
	st.Paragraph.BlockPrefix = ""
	st.Paragraph.BlockSuffix = ""
	st.Heading.Color = strPtr("#88C0D0")
	st.H1.BackgroundColor = nil
	st.H1.Color = strPtr("#88C0D0")
	st.H1.Prefix = "# "
	st.H1.Suffix = ""
	st.H2.Color = strPtr("#81A1C1")
	st.H3.Color = strPtr("#8FBCBB")
	st.BlockQuote.Color = strPtr("#81A1C1")
	st.BlockQuote.Indent = uintPtr(1)
	st.BlockQuote.IndentToken = strPtr("│ ")
	st.Link.Color = strPtr("#88C0D0")
	st.LinkText.Color = strPtr("#8FBCBB")
	st.Code.Color = strPtr("#EBCB8B")
	st.Code.BackgroundColor = strPtr("#3B4252")
	st.CodeBlock.Margin = uintPtr(1)
	st.CodeBlock.Theme = "nord"
	st.Strong.Color = strPtr("#ECEFF4")
	st.Strong.Bold = boolPtr(true)
	st.Emph.Italic = boolPtr(true)
	return st
}

// Render renders Markdown text wrapped to width columns, returning a cached
// result when (width, raw) has already been rendered.
func (m *Markdown) Render(raw string, width int) string {
	if width < 20 {
		width = 20
	}
	key := mdCacheKey{width: width, text: raw}
	m.mu.Lock()
	if m.cache != nil {
		if cached, ok := m.cache[key]; ok {
			m.mu.Unlock()
			return cached
		}
	}
	m.mu.Unlock()

	text := ReplaceShortcodes(strings.TrimSpace(SanitizeText(raw)))
	if text == "" {
		return ""
	}
	var result string
	// Fast path for plain single-line text with no markdown syntax.
	if !hasMarkdownSyntax(text) && len(text) < width {
		result = text
	} else {
		stashed, links := stashLinks(text, width)
		m.mu.Lock()
		if m.renderers == nil {
			m.renderers = make(map[int]*glamour.TermRenderer)
		}
		r := m.renderers[width]
		if r == nil {
			if len(m.renderers) >= maxCachedWidths {
				clear(m.renderers)
			}
			if nr, err := glamour.NewTermRenderer(
				glamour.WithStyles(nordGlamourStyle()),
				glamour.WithWordWrap(width),
			); err == nil {
				r = nr
				m.renderers[width] = r
			}
		}
		// TermRenderer holds internal buffers, so Render must run under the lock.
		var out string
		var err error
		if r != nil {
			out, err = r.Render(stashed)
		}
		m.mu.Unlock()

		if r == nil || err != nil {
			result = stashed
		} else {
			result = strings.TrimRight(out, "\n")
		}
		for _, lp := range links {
			result = strings.ReplaceAll(result, lp.token, lp.out)
		}
	}

	m.mu.Lock()
	if m.cache == nil {
		m.cache = make(map[mdCacheKey]string, 128)
	} else if len(m.cache) >= maxCachedRenders {
		clear(m.cache)
	}
	m.cache[key] = result
	m.mu.Unlock()

	return result
}

func hasMarkdownSyntax(s string) bool {
	for _, ch := range []string{"`", "*", "_", "~", "#", ">", "[", "http://", "https://", "\n", "- ", "1. ", "|"} {
		if strings.Contains(s, ch) {
			return true
		}
	}
	return false
}

// ── Message Sub-Blocks (Polls, Reactions, Attachments) ──────────────────────

// FormatPoll renders an encrypted poll with live percentage bars and vote counts.
func FormatPoll(st theme.Styles, p *e2e.PollPayload, ps *client.PollState, tallies map[string]int, myVotes map[string]bool, width int) string {
	if p == nil {
		return ""
	}
	var b strings.Builder
	status := "open"
	if ps != nil && ps.ClosedAt > 0 {
		status = "closed"
	}
	meta := []string{status}
	if p.Multi {
		meta = append(meta, "multi-choice")
	}
	if p.Anonymous {
		meta = append(meta, "anonymous")
	}
	totalVoters := 0
	if ps != nil {
		totalVoters = ps.TotalVoters
	}
	fmt.Fprintf(&b, "%s  %s\n",
		lipgloss.NewStyle().Foreground(theme.Snow2).Bold(true).Render("📊 "+SanitizeInline(p.Question)),
		lipgloss.NewStyle().Foreground(theme.Frost2).Render("("+strings.Join(meta, " · ")+")"),
	)

	totalVotes := 0
	for _, opt := range p.Options {
		totalVotes += tallies[opt.ID]
	}
	barWidth := 16
	if width < 48 {
		barWidth = 10
	}
	for i, opt := range p.Options {
		cnt := tallies[opt.ID]
		pct := 0
		if totalVotes > 0 {
			pct = (cnt * 100) / totalVotes
		}
		filled := 0
		if totalVotes > 0 {
			filled = (cnt * barWidth) / totalVotes
		}
		if filled > barWidth {
			filled = barWidth
		}
		bar := st.PollBarFill.Render(strings.Repeat("█", filled)) +
			st.PollBarEmpty.Render(strings.Repeat("░", barWidth-filled))
		mark := fmt.Sprintf("[%d]", i+1)
		if myVotes[opt.ID] {
			mark = st.PollVoted.Render(fmt.Sprintf("[%d✓]", i+1))
		}
		fmt.Fprintf(&b, "%s %-18s %s %3d%% (%d)\n", mark, truncateRunes(SanitizeInline(opt.Label), 18), bar, pct, cnt)
	}
	hint := "press 1-" + strconv.Itoa(len(p.Options)) + " on selected message to vote"
	if ps != nil && ps.ClosedAt > 0 {
		hint = "poll closed"
	}
	fmt.Fprintf(&b, "%s",
		lipgloss.NewStyle().Foreground(theme.Polar3).Render(fmt.Sprintf("%d voter(s) · %s", totalVoters, hint)),
	)
	boxW := width
	if boxW > 64 {
		boxW = 64
	}
	if boxW < 30 {
		boxW = 30
	}
	return st.PollBox.Width(boxW).Render(b.String())
}

// FormatReactions renders reaction chips like [👍 2] [🚀 1].
func FormatReactions(st theme.Styles, reactions []client.Reaction, me string) string {
	if len(reactions) == 0 {
		return ""
	}
	sorted := append([]client.Reaction(nil), reactions...)
	sort.Slice(sorted, func(i, j int) bool {
		if len(sorted[i].Users) != len(sorted[j].Users) {
			return len(sorted[i].Users) > len(sorted[j].Users)
		}
		return sorted[i].Emoji < sorted[j].Emoji
	})
	var chips []string
	for _, r := range sorted {
		if len(r.Users) == 0 {
			continue
		}
		em := SanitizeInline(r.Emoji)
		if em == "" {
			em = "?"
		}
		mine := false
		for _, u := range r.Users {
			if strings.EqualFold(u, me) {
				mine = true
				break
			}
		}
		chipStyle := st.MsgReaction
		if mine {
			chipStyle = chipStyle.Background(theme.Frost3).Foreground(theme.Snow2)
		}
		chips = append(chips, chipStyle.Render(fmt.Sprintf("%s %d", em, len(r.Users))))
	}
	return strings.Join(chips, " ")
}

// FormatAttachment renders one encrypted file attachment chip. The play/open
// hint is only offered for allowlisted media types; everything else is
// save-only (M-9). The sender-controlled name is sanitized (H-4).
func FormatAttachment(st theme.Styles, a e2e.Attachment) string {
	name := SanitizeInline(a.Name)
	if name == "" {
		name = "attachment"
	}
	if a.Voice != nil && a.Voice.D > 0 {
		return st.MsgAttach.Render(fmt.Sprintf("🎤 Voice message %s · p:play · o:save", FormatDuration(a.Voice.D)))
	}
	icon := "📎"
	hint := "o:save"
	switch media.SafeMediaKind(a.Type, a.Name) {
	case media.KindVideo:
		icon = "🎬"
		hint = "p:play · o:save"
	case media.KindAudio:
		icon = "🎵"
		hint = "p:play · o:save"
	case media.KindImage:
		icon = "🖼 "
		hint = "p:open · o:save"
	}
	return st.MsgAttach.Render(fmt.Sprintf("%s %s (%s) · %s", icon, name, HumanBytes(a.Size), hint))
}

// FormatDuration formats seconds as m:ss (voice messages are at most 5 minutes).
func FormatDuration(sec float64) string {
	n := int(sec + 0.5)
	if n < 0 {
		n = 0
	}
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

// HumanBytes formats byte counts compactly.
func HumanBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}
