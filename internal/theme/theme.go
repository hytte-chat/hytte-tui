// Package theme defines hytte-tui's Nord-inspired Lip Gloss styles matching
// hytte's web palette (internal/server/static/css/style.css).
package theme

import "github.com/charmbracelet/lipgloss"

// Nord palette colors matching hytte's dark theme.
const (
	Polar0 = lipgloss.Color("#2E3440") // background
	Polar1 = lipgloss.Color("#3B4252") // elevated panels / sidebar
	Polar2 = lipgloss.Color("#434C5E") // selection / hover
	Polar3 = lipgloss.Color("#4C566A") // borders / muted text

	Snow0 = lipgloss.Color("#D8DEE9") // primary text
	Snow1 = lipgloss.Color("#E5E9F0") // bright text
	Snow2 = lipgloss.Color("#ECEFF4") // headings / emphasis

	Frost0 = lipgloss.Color("#8FBCBB") // teal accent
	Frost1 = lipgloss.Color("#88C0D0") // primary frost cyan
	Frost2 = lipgloss.Color("#81A1C1") // secondary blue
	Frost3 = lipgloss.Color("#5E81AC") // deep accent blue

	Red    = lipgloss.Color("#BF616A") // error / danger / offline
	Orange = lipgloss.Color("#D08770") // mention / highlight
	Yellow = lipgloss.Color("#EBCB8B") // away / warning / cabin glow
	Green  = lipgloss.Color("#A3BE8C") // online / verified / ok
	Purple = lipgloss.Color("#B48EAD") // bot / poll / thread
)

// AuthorPalette matches AVATAR_COLORS in hytte's web app.js.
var AuthorPalette = []lipgloss.Color{
	Frost3, Frost1, Frost2, Green, Purple, Orange, Yellow, Frost0,
}

// AuthorColor returns a deterministic Nord color for username.
func AuthorColor(name string) lipgloss.Color {
	var h int32
	for i := 0; i < len(name); i++ {
		h = h*31 + int32(name[i])
	}
	if h < 0 {
		h = -h
	}
	return AuthorPalette[int(h)%len(AuthorPalette)]
}

// Styles bundles reusable Lip Gloss styles for the TUI.
type Styles struct {
	TopBar        lipgloss.Style
	TopBrand      lipgloss.Style
	TopTitle      lipgloss.Style
	TopTopic      lipgloss.Style
	TopStatusOK   lipgloss.Style
	TopStatusWarn lipgloss.Style
	TopStatusErr  lipgloss.Style

	Sidebar     lipgloss.Style
	SideHeader  lipgloss.Style
	SideItem    lipgloss.Style
	SideActive  lipgloss.Style
	SideUnread  lipgloss.Style
	SideMuted   lipgloss.Style
	Badge       lipgloss.Style
	ThreadBadge lipgloss.Style
	BotBadge    lipgloss.Style

	PaneBorder    lipgloss.Style
	PaneFocused   lipgloss.Style
	DayDivider    lipgloss.Style
	MsgSelected   lipgloss.Style
	MsgTimestamp  lipgloss.Style
	MsgEdited     lipgloss.Style
	MsgPinned     lipgloss.Style
	MsgWarn       lipgloss.Style
	MsgBody       lipgloss.Style
	MsgThreadLink lipgloss.Style
	MsgReaction   lipgloss.Style
	MsgAttach     lipgloss.Style
	MsgJumpCard   lipgloss.Style

	PollBox      lipgloss.Style
	PollBarFill  lipgloss.Style
	PollBarEmpty lipgloss.Style
	PollVoted    lipgloss.Style

	ComposerBox   lipgloss.Style
	ComposerFocus lipgloss.Style
	SuggestBox    lipgloss.Style
	SuggestActive lipgloss.Style
	TypingLine    lipgloss.Style

	ModalBox      lipgloss.Style
	ModalTitle    lipgloss.Style
	ModalItem     lipgloss.Style
	ModalSelected lipgloss.Style
	WarnBanner    lipgloss.Style
	StatusBar     lipgloss.Style
	FlashOK       lipgloss.Style
	FlashErr      lipgloss.Style
	HelpKey       lipgloss.Style
	HelpDesc      lipgloss.Style
}

