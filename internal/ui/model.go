// Package ui implements hytte-tui's Bubble Tea terminal interface.
package ui

import (
	"context"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"hyttechat.com/hytte-tui/internal/media"
	"hyttechat.com/hytte-tui/internal/notify"
	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte-tui/internal/search"
	"hyttechat.com/hytte-tui/internal/theme"
	"hyttechat.com/hytte/pkg/client"
)

// Focus tracks which pane currently handles navigation keys.
type Focus int

const (
	FocusComposer Focus = iota
	FocusMessages
	FocusSidebar
	FocusThread
)

// Overlay tracks which modal dialog (if any) is open.
type Overlay int

const (
	OverlayNone Overlay = iota
	OverlaySwitcher
	OverlaySearch
	OverlaySafety
	OverlayHelp
	OverlayUpload
	OverlayDownload
	OverlayReact
	OverlayScheduled
	OverlaySections
	OverlayMove
)

// Config configures the Bubble Tea model.
type Config struct {
	Client       *client.Client
	ServerURL    string
	Search       *search.Index
	Notify       *notify.Notifier
	DownloadDir  string
	ClipboardOut io.Writer
	TermOut      io.Writer // TTY stdout for enabling/restoring Kitty/modifyOtherKeys on the alt screen
	OnLogout     func(context.Context) error
}

// ── Bubble Tea Messages (Server Events & Async Commands) ────────────────────

type evReady struct{}
type initReadyMsg struct{}
type evMessage struct{ msg *client.Message }
type evEdit struct{ msg *client.Message }
type evReaction struct{ msg *client.Message }
type evDelete struct {
	channel int64
	id      int
}
type evThread struct{ root *client.Message }
type evChannel struct{ ch client.Channel }
type evChannelRemoved struct{ id int64 }
type evUser struct{ user client.User }
type evPresence struct {
	user   string
	status string
}
type evTyping struct {
	channel int64
	parent  int
	user    string
}
type evPollUpdate struct {
	channel int64
	id      int
	state   *client.PollState
}
type evServerError struct{ text string }
type evDisconnected struct{ err error }

type historyLoadedMsg struct {
	channel int64
	parent  int
	before  int
	msgs    []*client.Message
	more    bool
	err     error
}

type actionResultMsg struct {
	flash string
	err   error
}

type dmOpenedMsg struct {
	ch  client.Channel
	err error
}

type logoutDoneMsg struct {
	err error
}

type clearFlashMsg struct{ id int }
type typingTickMsg struct{}
type gifTickMsg struct{}

type mediaPreviewMsg struct {
	url     string
	preview *media.Preview
	err     error
}

// Model is the root Bubble Tea application state.
type Model struct {
	client       *client.Client
	serverURL    string
	search       *search.Index
	notify       *notify.Notifier
	downloadDir  string
	clipboardOut io.Writer
	termOut      io.Writer
	onLogout     func(context.Context) error
	styles       theme.Styles
	md           render.Markdown
	events       chan tea.Msg

	width, height int
	connected     bool
	ready         bool
	focus         Focus
	showSidebar   bool

	channels   []client.Channel
	users      []client.User
	userByName map[string]client.User

	activeCh   int64
	sideCursor int

	messages  map[int64][]*client.Message // root messages per channel, oldest -> newest
	hasMore   map[int64]bool
	loadingCh map[int64]bool
	msgCursor int // index in active channel's root messages (-1 = latest)
	msgScroll int // lines scrolled up from bottom (0 = pinned to bottom)

	threadOpen    bool
	threadCh      int64
	threadRoot    *client.Message
	threadReplies []*client.Message
	threadCursor  int
	threadMore    bool

	typing map[string]map[string]time.Time // "ch:parent" -> user -> expiry

	composer       textarea.Model
	editingMsg     *client.Message
	completions    []Completion
	compIdx        int
	lastTypingSent time.Time

	overlay       Overlay
	modalInput    textinput.Model
	picker        *FilePicker
	uploadDir     string
	switcherItems []SwitcherItem
	searchHits    []search.Doc
	safetyUsers   []client.User
	modalCursor   int

	previews       map[string]*media.Preview
	previewLoading map[string]bool
	previewFailed  map[string]bool
	gifTick        int
	gifTickRunning bool
	tempVault      *media.TempVault

	// 1.3
	// Sidebar layout: prefs = prefsBase (from the server) + unsaved ops.
	prefs         *client.SidebarPrefs
	prefsBase     *client.SidebarPrefs
	prefsPending  []client.SidebarOp
	prefsInflight []client.SidebarOp
	prefsSeq      int
	sideGroups    []sideGroup
	moveCh        client.Channel // OverlayMove
	// One-line prompt inside an overlay ("" = none): newSection,
	// renameSection, newSectionFor, reschedule.
	prompt         string
	promptSection  string
	promptSched    int64
	confirmSection string
	confirmSched   int64
	quoting        *client.Message   // composer posts a quote-reply to it
	editingSched   *client.Scheduled // composer edits this scheduled message
	groups         []client.Group
	myGroups       []string // handles (lower case) of groups I'm in
	ephemerals     []ephemeralNote
	scheduled      []*client.Scheduled
	pendingAct     struct {
		msg   int
		n     int
		until time.Time
	}

	confirmDeleteID int
	flash           string
	flashErr        bool
	flashID         int
	loggedOut       bool
}

