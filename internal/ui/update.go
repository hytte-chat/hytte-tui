package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/aymanbagabas/go-osc52/v2"
	tea "github.com/charmbracelet/bubbletea"

	"hyttechat.com/hytte-tui/internal/media"
	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

// Update handles Bubble Tea events, server WebSocket events, and async commands.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeComposer()
		return m, nil

	case typingTickMsg:
		now := time.Now()
		for k, users := range m.typing {
			for u, exp := range users {
				if now.After(exp) {
					delete(users, u)
				}
			}
			if len(users) == 0 {
				delete(m.typing, k)
			}
		}
		return m, typingTickCmd()

	case gifTickMsg:
		m.gifTick++
		if m.hasVisibleAnimatedGIF() {
			return m, gifTickCmd()
		}
		m.gifTickRunning = false
		return m, nil

	case mediaPreviewMsg:
		delete(m.previewLoading, msg.url)
		if msg.err != nil || msg.preview == nil {
			m.previewFailed[msg.url] = true
			return m, nil
		}
		// Transmit Kitty graphics image payload + virtual placement ONCE to
		// the TTY; View() only renders lightweight U+10EEEE placeholders.
		if msg.preview.UploadSeq != "" && m.termOut != nil {
			_, _ = m.termOut.Write([]byte(msg.preview.UploadSeq))
			msg.preview.UploadSeq = ""
		}
		m.previews[msg.url] = msg.preview
		if msg.preview.Animated && !m.gifTickRunning {
			m.gifTickRunning = true
			return m, gifTickCmd()
		}
		return m, nil

	case clearFlashMsg:
		if msg.id == m.flashID {
			m.flash = ""
			m.flashErr = false
		}
		return m, nil

	case evReady:
		m.refreshGroups()
		return m, tea.Batch(waitEventCmd(m.events), m.handleReady(), m.loadPrefsCmd())

	case evEphemeral:
		if e := msg.e; e != nil {
			m.addEphemeral(ephemeralNote{channel: e.Channel, parent: e.Parent,
				from: render.SanitizeInline(e.From), text: render.SanitizeText(e.Text)})
		}
		return m, waitEventCmd(m.events)

	case evPrefs:
		if msg.prefs != nil {
			m.onPrefs(msg.prefs)
		}
		return m, waitEventCmd(m.events)

	case prefsFlushMsg:
		if msg.seq != m.prefsSeq {
			return m, nil
		}
		return m, m.flushPrefs()

	case prefsSavedMsg:
		return m, m.onPrefsSaved(msg)

	case evGroupsChanged:
		m.refreshGroups()
		return m, waitEventCmd(m.events)

	case evBotCommandsChanged:
		m.refreshCompletions()
		return m, waitEventCmd(m.events)

	case scheduledLoadedMsg:
		if msg.err != nil {
			return m, m.setFlash(msg.err.Error(), true)
		}
		m.scheduled = msg.items
		if m.scheduled == nil {
			m.scheduled = []*client.Scheduled{}
		}
		if !msg.reload {
			m.modalCursor = 0
		}
		if m.modalCursor >= len(m.scheduled) {
			m.modalCursor = max(0, len(m.scheduled)-1)
		}
		return m, nil

	case initReadyMsg:
		return m, m.handleReady()

	case evDisconnected:
		m.connected = false
		return m, tea.Batch(waitEventCmd(m.events), m.setFlash("Disconnected — reconnecting…", true))

	case evServerError:
		return m, tea.Batch(waitEventCmd(m.events), m.setFlash(msg.text, true))

	case evChannel:
		m.refreshFromClient()
		return m, waitEventCmd(m.events)

	case evChannelRemoved:
		delete(m.messages, msg.id)
		delete(m.hasMore, msg.id)
		if m.search != nil {
			m.search.DeleteChannel(msg.id)
		}
		if m.threadOpen && m.threadCh == msg.id {
			m.closeThread()
		}
		m.refreshFromClient()
		var cmds []tea.Cmd
		cmds = append(cmds, waitEventCmd(m.events))
		if m.activeCh == msg.id {
			m.activeCh = 0
			if len(m.channels) > 0 {
				cmds = append(cmds, m.selectChannel(m.channels[0].ID))
			}
		}
		return m, tea.Batch(cmds...)

	case evUser:
		m.refreshFromClient()
		return m, waitEventCmd(m.events)

	case evPresence:
		if u, ok := m.userByName[msg.user]; ok {
			u.Status = msg.status
			m.userByName[msg.user] = u
			for i := range m.users {
				if m.users[i].Name == msg.user {
					m.users[i].Status = msg.status
					break
				}
			}
		}
		return m, waitEventCmd(m.events)

	case evTyping:
		if !strings.EqualFold(msg.user, m.me()) {
			k := fmt.Sprintf("%d:%d", msg.channel, msg.parent)
			if m.typing[k] == nil {
				m.typing[k] = map[string]time.Time{}
			}
			m.typing[k][msg.user] = time.Now().Add(4500 * time.Millisecond)
		}
		return m, waitEventCmd(m.events)

	case evMessage:
		cmds := []tea.Cmd{waitEventCmd(m.events)}
		if cmd := m.handleIncomingMessage(msg.msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)

	case evEdit:
		m.updateStoredMessage(msg.msg)
		m.indexMessage(msg.msg)
		return m, waitEventCmd(m.events)

	case evReaction:
		m.updateStoredMessage(msg.msg)
		return m, waitEventCmd(m.events)

	case evThread:
		m.updateThreadRoot(msg.root)
		return m, waitEventCmd(m.events)

	case evDelete:
		m.deleteStoredMessage(msg.channel, msg.id)
		if m.search != nil {
			m.search.Delete(msg.id)
		}
		return m, waitEventCmd(m.events)

	case evPollUpdate:
		if target := m.findMessage(msg.channel, msg.id); target != nil {
			target.PollState = msg.state
		}
		return m, waitEventCmd(m.events)

	case historyLoadedMsg:
		m.loadingCh[msg.channel] = false
		if msg.err != nil {
			return m, m.setFlash("History error: "+msg.err.Error(), true)
		}
		for _, item := range msg.msgs {
			m.indexMessage(item)
		}
		var cmds []tea.Cmd
		if cmd := m.queuePreviewsCmd(msg.msgs); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if msg.parent > 0 {
			if m.threadOpen && m.threadCh == msg.channel && m.threadRoot != nil && m.threadRoot.ID == msg.parent {
				if msg.before == 0 {
					m.threadReplies = msg.msgs
					m.threadCursor = len(m.threadReplies) - 1
				} else {
					m.threadReplies = mergeMessages(msg.msgs, m.threadReplies)
					m.threadCursor += len(msg.msgs)
				}
				m.threadMore = msg.more
			}
			return m, tea.Batch(cmds...)
		}
		if msg.before == 0 {
			m.messages[msg.channel] = msg.msgs
			if msg.channel == m.activeCh && m.msgCursor < 0 {
				m.msgCursor = len(msg.msgs) - 1
			}
			if msg.channel == m.activeCh && len(msg.msgs) > 0 {
				lastID := msg.msgs[len(msg.msgs)-1].ID
				cmds = append(cmds, m.markReadCmd(msg.channel, lastID))
			}
		} else {
			prevLen := len(m.messages[msg.channel])
			merged := mergeMessages(msg.msgs, m.messages[msg.channel])
			m.messages[msg.channel] = merged
			if msg.channel == m.activeCh && m.msgCursor >= 0 {
				m.msgCursor += len(merged) - prevLen
			}
		}
		m.hasMore[msg.channel] = msg.more
		if m.hasVisibleAnimatedGIF() && !m.gifTickRunning {
			m.gifTickRunning = true
			cmds = append(cmds, gifTickCmd())
		}
		return m, tea.Batch(cmds...)

	case dmOpenedMsg:
		if msg.err != nil {
			return m, m.setFlash("Could not open DM: "+msg.err.Error(), true)
		}
		m.refreshFromClient()
		return m, m.selectChannel(msg.ch.ID)

	case actionResultMsg:
		if msg.err != nil {
			return m, m.setFlash(msg.err.Error(), true)
		}
		if msg.flash != "" {
			return m, m.setFlash(msg.flash, false)
		}
		return m, nil

	case logoutDoneMsg:
		if msg.err != nil {
			return m, m.setFlash("Logout error: "+msg.err.Error(), true)
		}
		m.loggedOut = true
		m.restoreKeyboardMode()
		return m, tea.Quit

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		return m.handleKey(msg)

	default:
		if k, ok := decodeExtendedCSI(msg); ok {
			return m.handleKey(k)
		}
		if m.overlay != OverlayNone {
			var cmd tea.Cmd
			m.modalInput, cmd = m.modalInput.Update(msg)
			return m, cmd
		}
		if m.focus == FocusComposer {
			var cmd tea.Cmd
			m.composer, cmd = m.composer.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

// decodeExtendedCSI translates extended CSI key sequences that Bubble Tea v1
// delivers as unexported unknownCSISequenceMsg ([]byte) — covering Kitty
// keyboard protocol CSI u (\x1b[<codepoint>[;<mods>]u) and xterm
// modifyOtherKeys (\x1b[27;<mods>;<codepoint>~).
func decodeExtendedCSI(msg tea.Msg) (tea.KeyMsg, bool) {
	v := reflect.ValueOf(msg)
	if !v.IsValid() || v.Kind() != reflect.Slice || v.Type().Elem().Kind() != reflect.Uint8 {
		return tea.KeyMsg{}, false
	}
	seq := string(v.Bytes())
	if !strings.HasPrefix(seq, "\x1b[") || len(seq) < 4 {
		return tea.KeyMsg{}, false
	}
	body := seq[2 : len(seq)-1]
	final := seq[len(seq)-1]

	var keyCode, shiftedCode, mods int
	mods = 1
	switch final {
	case 'u':
		// Kitty CSI u: <codepoint>[:<shifted>[:<base>]][;<mods>[:<event>]]u
		parts := strings.Split(body, ";")
		if len(parts) < 1 || len(parts) > 3 {
			return tea.KeyMsg{}, false
		}
		keyParts := strings.Split(parts[0], ":")
		kc, err := strconv.Atoi(keyParts[0])
		if err != nil {
			return tea.KeyMsg{}, false
		}
		keyCode = kc
		if len(keyParts) >= 2 && keyParts[1] != "" {
			if sc, err := strconv.Atoi(keyParts[1]); err == nil {
				shiftedCode = sc
			}
		}
		if len(parts) >= 2 && parts[1] != "" {
			modParts := strings.Split(parts[1], ":")
			// Ignore key-release events (event type 3).
			if len(modParts) >= 2 && modParts[1] == "3" {
				return tea.KeyMsg{}, false
			}
			if mv, err := strconv.Atoi(modParts[0]); err == nil && mv >= 1 {
				mods = mv
			}
		}
	case '~':
		// xterm modifyOtherKeys: 27;<mods>;<codepoint>~
		parts := strings.Split(body, ";")
		if len(parts) != 3 || parts[0] != "27" {
			return tea.KeyMsg{}, false
		}
		mv, err1 := strconv.Atoi(parts[1])
		kc, err2 := strconv.Atoi(parts[2])
		if err1 != nil || err2 != nil {
			return tea.KeyMsg{}, false
		}
		if mv >= 1 {
			mods = mv
		}
		keyCode = kc
	default:
		return tea.KeyMsg{}, false
	}

	bits := mods - 1
	shift := (bits & 1) != 0
	alt := (bits & 2) != 0
	ctrl := (bits & 4) != 0

	switch keyCode {
	case 13: // Enter
		if shift || alt || ctrl {
			return tea.KeyMsg{Type: tea.KeyCtrlJ}, true
		}
		return tea.KeyMsg{Type: tea.KeyEnter}, true
	case 27: // Esc
		return tea.KeyMsg{Type: tea.KeyEsc, Alt: alt}, true
	case 9: // Tab
		if shift {
			return tea.KeyMsg{Type: tea.KeyShiftTab, Alt: alt}, true
		}
		return tea.KeyMsg{Type: tea.KeyTab, Alt: alt}, true
	case 127, 8: // Backspace
		return tea.KeyMsg{Type: tea.KeyBackspace, Alt: alt}, true
	case 32: // Space
		if ctrl {
			return tea.KeyMsg{Type: tea.KeyCtrlAt, Alt: alt}, true
		}
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}, Alt: alt}, true
	}

	if ctrl {
		lower := keyCode
		if lower >= 'A' && lower <= 'Z' {
			lower += 'a' - 'A'
		}
		if lower >= 'a' && lower <= 'z' {
			return tea.KeyMsg{Type: tea.KeyType(1 + (lower - 'a')), Alt: alt}, true
		}
		switch keyCode {
		case '[':
			return tea.KeyMsg{Type: tea.KeyEsc, Alt: alt}, true
		case '\\':
			return tea.KeyMsg{Type: tea.KeyCtrlBackslash, Alt: alt}, true
		case ']':
			return tea.KeyMsg{Type: tea.KeyCtrlCloseBracket, Alt: alt}, true
		case '^', '6':
			return tea.KeyMsg{Type: tea.KeyCtrlCaret, Alt: alt}, true
		case '_', '/':
			return tea.KeyMsg{Type: tea.KeyCtrlUnderscore, Alt: alt}, true
		}
		return tea.KeyMsg{}, false
	}

	if keyCode >= 32 && keyCode <= 0x10FFFF {
		r := rune(keyCode)
		if shift {
			if shiftedCode > 0 {
				r = rune(shiftedCode)
			} else if r >= 'a' && r <= 'z' {
				r -= 'a' - 'A'
			}
		}
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: alt}, true
	}
	return tea.KeyMsg{}, false
}

