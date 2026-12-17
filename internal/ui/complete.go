package ui

import (
	"sort"
	"strings"
	"unicode"

	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte/pkg/client"
)

// SwitcherItem is one entry in the Ctrl+K Quick Switcher.
type SwitcherItem struct {
	Kind      string // "channel", "private", "dm", "group", "user"
	ChannelID int64
	Username  string
	Label     string
	Sublabel  string
	Unread    int
	Presence  string
	Bot       bool
	Score     int
}

// FuzzyScore ranks how well query matches target (0 = no match, higher = better):
// exact > prefix > word-boundary > substring > subsequence.
func FuzzyScore(query, target string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	t := strings.ToLower(target)
	if q == "" {
		return 1
	}
	if t == "" {
		return 0
	}
	if t == q {
		return 1000
	}
	if strings.HasPrefix(t, q) {
		return 800 - len(t)
	}
	if idx := strings.Index(t, q); idx >= 0 {
		if idx == 0 || !isWordChar(rune(t[idx-1])) {
			return 650 - idx
		}
		return 500 - idx
	}
	// Subsequence match.
	qi := 0
	qr := []rune(q)
	tr := []rune(t)
	score := 200
	prev := -2
	for i, ch := range tr {
		if ch == qr[qi] {
			if i == prev+1 {
				score += 15
			} else if i == 0 || !isWordChar(tr[i-1]) {
				score += 10
			}
			prev = i
			qi++
			if qi == len(qr) {
				return score - len(tr)
			}
		}
	}
	return 0
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// ChannelLabel formats a channel or DM name for display.
func ChannelLabel(ch client.Channel, users map[string]client.User, me string) string {
	switch ch.Kind {
	case client.KindChannel:
		return "#" + ch.Name
	case client.KindPrivate:
		return "🔒 " + ch.Name
	default:
		var others []string
		for _, m := range ch.Members {
			if !strings.EqualFold(m, me) {
				if u, ok := users[m]; ok {
					others = append(others, u.DisplayName())
				} else {
					others = append(others, m)
				}
			}
		}
		if len(others) == 0 {
			if u, ok := users[me]; ok {
				return "@" + u.DisplayName()
			}
			return "@" + me
		}
		return strings.Join(others, ", ")
	}
}

// DMPeer returns the other username in a 1:1 DM, or "".
func DMPeer(ch client.Channel, me string) string {
	if ch.Kind != client.KindDM {
		return ""
	}
	for _, m := range ch.Members {
		if !strings.EqualFold(m, me) {
			return m
		}
	}
	return ""
}

// RankSwitcher builds and sorts the Quick Switcher candidate list.
func RankSwitcher(query string, channels []client.Channel, users []client.User, me string) []SwitcherItem {
	userMap := make(map[string]client.User, len(users))
	for _, u := range users {
		userMap[u.Name] = u
	}
	q := strings.TrimSpace(query)
	existingDM := map[string]bool{}
	var out []SwitcherItem

	for _, ch := range channels {
		label := ChannelLabel(ch, userMap, me)
		peer := DMPeer(ch, me)
		if peer != "" {
			existingDM[strings.ToLower(peer)] = true
		}
		searchText := label
		if peer != "" {
			searchText += " " + peer
		}
		sc := FuzzyScore(q, searchText)
		if q != "" && sc == 0 {
			continue
		}
		unread := ch.Unread + ch.ThreadUnread
		if q == "" {
			sc = unread * 100
		}
		presence := ""
		bot := false
		if peer != "" {
			if u, ok := userMap[peer]; ok {
				presence = u.Status
				bot = u.Bot
			}
		}
		out = append(out, SwitcherItem{
			Kind:      ch.Kind,
			ChannelID: ch.ID,
			Username:  peer,
			Label:     label,
			Sublabel:  ch.Topic,
			Unread:    unread,
			Presence:  presence,
			Bot:       bot,
			Score:     sc,
		})
	}

	// Include people without an open DM so users can start one from Ctrl+K.
	for _, u := range users {
		if u.Deleted || strings.EqualFold(u.Name, me) || existingDM[strings.ToLower(u.Name)] {
			continue
		}
		searchText := u.DisplayName() + " @" + u.Name
		sc := FuzzyScore(q, searchText)
		if q != "" && sc == 0 {
			continue
		}
		if q == "" {
			sc = -10
		}
		out = append(out, SwitcherItem{
			Kind:     "user",
			Username: u.Name,
			Label:    "@" + u.DisplayName(),
			Sublabel: "Start direct message (@" + u.Name + ")",
			Presence: u.Status,
			Bot:      u.Bot,
			Score:    sc,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].Unread != out[j].Unread {
			return out[i].Unread > out[j].Unread
		}
		return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label)
	})
	if len(out) > 25 {
		out = out[:25]
	}
	return out
}