// New constructs a Model wired to cfg.Client's event callbacks.
func New(cfg Config) *Model {
	st := theme.Default()
	ta := textarea.New()
	ta.Placeholder = "Message… (Enter to send, Ctrl+J / Shift+Enter for newline, Esc for nav)"
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.SetHeight(3)
	ta.MaxHeight = 6
	ta.CharLimit = 16000
	// Replace bubbles' default AdaptiveColor styles with explicit Nord colors
	// so rendering never triggers a terminal OSC 11 background query.
	ta.FocusedStyle.Base = lipgloss.NewStyle().Foreground(theme.Snow1)
	ta.FocusedStyle.Text = lipgloss.NewStyle().Foreground(theme.Snow1)
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.FocusedStyle.Placeholder = lipgloss.NewStyle().Foreground(theme.Polar3)
	ta.FocusedStyle.EndOfBuffer = lipgloss.NewStyle().Foreground(theme.Polar2)
	ta.FocusedStyle.Prompt = lipgloss.NewStyle().Foreground(theme.Frost1)
	ta.BlurredStyle.Base = lipgloss.NewStyle().Foreground(theme.Snow0)
	ta.BlurredStyle.Text = lipgloss.NewStyle().Foreground(theme.Snow0)
	ta.BlurredStyle.CursorLine = lipgloss.NewStyle()
	ta.BlurredStyle.Placeholder = lipgloss.NewStyle().Foreground(theme.Polar3)
	ta.BlurredStyle.EndOfBuffer = lipgloss.NewStyle().Foreground(theme.Polar2)
	ta.BlurredStyle.Prompt = lipgloss.NewStyle().Foreground(theme.Polar3)
	ta.Focus()

	ti := textinput.New()
	ti.Prompt = "> "
	ti.CharLimit = 256
	ti.TextStyle = lipgloss.NewStyle().Foreground(theme.Snow2)
	ti.PromptStyle = lipgloss.NewStyle().Foreground(theme.Frost1)
	ti.PlaceholderStyle = lipgloss.NewStyle().Foreground(theme.Polar3)

	dlDir := cfg.DownloadDir
	if dlDir == "" {
		if cwd, err := os.Getwd(); err == nil {
			dlDir = cwd
		}
	}
	clipOut := cfg.ClipboardOut
	if clipOut == nil {
		clipOut = os.Stderr
	}

	m := &Model{
		prefs:          client.ApplySidebarOps(nil),
		client:         cfg.Client,
		serverURL:      strings.TrimRight(cfg.ServerURL, "/"),
		search:         cfg.Search,
		notify:         cfg.Notify,
		downloadDir:    dlDir,
		clipboardOut:   clipOut,
		termOut:        cfg.TermOut,
		onLogout:       cfg.OnLogout,
		styles:         st,
		events:         make(chan tea.Msg, 512),
		width:          100,
		height:         30,
		focus:          FocusComposer,
		showSidebar:    true,
		userByName:     map[string]client.User{},
		messages:       map[int64][]*client.Message{},
		hasMore:        map[int64]bool{},
		loadingCh:      map[int64]bool{},
		msgCursor:      -1,
		typing:         map[string]map[string]time.Time{},
		composer:       ta,
		modalInput:     ti,
		uploadDir:      dlDir,
		previews:       map[string]*media.Preview{},
		previewLoading: map[string]bool{},
		previewFailed:  map[string]bool{},
		tempVault:      media.NewTempVault(),
	}

	if cfg.Client != nil {
		m.bindClientHandlers(cfg.Client)
	}
	return m
}