// Default returns the standard Nord theme styles.
func Default() Styles {
	return Styles{
		TopBar: lipgloss.NewStyle().
			Background(Polar1).
			Foreground(Snow0).
			Padding(0, 1),
		TopBrand: lipgloss.NewStyle().
			Foreground(Yellow).
			Bold(true),
		TopTitle: lipgloss.NewStyle().
			Foreground(Snow2).
			Bold(true),
		TopTopic: lipgloss.NewStyle().
			Foreground(Frost2),
		TopStatusOK: lipgloss.NewStyle().
			Foreground(Green),
		TopStatusWarn: lipgloss.NewStyle().
			Foreground(Yellow).
			Bold(true),
		TopStatusErr: lipgloss.NewStyle().
			Foreground(Red).
			Bold(true),

		Sidebar: lipgloss.NewStyle().
			Background(Polar0).
			Foreground(Snow0).
			BorderStyle(lipgloss.NormalBorder()).
			BorderRight(true).
			BorderForeground(Polar2),
		SideHeader: lipgloss.NewStyle().
			Foreground(Frost2).
			Bold(true).
			Padding(0, 1),
		SideItem: lipgloss.NewStyle().
			Foreground(Snow0).
			Padding(0, 1),
		SideActive: lipgloss.NewStyle().
			Background(Polar2).
			Foreground(Snow2).
			Bold(true).
			Padding(0, 1),
		SideUnread: lipgloss.NewStyle().
			Foreground(Snow2).
			Bold(true).
			Padding(0, 1),
		SideMuted: lipgloss.NewStyle().
			Foreground(Polar3).
			Padding(0, 1),
		Badge: lipgloss.NewStyle().
			Background(Orange).
			Foreground(Polar0).
			Bold(true).
			Padding(0, 1),
		ThreadBadge: lipgloss.NewStyle().
			Background(Frost3).
			Foreground(Snow2).
			Padding(0, 1),
		BotBadge: lipgloss.NewStyle().
			Background(Purple).
			Foreground(Polar0).
			Bold(true).
			Padding(0, 1),

		PaneBorder: lipgloss.NewStyle().
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(Polar2),
		PaneFocused: lipgloss.NewStyle().
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(Frost1),
		DayDivider: lipgloss.NewStyle().
			Foreground(Frost2).
			Bold(true),
		MsgSelected: lipgloss.NewStyle().
			Background(Polar1).
			BorderStyle(lipgloss.ThickBorder()).
			BorderLeft(true).
			BorderForeground(Frost1),
		MsgTimestamp: lipgloss.NewStyle().
			Foreground(Polar3),
		MsgEdited: lipgloss.NewStyle().
			Foreground(Polar3).
			Italic(true),
		MsgPinned: lipgloss.NewStyle().
			Foreground(Yellow),
		MsgWarn: lipgloss.NewStyle().
			Foreground(Red).
			Bold(true),
		MsgBody: lipgloss.NewStyle().
			Foreground(Snow0),
		MsgThreadLink: lipgloss.NewStyle().
			Foreground(Frost1),
		MsgReaction: lipgloss.NewStyle().
			Background(Polar1).
			Foreground(Snow1).
			Padding(0, 1),
		MsgAttach: lipgloss.NewStyle().
			Foreground(Frost0).
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(Polar3).
			Padding(0, 1),
		MsgJumpCard: lipgloss.NewStyle().
			BorderStyle(lipgloss.NormalBorder()).
			BorderLeft(true).
			BorderForeground(Frost2).
			Foreground(Snow0).
			PaddingLeft(1),

		PollBox: lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(Purple).
			Padding(0, 1),
		PollBarFill: lipgloss.NewStyle().
			Foreground(Frost1),
		PollBarEmpty: lipgloss.NewStyle().
			Foreground(Polar2),
		PollVoted: lipgloss.NewStyle().
			Foreground(Green).
			Bold(true),

		ComposerBox: lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(Polar3).
			Padding(0, 1),
		ComposerFocus: lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(Frost1).
			Padding(0, 1),
		SuggestBox: lipgloss.NewStyle().
			Background(Polar1).
			Foreground(Snow0).
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(Frost2).
			Padding(0, 1),
		SuggestActive: lipgloss.NewStyle().
			Background(Frost3).
			Foreground(Snow2).
			Bold(true).
			Padding(0, 1),
		TypingLine: lipgloss.NewStyle().
			Foreground(Frost2).
			Italic(true),

		ModalBox: lipgloss.NewStyle().
			Background(Polar0).
			Foreground(Snow0).
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(Frost1).
			Padding(1, 2),
		ModalTitle: lipgloss.NewStyle().
			Foreground(Snow2).
			Bold(true),
		ModalItem: lipgloss.NewStyle().
			Foreground(Snow0).
			Padding(0, 1),
		ModalSelected: lipgloss.NewStyle().
			Background(Polar2).
			Foreground(Snow2).
			Bold(true).
			Padding(0, 1),
		WarnBanner: lipgloss.NewStyle().
			Background(Yellow).
			Foreground(Polar0).
			Bold(true).
			Padding(0, 1),
		StatusBar: lipgloss.NewStyle().
			Background(Polar1).
			Foreground(Snow0).
			Padding(0, 1),
		FlashOK: lipgloss.NewStyle().
			Background(Green).
			Foreground(Polar0).
			Bold(true).
			Padding(0, 1),
		FlashErr: lipgloss.NewStyle().
			Background(Red).
			Foreground(Snow2).
			Bold(true).
			Padding(0, 1),
		HelpKey: lipgloss.NewStyle().
			Foreground(Frost1).
			Bold(true),
		HelpDesc: lipgloss.NewStyle().
			Foreground(Snow0),
	}
}

// PresenceDot returns a styled status indicator dot for online/active, away, or offline.
func PresenceDot(status string) string {
	switch status {
	case "active", "online":
		return lipgloss.NewStyle().Foreground(Green).Render("●")
	case "away":
		return lipgloss.NewStyle().Foreground(Yellow).Render("◐")
	default:
		return lipgloss.NewStyle().Foreground(Polar3).Render("○")
	}
}