// Completion represents one :emoji: or @mention autocomplete suggestion.
type Completion struct {
	Kind    string // "emoji" or "mention"
	Start   int    // byte offset in composer string where replacement begins
	Insert  string // text to insert (e.g. ":rocket: " or "@alice ")
	Display string // label shown in suggestion popup
}

// ActiveCompletions inspects the trailing token of text and returns matching
// :emoji: or @mention completions.
func ActiveCompletions(text string, users []client.User, me string, limit int) []Completion {
	if limit <= 0 {
		limit = 6
	}
	// Find start of trailing whitespace-delimited token.
	idx := strings.LastIndexAny(text, " \t\n\r")
	start := idx + 1
	tok := text[start:]
	if len(tok) < 2 {
		return nil
	}
	switch tok[0] {
	case ':':
		if strings.HasSuffix(tok, ":") && len(tok) > 2 {
			return nil
		}
		matches := render.MatchEmoji(tok[1:], limit)
		out := make([]Completion, 0, len(matches))
		for _, m := range matches {
			out = append(out, Completion{
				Kind:    "emoji",
				Start:   start,
				Insert:  ":" + m.Code + ": ",
				Display: m.Glyph + " :" + m.Code + ":",
			})
		}
		return out
	case '@':
		q := strings.ToLower(tok[1:])
		var out []Completion
		for _, bc := range []string{"here", "channel", "all"} {
			if strings.HasPrefix(bc, q) {
				out = append(out, Completion{
					Kind:    "mention",
					Start:   start,
					Insert:  "@" + bc + " ",
					Display: "@" + bc + " (notify channel)",
				})
			}
		}
		for _, u := range users {
			if u.Deleted || strings.EqualFold(u.Name, me) {
				continue
			}
			lowName := strings.ToLower(u.Name)
			lowDisp := strings.ToLower(u.DisplayName())
			if strings.HasPrefix(lowName, q) || strings.HasPrefix(lowDisp, q) || strings.Contains(lowName, q) {
				disp := "@" + u.Name
				if u.DisplayName() != u.Name {
					disp += " (" + u.DisplayName() + ")"
				}
				out = append(out, Completion{
					Kind:    "mention",
					Start:   start,
					Insert:  "@" + u.Name + " ",
					Display: disp,
				})
			}
		}
		if len(out) > limit {
			out = out[:limit]
		}
		return out
	}
	return nil
}

// SlashCommand is a parsed composer slash command (e.g. /upload, /poll, /dm).
type SlashCommand struct {
	Name string
	Args string
}

// ParseSlashCommand checks if raw starts with a recognized slash command.
func ParseSlashCommand(raw string) (SlashCommand, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "/") || len(s) < 2 {
		return SlashCommand{}, false
	}
	name, rest, _ := strings.Cut(s[1:], " ")
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "upload", "download", "play", "open", "poll", "dm", "verify", "approve", "react", "search", "jump", "help", "logout", "quit":
		return SlashCommand{Name: name, Args: strings.TrimSpace(rest)}, true
	}
	return SlashCommand{}, false
}

// ParsePollArgs parses `/poll "Question" "Opt 1" "Opt 2"` or bare question.
func ParsePollArgs(args string) (question string, options []string) {
	var parts []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(args); i++ {
		c := args[i]
		if c == '"' {
			if inQuote {
				parts = append(parts, strings.TrimSpace(cur.String()))
				cur.Reset()
				inQuote = false
			} else {
				inQuote = true
			}
			continue
		}
		if inQuote {
			cur.WriteByte(c)
		}
	}
	if len(parts) >= 1 {
		question = parts[0]
		for _, o := range parts[1:] {
			if o != "" {
				options = append(options, o)
			}
		}
		return question, options
	}
	return strings.TrimSpace(args), nil
}