func (m *Model) emit(ev tea.Msg) {
	select {
	case m.events <- ev:
	default:
	}
}

func (m *Model) bindClientHandlers(c *client.Client) {
	c.Handle(client.Handlers{
		Ready: func() { m.emit(evReady{}) },
		Message: func(msg *client.Message) {
			m.emit(evMessage{msg: sanitizeMessage(msg)})
		},
		Edit: func(msg *client.Message) {
			m.emit(evEdit{msg: sanitizeMessage(msg)})
		},
		Reaction: func(msg *client.Message) {
			m.emit(evReaction{msg: sanitizeMessage(msg)})
		},
		Delete: func(ch int64, id int) {
			m.emit(evDelete{channel: ch, id: id})
		},
		Thread: func(root *client.Message) {
			m.emit(evThread{root: sanitizeMessage(root)})
		},
		Channel: func(ch client.Channel) {
			m.emit(evChannel{ch: ch})
		},
		ChannelRemoved: func(id int64) {
			m.emit(evChannelRemoved{id: id})
		},
		User: func(u client.User) {
			m.emit(evUser{user: u})
		},
		Presence: func(user, status string) {
			m.emit(evPresence{user: render.SanitizeInline(user), status: render.SanitizeInline(status)})
		},
		Typing: func(ch int64, parent int, user string) {
			m.emit(evTyping{channel: ch, parent: parent, user: render.SanitizeInline(user)})
		},
		PollUpdate: func(ch int64, id int, state *client.PollState) {
			m.emit(evPollUpdate{channel: ch, id: id, state: state})
		},
		Ephemeral: func(e *client.Ephemeral) {
			m.emit(evEphemeral{e: e})
		},
		Prefs: func(p *client.SidebarPrefs) {
			m.emit(evPrefs{prefs: p})
		},
		GroupsChanged:      func() { m.emit(evGroupsChanged{}) },
		BotCommandsChanged: func() { m.emit(evBotCommandsChanged{}) },
		ServerError: func(text string) {
			m.emit(evServerError{text: render.SanitizeInline(text)})
		},
		Disconnected: func(err error) {
			m.emit(evDisconnected{err: err})
		},
	})
}

// Init starts event listening, typing indicator decay, and composer blink.
func (m *Model) Init() tea.Cmd {
	// Bubble Tea has already entered the alternate screen before Init runs.
	// Push Kitty keyboard protocol flag 1 (disambiguate) and xterm
	// modifyOtherKeys=2 on the alt screen so Shift+Enter sends a distinct
	// escape sequence (\x1b[13;2u or \x1b[27;2;13~) across modern terminals.
	if m.termOut != nil {
		_, _ = io.WriteString(m.termOut, "\x1b[>1u\x1b[>4;2m")
	}
	cmds := []tea.Cmd{
		waitEventCmd(m.events),
		typingTickCmd(),
		textarea.Blink,
	}
	if m.client != nil && m.client.Connected() {
		cmds = append(cmds, func() tea.Msg { return initReadyMsg{} })
	}
	return tea.Batch(cmds...)
}

// LoggedOut reports whether the user exited via /logout.
func (m *Model) LoggedOut() bool { return m.loggedOut }

// Cleanup deletes any temporary decrypted media files written for playback.
func (m *Model) Cleanup() {
	if m.tempVault != nil {
		m.tempVault.Cleanup()
	}
}

func gifTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
		return gifTickMsg{}
	})
}

func waitEventCmd(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func typingTickCmd() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
		return typingTickMsg{}
	})
}