func (m *Model) restoreKeyboardMode() {
	if m.termOut != nil {
		if clearSeq := media.ClearKittySequence(); clearSeq != "" {
			_, _ = m.termOut.Write([]byte(clearSeq))
		}
		_, _ = m.termOut.Write([]byte("\x1b[<u\x1b[>4;0m"))
	}
}

func (m *Model) quitCmd() tea.Cmd {
	if m.search != nil {
		_ = m.search.Save()
	}
	m.restoreKeyboardMode()
	return tea.Quit
}

func (m *Model) handleReady() tea.Cmd {
	m.connected = true
	m.ready = true
	m.refreshFromClient()
	if m.activeCh == 0 && len(m.channels) > 0 {
		return m.selectChannel(m.channels[0].ID)
	}
	if m.activeCh != 0 {
		if _, ok := m.activeChannel(); !ok && len(m.channels) > 0 {
			return m.selectChannel(m.channels[0].ID)
		}
		return m.loadHistoryCmd(m.activeCh, 0, 0)
	}
	return nil
}

func (m *Model) handleIncomingMessage(msg *client.Message) tea.Cmd {
	if msg == nil {
		return nil
	}
	// Clear typer for this author.
	tk := fmt.Sprintf("%d:%d", msg.Channel, msg.Parent)
	if m.typing[tk] != nil {
		delete(m.typing[tk], msg.Author)
	}
	m.indexMessage(msg)

	if msg.Parent > 0 {
		if m.threadOpen && m.threadCh == msg.Channel && m.threadRoot != nil && m.threadRoot.ID == msg.Parent {
			atEnd := m.threadCursor < 0 || m.threadCursor >= len(m.threadReplies)-1
			m.threadReplies = appendUniqueMessage(m.threadReplies, msg)
			if atEnd {
				m.threadCursor = len(m.threadReplies) - 1
			}
		}
	} else {
		atEnd := m.msgCursor < 0 || m.msgCursor >= len(m.messages[msg.Channel])-1
		m.messages[msg.Channel] = appendUniqueMessage(m.messages[msg.Channel], msg)
		if msg.Channel == m.activeCh && atEnd {
			m.msgCursor = len(m.messages[msg.Channel]) - 1
			m.msgScroll = 0
		}
	}

	isOwn := strings.EqualFold(msg.Author, m.me())
	if !isOwn {
		ch, ok := m.channelByID(msg.Channel)
		chLabel := "#" + strconv.FormatInt(msg.Channel, 10)
		if ok {
			chLabel = ChannelLabel(ch, m.userByName, m.me())
		}
		if msg.Channel != m.activeCh {
			for i := range m.channels {
				if m.channels[i].ID == msg.Channel {
					if msg.Parent > 0 {
						m.channels[i].ThreadUnread++
					} else {
						m.channels[i].Unread++
					}
					break
				}
			}
		}
		if m.notify != nil && msg.Err == nil {
			isDM := ok && (ch.Kind == client.KindDM || ch.Kind == client.KindGroup)
			if isDM || MentionsMe(msg.Text, m.me(), m.myGroups) {
				author := msg.Author
				if u, ok := m.userByName[msg.Author]; ok {
					author = u.DisplayName()
				}
				body := msg.Text
				if body == "" && len(msg.Attachments) > 0 {
					body = "[attachment: " + msg.Attachments[0].Name + "]"
				}
				m.notify.Alert(author+" · "+chLabel, body)
			}
		}
	}
	var cmds []tea.Cmd
	if msg.Channel == m.activeCh {
		if cmd := m.queuePreviewsCmd([]*client.Message{msg}); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if msg.Parent == 0 {
			cmds = append(cmds, m.markReadCmd(msg.Channel, msg.ID))
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) updateStoredMessage(updated *client.Message) {
	if updated == nil {
		return
	}
	if updated.Parent == 0 {
		list := m.messages[updated.Channel]
		for i, item := range list {
			if item.ID == updated.ID {
				list[i] = updated
				break
			}
		}
	}
	if m.threadOpen && m.threadCh == updated.Channel {
		if m.threadRoot != nil && m.threadRoot.ID == updated.ID {
			m.threadRoot = updated
		}
		for i, item := range m.threadReplies {
			if item.ID == updated.ID {
				m.threadReplies[i] = updated
				break
			}
		}
	}
}

func (m *Model) updateThreadRoot(root *client.Message) {
	if root == nil {
		return
	}
	for _, item := range m.messages[root.Channel] {
		if item.ID == root.ID {
			item.Replies = root.Replies
			break
		}
	}
	if m.threadOpen && m.threadRoot != nil && m.threadRoot.ID == root.ID {
		m.threadRoot.Replies = root.Replies
	}
}

func (m *Model) deleteStoredMessage(chID int64, id int) {
	list := m.messages[chID]
	for i, item := range list {
		if item.ID == id {
			m.messages[chID] = append(list[:i], list[i+1:]...)
			if chID == m.activeCh && m.msgCursor >= len(m.messages[chID]) {
				m.msgCursor = len(m.messages[chID]) - 1
			}
			break
		}
	}
	if m.threadOpen && m.threadCh == chID {
		if m.threadRoot != nil && m.threadRoot.ID == id {
			m.closeThread()
			return
		}
		for i, item := range m.threadReplies {
			if item.ID == id {
				m.threadReplies = append(m.threadReplies[:i], m.threadReplies[i+1:]...)
				if m.threadCursor >= len(m.threadReplies) {
					m.threadCursor = len(m.threadReplies) - 1
				}
				break
			}
		}
	}
}

func (m *Model) indexMessage(msg *client.Message) {
	if m.search == nil || msg == nil || msg.Err != nil {
		return
	}
	chName := ""
	if ch, ok := m.channelByID(msg.Channel); ok {
		chName = ChannelLabel(ch, m.userByName, m.me())
	}
	m.search.Add(msg, chName)
}

func (m *Model) channelByID(id int64) (client.Channel, bool) {
	for _, ch := range m.channels {
		if ch.ID == id {
			return ch, true
		}
	}
	return client.Channel{}, false
}

func (m *Model) selectChannel(chID int64) tea.Cmd {
	m.activeCh = chID
	m.msgScroll = 0
	m.confirmDeleteID = 0
	m.editingMsg = nil
	if m.threadOpen && m.threadCh != chID {
		m.closeThread()
	}
	for i := range m.channels {
		if m.channels[i].ID == chID {
			m.sideCursor = i
			m.channels[i].Unread = 0
			m.composer.Placeholder = "Message " + ChannelLabel(m.channels[i], m.userByName, m.me()) + "… (Enter send · Ctrl+J/Shift+Enter newline · Esc nav)"
			break
		}
	}
	msgs := m.messages[chID]
	m.msgCursor = len(msgs) - 1
	if len(msgs) == 0 && !m.loadingCh[chID] {
		m.loadingCh[chID] = true
		return m.loadHistoryCmd(chID, 0, 0)
	}
	if len(msgs) > 0 {
		var cmds []tea.Cmd
		cmds = append(cmds, m.markReadCmd(chID, msgs[len(msgs)-1].ID))
		if cmd := m.queuePreviewsCmd(msgs); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if m.hasVisibleAnimatedGIF() && !m.gifTickRunning {
			m.gifTickRunning = true
			cmds = append(cmds, gifTickCmd())
		}
		return tea.Batch(cmds...)
	}
	return nil
}

func (m *Model) openThread(chID int64, root *client.Message) tea.Cmd {
	if root == nil {
		return nil
	}
	m.threadOpen = true
	m.threadCh = chID
	m.threadRoot = root
	m.threadReplies = nil
	m.threadCursor = -1
	m.threadMore = false
	m.focus = FocusThread
	m.composer.Blur()
	m.resizeComposer()
	return m.loadHistoryCmd(chID, root.ID, 0)
}

func (m *Model) closeThread() {
	m.threadOpen = false
	m.threadCh = 0
	m.threadRoot = nil
	m.threadReplies = nil
	m.threadCursor = -1
	if m.focus == FocusThread {
		m.focus = FocusMessages
	}
	m.resizeComposer()
}

// ── Async Client Commands ───────────────────────────────────────────────────

func (m *Model) loadHistoryCmd(chID int64, parent, before int) tea.Cmd {
	if m.client == nil {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		msgs, more, err := c.History(ctx, chID, parent, before, 50)
		return historyLoadedMsg{
			channel: chID,
			parent:  parent,
			before:  before,
			msgs:    sanitizeMessages(msgs),
			more:    more,
			err:     err,
		}
	}
}

func (m *Model) markReadCmd(chID int64, msgID int) tea.Cmd {
	if m.client == nil || msgID <= 0 {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.MarkRead(ctx, chID, msgID)
		return nil
	}
}

func (m *Model) sendTextCmd(chID int64, parent int, text string, edit *client.Message) tea.Cmd {
	if m.client == nil {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if edit != nil {
			err := c.Edit(ctx, edit, text)
			return actionResultMsg{flash: "Message edited", err: err}
		}
		var err error
		if parent > 0 {
			_, err = c.Reply(ctx, chID, parent, text)
		} else {
			_, err = c.Send(ctx, chID, text)
		}
		return actionResultMsg{err: err}
	}
}

func (m *Model) reactCmd(msg *client.Message, emoji string) tea.Cmd {
	if m.client == nil || msg == nil {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := c.React(ctx, msg, emoji)
		return actionResultMsg{err: err}
	}
}

func (m *Model) deleteMsgCmd(id int) tea.Cmd {
	if m.client == nil || id <= 0 {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := c.Delete(ctx, id)
		return actionResultMsg{flash: "Message deleted", err: err}
	}
}

func (m *Model) votePollCmd(msg *client.Message, optID string) tea.Cmd {
	if m.client == nil || msg == nil {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := c.Vote(ctx, msg, optID)
		return actionResultMsg{flash: "Vote recorded", err: err}
	}
}

func (m *Model) sendPollCmd(chID int64, question string, options []string) tea.Cmd {
	if m.client == nil {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := c.SendPoll(ctx, chID, question, options, false, false, time.Time{})
		return actionResultMsg{flash: "Encrypted poll created", err: err}
	}
}

func (m *Model) openDMCmd(user string) tea.Cmd {
	if m.client == nil {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ch, err := c.OpenDM(ctx, user)
		return dmOpenedMsg{ch: ch, err: err}
	}
}

func (m *Model) uploadFileCmd(chID int64, rawPath, caption string) tea.Cmd {
	if m.client == nil {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		p := expandHome(strings.TrimSpace(rawPath))
		data, err := os.ReadFile(p)
		if err != nil {
			return actionResultMsg{err: fmt.Errorf("read %s: %w", p, err)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_, err = c.SendFile(ctx, chID, filepath.Base(p), data, caption)
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{flash: fmt.Sprintf("Uploaded encrypted %s (%s)", filepath.Base(p), render.HumanBytes(int64(len(data))))}
	}
}

func (m *Model) downloadAttachmentCmd(a e2e.Attachment, destDir string) tea.Cmd {
	if m.client == nil {
		return nil
	}
	c := m.client
	dir := destDir
	if dir == "" {
		dir = m.downloadDir
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		plain, err := c.Download(ctx, a)
		if err != nil {
			return actionResultMsg{err: fmt.Errorf("download %s: %w", a.Name, err)}
		}
		// M-4: never trust the sender's filename for the destination path.
		dst, err := createUnique(dir, sanitizeDownloadName(a.Name), plain)
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{flash: fmt.Sprintf("Decrypted & saved %s (%s)", dst, render.HumanBytes(int64(len(plain))))}
	}
}

func (m *Model) playAttachmentCmd(a e2e.Attachment) tea.Cmd {
	if m.client == nil {
		return nil
	}
	c := m.client
	vault := m.tempVault
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		plain, err := c.Download(ctx, a)
		if err != nil {
			return actionResultMsg{err: fmt.Errorf("download %s: %w", a.Name, err)}
		}
		// M-9: the handed-off file's extension (and so the program the OS
		// picks) comes only from sniffing the decrypted bytes against an
		// allowlist of media containers, never from the sender's name/type.
		kind, ext := media.SniffMedia(plain)
		if kind == "" {
			return actionResultMsg{err: fmt.Errorf("%s is not a recognized image, audio or video file — press o to save it instead", a.Name)}
		}
		isAV := kind != media.KindImage
		dst, err := vault.Write("attachment"+ext, plain)
		if err != nil {
			return actionResultMsg{err: err}
		}
		player, err := media.OpenExternal(dst, isAV)
		if err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{flash: fmt.Sprintf("Opened %s in %s", a.Name, player)}
	}
}

func (m *Model) openLinkCmd(rawURL string) tea.Cmd {
	return func() tea.Msg {
		if err := media.OpenURL(rawURL); err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{flash: "Opened " + truncateStr(rawURL, 60)}
	}
}

func (m *Model) queuePreviewsCmd(msgs []*client.Message) tea.Cmd {
	if m.client == nil || len(msgs) == 0 || !media.InlineEnabled() {
		return nil
	}
	maxCols := min(58, max(24, m.mainPaneWidth()-8))
	maxRows := 16
	var cmds []tea.Cmd
	for _, msg := range msgs {
		if msg == nil || msg.Err != nil {
			continue
		}
		for _, att := range msg.Attachments {
			if att.URL == "" || m.previews[att.URL] != nil || m.previewLoading[att.URL] || m.previewFailed[att.URL] {
				continue
			}
			// M-8: unknown sizes are not auto-previewed, and only allowlisted
			// media kinds are; the bytes are re-checked after download.
			kind := media.SafeMediaKind(att.Type, att.Name)
			isImg := kind == media.KindImage && att.Size > 0 && att.Size <= media.MaxInlineImageBytes
			isVid := kind == media.KindVideo && att.Size > 0 && att.Size <= media.MaxVideoThumbBytes
			if !isImg && !isVid {
				continue
			}
			m.previewLoading[att.URL] = true
			a := att
			c := m.client
			cmds = append(cmds, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				// Ciphertext is the declared size plus encryption overhead.
				plain, err := c.DownloadLimit(ctx, a, a.Size+64<<10)
				if err != nil {
					return mediaPreviewMsg{url: a.URL, err: err}
				}
				if int64(len(plain)) > a.Size {
					return mediaPreviewMsg{url: a.URL, err: fmt.Errorf("attachment larger than declared size")}
				}
				kind, _ := media.SniffMedia(plain)
				var prev *media.Preview
				switch {
				case isImg && kind == media.KindImage:
					prev, err = media.DecodeImage(plain, a.Type, a.Name, maxCols, maxRows)
				case isVid && kind == media.KindVideo:
					prev, err = media.ExtractVideoThumb(ctx, plain, maxCols, maxRows)
				default:
					err = fmt.Errorf("attachment content does not match its type")
				}
				return mediaPreviewMsg{url: a.URL, preview: prev, err: err}
			})
			if len(cmds) >= 6 {
				return tea.Batch(cmds...)
			}
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func (m *Model) hasVisibleAnimatedGIF() bool {
	check := func(list []*client.Message) bool {
		for _, msg := range list {
			if msg == nil {
				continue
			}
			for _, a := range msg.Attachments {
				if p := m.previews[a.URL]; p != nil && p.Animated {
					return true
				}
			}
		}
		return false
	}
	if check(m.messages[m.activeCh]) {
		return true
	}
	if m.threadOpen {
		if m.threadRoot != nil && check([]*client.Message{m.threadRoot}) {
			return true
		}
		if check(m.threadReplies) {
			return true
		}
	}
	return false
}

func (m *Model) approveKeyCmd(username string) tea.Cmd {
	if m.client == nil {
		return nil
	}
	c := m.client
	return func() tea.Msg {
		if err := c.ApproveKey(username); err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{flash: "Approved new security key for @" + username}
	}
}

// ── Keyboard & Mouse Handling ───────────────────────────────────────────────

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.overlay != OverlayNone {
		return m, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.moveMsgCursor(-1)
	case tea.MouseButtonWheelDown:
		m.moveMsgCursor(1)
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Always allow hard quit.
	if key == "ctrl+c" || key == "ctrl+q" {
		return m, m.quitCmd()
	}

	// Delete confirmation prompt intercepts y/n/esc.
	if m.confirmDeleteID > 0 {
		id := m.confirmDeleteID
		m.confirmDeleteID = 0
		if key == "y" || key == "Y" || key == "enter" {
			return m, m.deleteMsgCmd(id)
		}
		return m, m.setFlash("Delete cancelled", false)
	}

	// Active modal overlay gets priority.
	if m.overlay != OverlayNone {
		return m.handleOverlayKey(msg)
	}

	// Global shortcuts available from every focus mode.
	switch key {
	case "ctrl+k":
		m.openSwitcher()
		return m, nil
	case "ctrl+f":
		m.openSearch("")
		return m, nil
	case "ctrl+v":
		m.openSafetyOverlay("")
		return m, nil
	case "ctrl+u":
		m.openUploadOverlay()
		return m, nil
	case "ctrl+b":
		m.showSidebar = !m.showSidebar
		m.resizeComposer()
		return m, nil
	case "ctrl+t":
		if m.threadOpen {
			m.closeThread()
			return m, nil
		}
		if sel := m.selectedMessage(); sel != nil {
			return m, m.openThread(m.activeCh, sel)
		}
		return m, nil
	case "alt+up":
		return m, m.cycleChannel(-1)
	case "alt+down":
		return m, m.cycleChannel(1)
	}

	if m.focus == FocusComposer {
		return m.handleComposerKey(msg)
	}
	return m.handleNavKey(msg)
}

func (m *Model) handleComposerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		if len(m.completions) > 0 {
			m.completions = nil
			m.compIdx = 0
			return m, nil
		}
		if m.editingMsg != nil {
			m.editingMsg = nil
			m.composer.Reset()
			return m, m.setFlash("Edit cancelled", false)
		}
		if m.editingSched != nil {
			m.editingSched = nil
			m.composer.Reset()
			return m, m.setFlash("Edit of the scheduled message cancelled", false)
		}
		if m.quoting != nil {
			m.quoting = nil
			return m, m.setFlash("Quote cancelled", false)
		}
		m.focus = FocusMessages
		m.composer.Blur()
		return m, nil

	case "tab":
		if len(m.completions) > 0 {
			m.applyCompletion()
			return m, nil
		}
		m.cycleFocus(1)
		return m, nil

	case "shift+tab":
		m.cycleFocus(-1)
		return m, nil

	case "up":
		if len(m.completions) > 0 {
			m.compIdx = (m.compIdx - 1 + len(m.completions)) % len(m.completions)
			return m, nil
		}
	case "down":
		if len(m.completions) > 0 {
			m.compIdx = (m.compIdx + 1) % len(m.completions)
			return m, nil
		}

	case "shift+enter", "ctrl+j", "alt+enter":
		m.composer.InsertRune('\n')
		m.refreshCompletions()
		return m, nil

	case "enter":
		if len(m.completions) > 0 {
			m.applyCompletion()
			return m, nil
		}
		return m.submitComposer()
	}

	var cmd tea.Cmd
	m.composer, cmd = m.composer.Update(msg)
	m.refreshCompletions()

	// Send throttled typing indicator when user types in composer.
	if m.client != nil && m.connected && strings.TrimSpace(m.composer.Value()) != "" && time.Since(m.lastTypingSent) > 3*time.Second {
		m.lastTypingSent = time.Now()
		chID := m.activeCh
		parent := 0
		if m.threadOpen && m.threadRoot != nil && m.composerTargetsThread() {
			parent = m.threadRoot.ID
		}
		c := m.client
		typingCmd := func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = c.Typing(ctx, chID, parent)
			return nil
		}
		return m, tea.Batch(cmd, typingCmd)
	}
	return m, cmd
}

func (m *Model) composerTargetsThread() bool {
	return m.threadOpen && m.threadRoot != nil && m.editingMsg == nil && m.threadCh == m.activeCh
}

func (m *Model) submitComposer() (tea.Model, tea.Cmd) {
	raw := strings.TrimSpace(m.composer.Value())
	if raw == "" {
		return m, nil
	}
	if s := m.editingSched; s != nil {
		m.editingSched = nil
		m.composer.Reset()
		m.completions = nil
		return m, m.saveScheduledEditCmd(s, raw)
	}
	if cmd, ok := ParseSlashCommand(raw); ok && m.editingMsg == nil {
		m.composer.Reset()
		m.completions = nil
		return m.execSlashCommand(cmd)
	}
	if m.editingMsg == nil && strings.HasPrefix(raw, "/") {
		bc, args, ok, errText := ResolveBotCommand(raw, m.commandsHere())
		if errText != "" {
			return m, m.setFlash(errText, true)
		}
		if ok {
			ch, parent := m.composerConv()
			m.composer.Reset()
			m.completions = nil
			return m, m.runBotCommandCmd(bc, args, ch, parent)
		}
	}

	if m.quoting != nil && m.editingMsg == nil {
		m.composer.Reset()
		m.completions = nil
		return m, m.sendQuoteCmd(raw)
	}

	chID := m.activeCh
	if chID == 0 {
		return m, m.setFlash("No active channel", true)
	}
	parent := 0
	if m.composerTargetsThread() {
		parent = m.threadRoot.ID
	}
	edit := m.editingMsg
	m.editingMsg = nil
	m.composer.Reset()
	m.completions = nil
	return m, m.sendTextCmd(chID, parent, raw, edit)
}

func (m *Model) execSlashCommand(cmd SlashCommand) (tea.Model, tea.Cmd) {
	switch cmd.Name {
	case "quit":
		return m, m.quitCmd()
	case "logout":
		if m.onLogout == nil {
			return m, m.setFlash("Logout is not configured", true)
		}
		fn := m.onLogout
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return logoutDoneMsg{err: fn(ctx)}
		}
	case "help":
		m.overlay = OverlayHelp
		m.composer.Blur()
		return m, nil
	case "search":
		m.openSearch(cmd.Args)
		return m, nil
	case "verify":
		m.openSafetyOverlay(strings.TrimPrefix(cmd.Args, "@"))
		return m, nil
	case "approve":
		who := strings.TrimPrefix(strings.TrimSpace(cmd.Args), "@")
		if who == "" {
			return m, m.setFlash("Usage: /approve <username>", true)
		}
		return m, m.approveKeyCmd(who)
	case "dm":
		who := strings.TrimPrefix(strings.TrimSpace(cmd.Args), "@")
		if who == "" {
			return m, m.setFlash("Usage: /dm <username>", true)
		}
		return m, m.openDMCmd(who)
	case "upload":
		if cmd.Args == "" {
			m.openUploadOverlay()
			return m, nil
		}
		path, caption, _ := strings.Cut(cmd.Args, " ")
		return m, m.uploadFileCmd(m.activeCh, path, strings.TrimSpace(caption))
	case "download":
		sel := m.selectedMessage()
		if sel == nil || len(sel.Attachments) == 0 {
			return m, m.setFlash("Select a message with an attachment first", true)
		}
		if cmd.Args != "" {
			return m, m.downloadAttachmentCmd(sel.Attachments[0], expandHome(cmd.Args))
		}
		m.openDownloadOverlay(sel.Attachments[0])
		return m, nil
	case "play", "open":
		sel := m.selectedMessage()
		if sel != nil && len(sel.Attachments) > 0 {
			return m, tea.Batch(
				m.setFlash("Decrypting "+sel.Attachments[0].Name+"…", false),
				m.playAttachmentCmd(sel.Attachments[0]),
			)
		}
		if sel != nil {
			if links := render.ExtractLinks(sel.Text); len(links) > 0 {
				return m, m.openLinkCmd(links[0])
			}
		}
		return m, m.setFlash("Select a message with an attachment or link first", true)
	case "react":
		sel := m.selectedMessage()
		if sel == nil || cmd.Args == "" {
			return m, m.setFlash("Usage: /react <emoji> (with a message selected)", true)
		}
		emoji := render.ReplaceShortcodes(strings.TrimSpace(cmd.Args))
		return m, m.reactCmd(sel, emoji)
	case "poll":
		q, opts := ParsePollArgs(cmd.Args)
		if q == "" || len(opts) < 2 {
			return m, m.setFlash(`Usage: /poll "Question" "Option 1" "Option 2"`, true)
		}
		return m, m.sendPollCmd(m.activeCh, q, opts)
	case "act":
		sel := m.selectedMessage()
		n, err := strconv.Atoi(strings.TrimSpace(cmd.Args))
		if sel == nil || err != nil {
			return m, m.setFlash("Usage: /act <number> (with a bot message selected)", true)
		}
		return m, m.actOn(sel, n)
	case "scheduled":
		return m, m.openScheduledOverlay()
	case "schedule":
		if cmd.Args == "" {
			return m, m.setFlash("Usage: /schedule <when> <message> · "+ScheduleUsage, true)
		}
		return m, m.scheduleCmd(cmd.Args)
	case "fav", "move":
		ch, ok := m.activeChannel()
		if !ok {
			return m, m.setFlash("No active conversation", true)
		}
		if cmd.Name == "fav" {
			return m, m.toggleFavourite(ch)
		}
		m.openMoveOverlay(ch)
		return m, nil
	case "sections":
		m.openSectionsOverlay()
		return m, nil
	case "dismiss":
		if m.dismissEphemerals() == 0 {
			return m, m.setFlash("Nothing to dismiss here", false)
		}
		return m, nil
	case "quote":
		if m.quoting != nil && cmd.Args != "" {
			return m, m.sendQuoteCmd(cmd.Args)
		}
		return m, m.setFlash(quoteHint, true)
	case "jump":
		ref, ok := render.ParsePermalink(cmd.Args, m.serverURL)
		if !ok {
			return m, m.setFlash("Invalid hytte permalink", true)
		}
		return m, m.jumpToRef(ref)
	}
	return m, nil
}

func (m *Model) handleNavKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "q":
		return m, m.quitCmd()
	case "?":
		m.overlay = OverlayHelp
		return m, nil
	case "i", "a":
		m.focus = FocusComposer
		return m, m.composer.Focus()
	case "tab":
		m.cycleFocus(1)
		return m, nil
	case "shift+tab":
		m.cycleFocus(-1)
		return m, nil
	case "h", "left":
		m.cycleFocus(-1)
		return m, nil
	case "l", "right":
		m.cycleFocus(1)
		return m, nil
	case "[":
		return m, m.cycleChannel(-1)
	case "]":
		return m, m.cycleChannel(1)
	case "/":
		m.openSearch("")
		return m, nil
	case "esc":
		if m.threadOpen && m.focus == FocusThread {
			m.closeThread()
			return m, nil
		}
		m.focus = FocusComposer
		return m, m.composer.Focus()
	}

	switch m.focus {
	case FocusSidebar:
		switch key {
		case "j", "down":
			if len(m.channels) > 0 && m.sideCursor < len(m.channels)-1 {
				m.sideCursor++
			}
		case "k", "up":
			if m.sideCursor > 0 {
				m.sideCursor--
			}
		case "g":
			m.sideCursor = 0
		case "G":
			if len(m.channels) > 0 {
				m.sideCursor = len(m.channels) - 1
			}
		case "enter":
			if m.sideCursor >= 0 && m.sideCursor < len(m.channels) {
				chID := m.channels[m.sideCursor].ID
				m.focus = FocusMessages
				return m, m.selectChannel(chID)
			}
		case "f", "m", "K", "J", "shift+up", "shift+down":
			if m.sideCursor < 0 || m.sideCursor >= len(m.channels) {
				return m, nil
			}
			ch := m.channels[m.sideCursor]
			switch key {
			case "f":
				return m, m.toggleFavourite(ch)
			case "m":
				m.openMoveOverlay(ch)
				return m, nil
			case "K", "shift+up":
				return m, m.moveInSection(ch, -1)
			default:
				return m, m.moveInSection(ch, 1)
			}
		case "S":
			m.openSectionsOverlay()
		}
		return m, nil

	case FocusMessages, FocusThread:
		switch key {
		case "j", "down":
			m.moveMsgCursor(1)
			return m, nil
		case "k", "up":
			cmd := m.moveMsgCursor(-1)
			return m, cmd
		case "pgdown":
			m.moveMsgCursor(10)
			return m, nil
		case "pgup":
			cmd := m.moveMsgCursor(-10)
			return m, cmd
		case "g":
			return m, m.jumpTopAndLoadOlder()
		case "G":
			m.jumpBottom()
			return m, nil
		case "enter", "t":
			if m.focus == FocusMessages {
				if sel := m.selectedMessage(); sel != nil {
					return m, m.openThread(m.activeCh, sel)
				}
			} else {
				m.focus = FocusComposer
				return m, m.composer.Focus()
			}
		case "r":
			if sel := m.selectedMessage(); sel != nil {
				m.openReactOverlay()
			}
			return m, nil
		case "e":
			sel := m.selectedMessage()
			if sel == nil {
				return m, nil
			}
			if !strings.EqualFold(sel.Author, m.me()) {
				return m, m.setFlash("You can only edit your own messages", true)
			}
			m.editingMsg = sel
			m.quoting = nil
			m.editingSched = nil
			m.composer.SetValue(sel.Text)
			m.focus = FocusComposer
			return m, m.composer.Focus()
		case "Q":
			return m, m.startQuote(m.selectedMessage())
		case "d":
			sel := m.selectedMessage()
			if sel == nil {
				return m, nil
			}
			if !strings.EqualFold(sel.Author, m.me()) {
				return m, m.setFlash("You can only delete your own messages", true)
			}
			m.confirmDeleteID = sel.ID
			return m, nil
		case "y":
			if sel := m.selectedMessage(); sel != nil {
				link := render.BuildPermalink(m.serverURL, sel.Channel, sel.ID, sel.Parent)
				m.copyClipboard(link)
				return m, m.setFlash("Copied permalink: "+link, false)
			}
		case "Y":
			if sel := m.selectedMessage(); sel != nil && sel.Text != "" {
				m.copyClipboard(sel.Text)
				return m, m.setFlash("Copied message text to clipboard", false)
			}
		case "o", "w":
			sel := m.selectedMessage()
			if sel == nil || len(sel.Attachments) == 0 {
				return m, m.setFlash("Selected message has no attachment", true)
			}
			m.openDownloadOverlay(sel.Attachments[0])
			return m, nil
		case "p":
			sel := m.selectedMessage()
			if sel == nil || len(sel.Attachments) == 0 {
				return m, m.setFlash("Selected message has no media attachment", true)
			}
			return m, tea.Batch(
				m.setFlash("Decrypting "+sel.Attachments[0].Name+"…", false),
				m.playAttachmentCmd(sel.Attachments[0]),
			)
		case "L":
			sel := m.selectedMessage()
			if sel != nil {
				if links := render.ExtractLinks(sel.Text); len(links) > 0 {
					return m, m.openLinkCmd(links[0])
				}
			}
			return m, m.setFlash("Selected message contains no web link", true)
		case "J":
			sel := m.selectedMessage()
			if sel != nil {
				refs := render.ExtractPermalinks(sel.Text, m.serverURL)
				if len(refs) > 0 {
					return m, m.jumpToRef(refs[0])
				}
			}
			return m, m.setFlash("Selected message contains no jump mark", true)
		case "1", "2", "3", "4", "5", "6", "7", "8", "9":
			sel := m.selectedMessage()
			if sel != nil && sel.Poll != nil {
				idx := int(key[0] - '1')
				if idx >= 0 && idx < len(sel.Poll.Options) {
					return m, m.votePollCmd(sel, sel.Poll.Options[idx].ID)
				}
			}
			if sel != nil && sel.UI != nil {
				return m, m.actOn(sel, int(key[0]-'0'))
			}
		}
	}
	return m, nil
}

func (m *Model) moveMsgCursor(delta int) tea.Cmd {
	if m.focus == FocusThread && m.threadOpen {
		if len(m.threadReplies) == 0 {
			return nil
		}
		if m.threadCursor < 0 {
			m.threadCursor = len(m.threadReplies) - 1
		}
		m.threadCursor += delta
		if m.threadCursor < 0 {
			m.threadCursor = 0
			if m.threadMore && m.threadRoot != nil {
				return m.loadHistoryCmd(m.threadCh, m.threadRoot.ID, m.threadReplies[0].ID)
			}
		}
		if m.threadCursor >= len(m.threadReplies) {
			m.threadCursor = len(m.threadReplies) - 1
		}
		return nil
	}
	msgs := m.activeMessages()
	if len(msgs) == 0 {
		return nil
	}
	if m.msgCursor < 0 {
		m.msgCursor = len(msgs) - 1
	}
	m.msgCursor += delta
	if m.msgCursor < 0 {
		m.msgCursor = 0
		if m.hasMore[m.activeCh] && !m.loadingCh[m.activeCh] {
			m.loadingCh[m.activeCh] = true
			return m.loadHistoryCmd(m.activeCh, 0, msgs[0].ID)
		}
	}
	if m.msgCursor >= len(msgs) {
		m.msgCursor = len(msgs) - 1
	}
	return nil
}