func (m *Model) me() string {
	if m.client == nil {
		return ""
	}
	return m.client.Me()
}

func (m *Model) refreshFromClient() {
	if m.client == nil {
		return
	}
	m.users = m.client.Users()
	for i := range m.users {
		m.users[i] = sanitizeUser(m.users[i])
	}
	m.userByName = make(map[string]client.User, len(m.users))
	for _, u := range m.users {
		m.userByName[u.Name] = u
	}
	chs := m.client.Channels()
	for i := range chs {
		chs[i] = sanitizeChannel(chs[i])
	}
	var cursorID int64
	if m.sideCursor >= 0 && m.sideCursor < len(m.channels) {
		cursorID = m.channels[m.sideCursor].ID
	}
	m.channels = chs
	m.relayout()
	for i, ch := range m.channels {
		if ch.ID == cursorID {
			m.sideCursor = i
		}
	}
}

func sortChannels(chs []client.Channel, users map[string]client.User, me string) []client.Channel {
	out := append([]client.Channel(nil), chs...)
	rank := func(k string) int {
		switch k {
		case client.KindChannel:
			return 0
		case client.KindPrivate:
			return 1
		default:
			return 2
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := rank(out[i].Kind), rank(out[j].Kind)
		if ri != rj {
			return ri < rj
		}
		li := strings.ToLower(ChannelLabel(out[i], users, me))
		lj := strings.ToLower(ChannelLabel(out[j], users, me))
		if li != lj {
			return li < lj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (m *Model) activeChannel() (client.Channel, bool) {
	for _, ch := range m.channels {
		if ch.ID == m.activeCh {
			return ch, true
		}
	}
	return client.Channel{}, false
}

func (m *Model) activeMessages() []*client.Message {
	return m.messages[m.activeCh]
}

func (m *Model) selectedMessage() *client.Message {
	if m.focus == FocusThread && m.threadOpen {
		if len(m.threadReplies) == 0 {
			return m.threadRoot
		}
		if m.threadCursor >= 0 && m.threadCursor < len(m.threadReplies) {
			return m.threadReplies[m.threadCursor]
		}
		return m.threadReplies[len(m.threadReplies)-1]
	}
	msgs := m.activeMessages()
	if len(msgs) == 0 {
		return nil
	}
	if m.msgCursor < 0 || m.msgCursor >= len(msgs) {
		return msgs[len(msgs)-1]
	}
	return msgs[m.msgCursor]
}

func (m *Model) findMessage(chID int64, msgID int) *client.Message {
	for _, msg := range m.messages[chID] {
		if msg.ID == msgID {
			return msg
		}
	}
	if m.threadOpen && m.threadCh == chID {
		if m.threadRoot != nil && m.threadRoot.ID == msgID {
			return m.threadRoot
		}
		for _, r := range m.threadReplies {
			if r.ID == msgID {
				return r
			}
		}
	}
	return nil
}

func (m *Model) setFlash(text string, isErr bool) tea.Cmd {
	m.flashID++
	id := m.flashID
	m.flash = render.SanitizeInline(text)
	m.flashErr = isErr
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg {
		return clearFlashMsg{id: id}
	})
}

func (m *Model) resizeComposer() {
	w := m.composerWidth()
	if w < 16 {
		w = 16
	}
	m.composer.SetWidth(w)
}

func (m *Model) sidebarWidth() int {
	if !m.showSidebar || m.width < 68 {
		return 0
	}
	w := m.width / 4
	if w < 22 {
		w = 22
	}
	if w > 30 {
		w = 30
	}
	return w
}

func (m *Model) threadWidth() int {
	if !m.threadOpen || m.width < 92 {
		return 0
	}
	rem := m.width - m.sidebarWidth()
	w := rem * 40 / 100
	if w < 30 {
		w = 30
	}
	if w > 52 {
		w = 52
	}
	return w
}

func (m *Model) mainPaneWidth() int {
	w := m.width - m.sidebarWidth() - m.threadWidth()
	if w < 24 {
		w = 24
	}
	return w
}

func (m *Model) composerWidth() int {
	return m.mainPaneWidth() - 4
}