func (m *Model) jumpTopAndLoadOlder() tea.Cmd {
	if m.focus == FocusThread && m.threadOpen {
		m.threadCursor = 0
		if m.threadMore && len(m.threadReplies) > 0 && m.threadRoot != nil {
			return m.loadHistoryCmd(m.threadCh, m.threadRoot.ID, m.threadReplies[0].ID)
		}
		return nil
	}
	msgs := m.activeMessages()
	m.msgCursor = 0
	if len(msgs) > 0 && m.hasMore[m.activeCh] && !m.loadingCh[m.activeCh] {
		m.loadingCh[m.activeCh] = true
		return m.loadHistoryCmd(m.activeCh, 0, msgs[0].ID)
	}
	return nil
}

func (m *Model) jumpBottom() {
	if m.focus == FocusThread && m.threadOpen {
		m.threadCursor = len(m.threadReplies) - 1
		return
	}
	m.msgCursor = len(m.activeMessages()) - 1
	m.msgScroll = 0
}

func (m *Model) cycleFocus(dir int) {
	order := []Focus{}
	if m.sidebarWidth() > 0 {
		order = append(order, FocusSidebar)
	}
	order = append(order, FocusMessages)
	if m.threadOpen {
		order = append(order, FocusThread)
	}
	order = append(order, FocusComposer)
	idx := 0
	for i, f := range order {
		if f == m.focus {
			idx = i
			break
		}
	}
	next := order[(idx+dir+len(order))%len(order)]
	m.focus = next
	if next == FocusComposer {
		m.composer.Focus()
	} else {
		m.composer.Blur()
	}
}

func (m *Model) cycleChannel(dir int) tea.Cmd {
	if len(m.channels) == 0 {
		return nil
	}
	idx := 0
	for i, ch := range m.channels {
		if ch.ID == m.activeCh {
			idx = i
			break
		}
	}
	next := m.channels[(idx+dir+len(m.channels))%len(m.channels)]
	return m.selectChannel(next.ID)
}

func (m *Model) jumpToRef(ref render.PermalinkRef) tea.Cmd {
	var cmds []tea.Cmd
	if ref.Channel != m.activeCh {
		if _, ok := m.channelByID(ref.Channel); !ok {
			return m.setFlash("Referenced channel is not accessible", true)
		}
		if cmd := m.selectChannel(ref.Channel); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	targetRoot := ref.ID
	if ref.Parent > 0 {
		targetRoot = ref.Parent
	}
	for i, msg := range m.messages[ref.Channel] {
		if msg.ID == targetRoot {
			m.msgCursor = i
			m.focus = FocusMessages
			m.composer.Blur()
			if ref.Parent > 0 {
				cmds = append(cmds, m.openThread(ref.Channel, msg))
			}
			cmds = append(cmds, m.setFlash(fmt.Sprintf("Jumped to message #%d", ref.ID), false))
			return tea.Batch(cmds...)
		}
	}
	cmds = append(cmds, m.setFlash(fmt.Sprintf("Switched to channel #%d (load older history with g to reach #%d)", ref.Channel, ref.ID), false))
	return tea.Batch(cmds...)
}

// ── Overlays (Quick Switcher, Search, Safety Numbers, Upload, React, Help) ──

func (m *Model) openSwitcher() {
	m.overlay = OverlaySwitcher
	m.composer.Blur()
	m.modalInput.Reset()
	m.modalInput.Placeholder = "Jump to channel, DM, or person…"
	m.modalInput.Focus()
	m.modalCursor = 0
	m.switcherItems = RankSwitcher("", m.channels, m.users, m.me())
}

func (m *Model) openSearch(initial string) {
	m.overlay = OverlaySearch
	m.composer.Blur()
	m.modalInput.SetValue(initial)
	m.modalInput.Placeholder = "Search local encrypted history (from: in: has:file is:thread)…"
	m.modalInput.Focus()
	m.modalCursor = 0
	if m.search != nil && initial != "" {
		m.searchHits = m.search.Search(initial, 30)
	} else {
		m.searchHits = nil
	}
}

func (m *Model) openSafetyOverlay(filter string) {
	m.overlay = OverlaySafety
	m.composer.Blur()
	m.modalInput.SetValue(filter)
	m.modalInput.Placeholder = "Filter user (press a to approve changed key)…"
	m.modalInput.Focus()
	m.modalCursor = 0
	m.refreshSafetyUsers()
}

func (m *Model) refreshSafetyUsers() {
	q := strings.ToLower(strings.TrimSpace(m.modalInput.Value()))
	var out []client.User
	for _, u := range m.users {
		if u.Deleted || strings.EqualFold(u.Name, m.me()) || u.CurrentKey() == nil {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(u.Name+" "+u.DisplayName()), q) {
			continue
		}
		out = append(out, u)
	}
	m.safetyUsers = out
	if m.modalCursor >= len(m.safetyUsers) {
		m.modalCursor = max(0, len(m.safetyUsers)-1)
	}
}

func (m *Model) openUploadOverlay() {
	m.overlay = OverlayUpload
	m.composer.Blur()
	m.picker = newFilePicker(PickerUpload, m.uploadDir, e2e.Attachment{})
	m.modalInput.Reset()
	m.modalInput.Placeholder = "Filter files… (↑/↓ move · Enter open/pick · Backspace up · ~ home · . hidden)"
	m.modalInput.Focus()
}

func (m *Model) openDownloadOverlay(att e2e.Attachment) {
	m.overlay = OverlayDownload
	m.composer.Blur()
	m.picker = newFilePicker(PickerDownload, m.downloadDir, att)
	m.modalInput.Reset()
	m.modalInput.Placeholder = "Filter folders… (Enter save/open · s save here · Backspace up · ~ home)"
	m.modalInput.Focus()
}

func (m *Model) openReactOverlay() {
	m.overlay = OverlayReact
	m.composer.Blur()
	m.modalInput.Reset()
	m.modalInput.Placeholder = "Pick 1-6 (👍 🎉 🚀 🔥 👀 ✅) or type :emoji: / unicode"
	m.modalInput.Focus()
}

func (m *Model) closeOverlay() {
	m.overlay = OverlayNone
	m.picker = nil
	m.modalInput.Blur()
	if m.focus == FocusComposer {
		m.composer.Focus()
	}
}

var quickReactPalette = []string{"👍", "🎉", "🚀", "🔥", "👀", "✅"}

func (m *Model) handleOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "esc" && m.prompt != "" {
		m.prompt = ""
		m.modalInput.Reset()
		return m, nil
	}
	if key == "esc" {
		if (m.overlay == OverlayUpload || m.overlay == OverlayDownload) && m.picker != nil {
			if m.picker.CaptionStep {
				m.picker.CaptionStep = false
				m.picker.SelectedFile = ""
				m.modalInput.Reset()
				m.modalInput.Placeholder = "Filter files… (↑/↓ move · Enter open/pick · Backspace up · ~ home · . hidden)"
				return m, nil
			}
			if m.modalInput.Value() != "" {
				m.modalInput.Reset()
				m.picker.Filter = ""
				m.picker.Reload()
				return m, nil
			}
		}
		m.closeOverlay()
		return m, nil
	}

	switch m.overlay {
	case OverlayScheduled:
		return m, m.handleScheduledKey(msg)
	case OverlaySections:
		return m, m.handleSectionsKey(msg)
	case OverlayMove:
		return m, m.handleMoveKey(msg)
	case OverlayHelp:
		if key == "?" || key == "q" || key == "enter" {
			m.closeOverlay()
		}
		return m, nil

	case OverlaySwitcher:
		switch key {
		case "up", "ctrl+p":
			if m.modalCursor > 0 {
				m.modalCursor--
			}
			return m, nil
		case "down", "ctrl+n":
			if m.modalCursor < len(m.switcherItems)-1 {
				m.modalCursor++
			}
			return m, nil
		case "tab":
			q := m.modalInput.Value()
			m.openSearch(q)
			return m, nil
		case "enter":
			if m.modalCursor >= 0 && m.modalCursor < len(m.switcherItems) {
				it := m.switcherItems[m.modalCursor]
				m.closeOverlay()
				if it.Kind == "user" {
					return m, m.openDMCmd(it.Username)
				}
				return m, m.selectChannel(it.ChannelID)
			}
			m.closeOverlay()
			return m, nil
		}
		var cmd tea.Cmd
		m.modalInput, cmd = m.modalInput.Update(msg)
		m.switcherItems = RankSwitcher(m.modalInput.Value(), m.channels, m.users, m.me())
		m.modalCursor = 0
		return m, cmd

	case OverlaySearch:
		switch key {
		case "up", "ctrl+p":
			if m.modalCursor > 0 {
				m.modalCursor--
			}
			return m, nil
		case "down", "ctrl+n":
			if m.modalCursor < len(m.searchHits)-1 {
				m.modalCursor++
			}
			return m, nil
		case "enter":
			if m.modalCursor >= 0 && m.modalCursor < len(m.searchHits) {
				hit := m.searchHits[m.modalCursor]
				m.closeOverlay()
				return m, m.jumpToRef(render.PermalinkRef{Channel: hit.Channel, Parent: hit.Parent, ID: hit.ID})
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.modalInput, cmd = m.modalInput.Update(msg)
		if m.search != nil {
			m.searchHits = m.search.Search(m.modalInput.Value(), 30)
		}
		m.modalCursor = 0
		return m, cmd

	case OverlaySafety:
		switch key {
		case "up", "ctrl+p":
			if m.modalCursor > 0 {
				m.modalCursor--
			}
			return m, nil
		case "down", "ctrl+n":
			if m.modalCursor < len(m.safetyUsers)-1 {
				m.modalCursor++
			}
			return m, nil
		case "ctrl+a", "enter":
			if m.modalCursor >= 0 && m.modalCursor < len(m.safetyUsers) {
				u := m.safetyUsers[m.modalCursor]
				if m.client != nil && m.client.KeyChanged(u.Name) {
					return m, m.approveKeyCmd(u.Name)
				}
				if m.client != nil {
					if sn, err := m.client.SafetyNumber(u.Name); err == nil {
						m.copyClipboard(sn)
						return m, m.setFlash("Copied safety number for @"+u.Name, false)
					}
				}
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.modalInput, cmd = m.modalInput.Update(msg)
		m.refreshSafetyUsers()
		return m, cmd

	case OverlayUpload, OverlayDownload:
		return m.handlePickerKey(msg)

	case OverlayReact:
		if m.modalInput.Value() == "" && len(key) == 1 && key[0] >= '1' && key[0] <= '6' {
			em := quickReactPalette[int(key[0]-'1')]
			sel := m.selectedMessage()
			m.closeOverlay()
			return m, m.reactCmd(sel, em)
		}
		if key == "enter" {
			em := render.ReplaceShortcodes(strings.TrimSpace(m.modalInput.Value()))
			sel := m.selectedMessage()
			m.closeOverlay()
			if em == "" || sel == nil {
				return m, nil
			}
			return m, m.reactCmd(sel, em)
		}
		var cmd tea.Cmd
		m.modalInput, cmd = m.modalInput.Update(msg)
		return m, cmd
	}
	return m, nil
}

// ── Helpers ─────────────────────────────────────────────────────────────────

func (m *Model) refreshCompletions() {
	val := m.composer.Value()
	if sc := slashCompletions(val, m.commandsHere(), 6); sc != nil {
		m.completions = sc
		m.compIdx = 0
		return
	}
	m.completions = ActiveCompletions(val, m.users, m.me(), 6)
	if g := groupCompletions(val, m.groups, 0); len(g) > 0 {
		m.completions = append(g, m.completions...)
		if len(m.completions) > 6 {
			m.completions = m.completions[:6]
		}
	}
	if m.compIdx >= len(m.completions) {
		m.compIdx = 0
	}
}

func (m *Model) applyCompletion() {
	if len(m.completions) == 0 {
		return
	}
	c := m.completions[m.compIdx]
	val := m.composer.Value()
	if c.Start <= len(val) {
		m.composer.SetValue(val[:c.Start] + c.Insert)
		m.composer.CursorEnd()
	}
	m.completions = nil
	m.compIdx = 0
}

func (m *Model) copyClipboard(text string) {
	if m.clipboardOut != nil {
		_, _ = osc52.New(text).WriteTo(m.clipboardOut)
	}
}

func appendUniqueMessage(list []*client.Message, msg *client.Message) []*client.Message {
	for i, existing := range list {
		if existing.ID == msg.ID {
			list[i] = msg
			return list
		}
	}
	return append(list, msg)
}

func mergeMessages(older, newer []*client.Message) []*client.Message {
	seen := make(map[int]bool, len(older)+len(newer))
	out := make([]*client.Message, 0, len(older)+len(newer))
	for _, m := range older {
		if !seen[m.ID] {
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	for _, m := range newer {
		if !seen[m.ID] {
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	return out
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
