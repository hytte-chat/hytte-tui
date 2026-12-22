package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte-tui/internal/search"
	"hyttechat.com/hytte-tui/internal/theme"
	"hyttechat.com/hytte/pkg/client"
)

// View renders the full Nord-themed hytte terminal interface.
func (m *Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return "Starting hytte-tui…"
	}
	top := m.renderTopBar()
	warn := m.renderKeyWarningBanner()
	status := m.renderStatusBar()

	topH := lipgloss.Height(top)
	warnH := 0
	if warn != "" {
		warnH = lipgloss.Height(warn)
	}
	statusH := lipgloss.Height(status)
	bodyH := m.height - topH - warnH - statusH
	if bodyH < 8 {
		bodyH = 8
	}

	var cols []string
	if sw := m.sidebarWidth(); sw > 0 {
		cols = append(cols, m.renderSidebar(sw, bodyH))
	}
	cols = append(cols, m.renderMainColumn(m.mainPaneWidth(), bodyH))
	if tw := m.threadWidth(); tw > 0 {
		cols = append(cols, m.renderThreadPane(tw, bodyH))
	}

	body := lipgloss.JoinHorizontal(lipgloss.Top, cols...)
	var sections []string
	sections = append(sections, top)
	if warn != "" {
		sections = append(sections, warn)
	}
	sections = append(sections, body, status)
	screen := lipgloss.JoinVertical(lipgloss.Left, sections...)

	if m.overlay != OverlayNone {
		return m.renderOverlay(screen)
	}
	return screen
}

func (m *Model) renderTopBar() string {
	brand := m.styles.TopBrand.Render("⌂ hytte")
	chTitle := "loading…"
	topic := ""
	keyBadge := ""
	if ch, ok := m.activeChannel(); ok {
		chTitle = ChannelLabel(ch, m.userByName, m.me())
		if ch.Topic != "" {
			topic = " · " + truncateStr(ch.Topic, 40)
		}
		if peer := DMPeer(ch, m.me()); peer != "" && m.client != nil && m.client.KeyChanged(peer) {
			keyBadge = " " + m.styles.TopStatusWarn.Render("⚠ KEY CHANGED (Ctrl+V)")
		} else {
			keyBadge = " " + m.styles.TopStatusOK.Render("🔒 E2E")
		}
	}

	conn := m.styles.TopStatusErr.Render("○ offline")
	if m.connected {
		conn = m.styles.TopStatusOK.Render("● connected")
	}
	meStr := ""
	if m.me() != "" {
		meStr = "  @" + m.me()
	}

	left := brand + "  " + m.styles.TopTitle.Render(chTitle) + m.styles.TopTopic.Render(topic) + keyBadge
	right := conn + meStr
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 2
	if gap < 1 {
		gap = 1
	}
	return m.styles.TopBar.Width(m.width).Render(left + strings.Repeat(" ", gap) + right)
}

func (m *Model) renderKeyWarningBanner() string {
	if m.client == nil {
		return ""
	}
	var changed []string
	for _, u := range m.users {
		if !u.Deleted && m.client.KeyChanged(u.Name) {
			changed = append(changed, "@"+u.Name)
		}
	}
	if len(changed) == 0 {
		return ""
	}
	txt := fmt.Sprintf("⚠ Security key changed for %s — press Ctrl+V to inspect safety numbers & approve before sharing new keys.", strings.Join(changed, ", "))
	return m.styles.WarnBanner.Width(m.width).Render(txt)
}

func (m *Model) renderSidebar(width, height int) string {
	innerW := width - 2
	if innerW < 10 {
		innerW = 10
	}
	var lines []string
	addHead := func(title string) {
		lines = append(lines, m.styles.SideHeader.Width(innerW).Render(title))
	}

	for gi, g := range m.sideGroups {
		if gi > 0 {
			lines = append(lines, "")
		}
		title := g.title
		if g.id == client.FavouritesSection {
			title = "★ " + title
		}
		if g.id != "" && g.sort != client.SortManual {
			title += map[string]string{client.SortAlpha: " · A–Z", client.SortRecent: " · RECENT"}[g.sort]
		}
		addHead(truncateStr(title, innerW))
		for _, i := range g.idxs {
			lines = append(lines, m.renderSidebarRow(i, m.channels[i], innerW))
		}
		if len(g.idxs) == 0 && g.id != "" {
			lines = append(lines, m.styles.SideMuted.Width(innerW).Render("  (empty · m to move here)"))
		}
	}
	if len(m.sideGroups) == 0 {
		addHead("CHANNELS")
	}

	// People summary at bottom of sidebar.
	lines = append(lines, "")
	addHead("PEOPLE")
	var peers []client.User
	for _, u := range m.users {
		if !u.Deleted && !strings.EqualFold(u.Name, m.me()) {
			peers = append(peers, u)
		}
	}
	sort.Slice(peers, func(i, j int) bool {
		ri, rj := presenceRank(peers[i].Status), presenceRank(peers[j].Status)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(peers[i].DisplayName()) < strings.ToLower(peers[j].DisplayName())
	})
	for _, u := range peers {
		if len(lines) >= height-1 {
			break
		}
		dot := theme.PresenceDot(u.Status)
		badge := ""
		if u.Bot {
			badge = " " + m.styles.BotBadge.Render("BOT")
		}
		warn := ""
		if m.client != nil && m.client.KeyChanged(u.Name) {
			warn = " " + m.styles.MsgWarn.Render("⚠")
		}
		name := truncateStr(u.DisplayName(), innerW-6)
		lines = append(lines, m.styles.SideItem.Width(innerW).Render(dot+" "+name+badge+warn))
	}

	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	borderColor := theme.Polar2
	if m.focus == FocusSidebar {
		borderColor = theme.Frost1
	}
	return m.styles.Sidebar.BorderForeground(borderColor).Width(width).Height(height).Render(strings.Join(lines, "\n"))
}

func (m *Model) renderSidebarRow(idx int, ch client.Channel, width int) string {
	label := ChannelLabel(ch, m.userByName, m.me())
	prefix := ""
	if peer := DMPeer(ch, m.me()); peer != "" {
		if u, ok := m.userByName[peer]; ok {
			prefix = theme.PresenceDot(u.Status) + " "
		}
	}
	badge := ""
	if ch.Unread > 0 {
		badge = " " + m.styles.Badge.Render(fmt.Sprintf("%d", ch.Unread))
	} else if ch.ThreadUnread > 0 {
		badge = " " + m.styles.ThreadBadge.Render(fmt.Sprintf("t:%d", ch.ThreadUnread))
	}
	maxName := width - lipgloss.Width(prefix) - lipgloss.Width(badge) - 2
	if maxName < 6 {
		maxName = 6
	}
	row := prefix + truncateStr(label, maxName) + badge
	switch {
	case m.focus == FocusSidebar && idx == m.sideCursor:
		return m.styles.SideActive.Width(width).Render("▸ " + row)
	case ch.ID == m.activeCh:
		return m.styles.SideActive.Width(width).Render(row)
	case ch.Unread > 0 || ch.ThreadUnread > 0:
		return m.styles.SideUnread.Width(width).Render(row)
	default:
		return m.styles.SideItem.Width(width).Render(row)
	}
}

func presenceRank(s string) int {
	switch s {
	case "active", "online":
		return 0
	case "away":
		return 1
	default:
		return 2
	}
}

func (m *Model) renderMainColumn(width, height int) string {
	typingStr := m.renderTypingLine(m.activeCh, 0, width)
	compPopup := m.renderCompletions(width)
	composer := m.renderComposer(width)
	eph := m.renderEphemerals(width)

	compH := lipgloss.Height(composer)
	popupH := 0
	if compPopup != "" {
		popupH = lipgloss.Height(compPopup)
	}
	ephH := 0
	if eph != "" {
		// Keep at least a few lines of messages: show only the newest part.
		ls := strings.Split(eph, "\n")
		if limit := height / 3; len(ls) > limit && limit > 0 {
			ls = ls[len(ls)-limit:]
		}
		eph = strings.Join(ls, "\n")
		ephH = len(ls)
	}
	typingH := 1
	msgH := height - compH - popupH - typingH - ephH
	if msgH < 4 {
		msgH = 4
	}

	msgPane := m.renderMessageStream(m.activeMessages(), m.msgCursor, m.focus == FocusMessages, width, msgH, m.hasMore[m.activeCh])

	parts := []string{msgPane, typingStr}
	if eph != "" {
		parts = append(parts, eph)
	}
	if compPopup != "" {
		parts = append(parts, compPopup)
	}
	parts = append(parts, composer)
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

func (m *Model) renderMessageStream(msgs []*client.Message, cursor int, focused bool, width, height int, hasMore bool) string {
	innerW := width - 2
	if innerW < 16 {
		innerW = 16
	}
	if len(msgs) == 0 {
		empty := "No messages yet. Press i to start typing!"
		if m.loadingCh[m.activeCh] {
			empty = "Decrypting conversation history…"
		}
		return lipgloss.NewStyle().
			Width(width).Height(height).
			Padding(1, 2).
			Foreground(theme.Polar3).
			Render(empty)
	}

	// Only render a bounded window of messages around the active cursor: each
	// message takes at least 2 lines, so ±height messages always fills the pane
	// while keeping View() O(viewport) even with hundreds of loaded messages.
	anchor := cursor
	if anchor < 0 || anchor >= len(msgs) {
		anchor = len(msgs) - 1
	}
	winRadius := height
	if winRadius < 20 {
		winRadius = 20
	}
	startIdx := max(0, anchor-winRadius)
	endIdx := min(len(msgs), anchor+winRadius+1)
	winLen := endIdx - startIdx

	type renderedBlock struct {
		lines []string
	}
	blocks := make([]renderedBlock, 0, winLen+4)
	if startIdx == 0 && hasMore {
		blocks = append(blocks, renderedBlock{
			lines: []string{m.styles.MsgTimestamp.Render("  ↑ press g to load older encrypted history")},
		})
	}
	prevDay := ""
	if startIdx > 0 {
		prevDay = formatDay(msgs[startIdx-1].Time)
	}
	blockIdxOfMsg := make([]int, winLen)
	for wi := 0; wi < winLen; wi++ {
		i := startIdx + wi
		msg := msgs[i]
		day := formatDay(msg.Time)
		if day != prevDay {
			prevDay = day
			div := fmt.Sprintf("─── %s ───", day)
			blocks = append(blocks, renderedBlock{
				lines: []string{"", m.styles.DayDivider.Render(div)},
			})
		}
		selected := i == cursor && (focused || cursor != len(msgs)-1)
		rendered := m.renderOneMessage(msg, innerW, selected)
		blockIdxOfMsg[wi] = len(blocks)
		blocks = append(blocks, renderedBlock{lines: strings.Split(rendered, "\n")})
	}

	// Flatten lines while recording the selected message's vertical span so
	// vim j/k navigation always keeps the selected message smoothly in view!
	var allLines []string
	selStart, selEnd := -1, -1
	if cursor >= startIdx && cursor < endIdx {
		targetBlock := blockIdxOfMsg[cursor-startIdx]
		for bi, b := range blocks {
			if bi == targetBlock {
				selStart = len(allLines)
			}
			allLines = append(allLines, b.lines...)
			if bi == targetBlock {
				selEnd = len(allLines) - 1
			}
		}
	} else {
		for _, b := range blocks {
			allLines = append(allLines, b.lines...)
		}
	}

	total := len(allLines)
	viewStart := total - height
	if viewStart < 0 {
		viewStart = 0
	}
	if selStart >= 0 && selEnd >= 0 {
		if selStart < viewStart {
			viewStart = selStart
		} else if selEnd >= viewStart+height {
			viewStart = selEnd - height + 1
		}
		if viewStart < 0 {
			viewStart = 0
		}
		if viewStart+height > total {
			viewStart = max(0, total-height)
		}
	}
	viewEnd := viewStart + height
	if viewEnd > total {
		viewEnd = total
	}
	visible := append([]string(nil), allLines[viewStart:viewEnd]...)
	for len(visible) < height {
		visible = append(visible, "")
	}
	return lipgloss.NewStyle().Width(width).Height(height).Render(strings.Join(visible, "\n"))
}

func (m *Model) renderOneMessage(msg *client.Message, width int, selected bool) string {
	author := msg.Author
	isBot := false
	if u, ok := m.userByName[msg.Author]; ok {
		author = u.DisplayName()
		isBot = u.Bot
	}
	authorStyled := lipgloss.NewStyle().Foreground(theme.AuthorColor(msg.Author)).Bold(true).Render(author)
	botTag := ""
	if isBot {
		botTag = " " + m.styles.BotBadge.Render("BOT")
	}
	ts := m.styles.MsgTimestamp.Render(msg.Time.Local().Format("15:04"))
	meta := ""
	if msg.Edited {
		meta += " " + m.styles.MsgEdited.Render("(edited)")
	}
	if msg.Pinned {
		meta += " " + m.styles.MsgPinned.Render("📌")
	}
	if msg.Err == nil && !msg.Verified {
		meta += " " + m.styles.MsgWarn.Render("⚠ unverified")
	}
	if msg.Err == nil && !strings.EqualFold(msg.Author, m.me()) && MentionsMe(msg.Text, m.me(), m.myGroups) {
		meta += " " + lipgloss.NewStyle().Foreground(theme.Orange).Bold(true).Render("@ you")
	}

	header := fmt.Sprintf("%s%s  %s%s", authorStyled, botTag, ts, meta)
	bodyW := width - 4
	if bodyW < 18 {
		bodyW = 18
	}

	var parts []string
	parts = append(parts, header)
	if msg.Err == nil && msg.Quote != nil {
		parts = append(parts, m.formatQuote(msg, bodyW))
	}

	switch {
	case msg.Err != nil:
		parts = append(parts, m.styles.MsgWarn.Render("🔒 "+render.SanitizeInline(msg.Err.Error())))
	case msg.Poll != nil:
		tallies := map[string]int{}
		myVotes := map[string]bool{}
		if m.client != nil && msg.PollState != nil {
			tallies = m.client.PollTally(msg, msg.PollState)
			myTagSet := map[string]bool{}
			for _, t := range msg.PollState.MyTags {
				myTagSet[t] = true
			}
			// Derive which options the user voted for via local PollState tags.
			if len(myTagSet) > 0 && msg.PollState.Votes != nil {
				for _, opt := range msg.Poll.Options {
					if tallies[opt.ID] > 0 {
						for tag, ov := range msg.PollState.Votes {
							if myTagSet[tag] && ov != nil && ov.Count == tallies[opt.ID] {
								for _, u := range ov.Users {
									if strings.EqualFold(u, m.me()) {
										myVotes[opt.ID] = true
									}
								}
							}
						}
					}
				}
			}
		}
		parts = append(parts, render.FormatPoll(m.styles, msg.Poll, msg.PollState, tallies, myVotes, bodyW))
	case msg.Forward != nil:
		parts = append(parts, m.formatForward(msg, bodyW)...)
	default:
		if md := m.md.Render(msg.Text, bodyW); md != "" {
			parts = append(parts, md)
		}
	}
	if msg.Err == nil && msg.UI != nil {
		if ui := m.formatUI(msg.UI, bodyW); ui != "" {
			parts = append(parts, ui)
		}
	}

	// Render inline jump-mark reference cards for same-server permalinks.
	if msg.Err == nil && msg.Text != "" {
		for _, ref := range render.ExtractPermalinks(msg.Text, m.serverURL) {
			parts = append(parts, m.renderJumpCard(ref, bodyW))
		}
	}

	for _, att := range msg.Attachments {
		parts = append(parts, render.FormatAttachment(m.styles, att))
		if prev := m.previews[att.URL]; prev != nil {
			frame := prev.FrameAt(m.gifTick)
			if frame != "" {
				proto := prev.Protocol
				if proto != "" {
					proto = " · " + proto
				}
				var meta string
				switch {
				case prev.IsVideoThumb:
					meta = fmt.Sprintf("🎬 %dx%d video preview%s · press p to play", prev.OrigW, prev.OrigH, proto)
				case prev.Animated:
					meta = fmt.Sprintf("GIF %dx%d · animated (%d frames)%s", prev.OrigW, prev.OrigH, len(prev.Frames), proto)
				default:
					meta = fmt.Sprintf("%dx%d%s · press p to view full size", prev.OrigW, prev.OrigH, proto)
				}
				parts = append(parts, frame, m.styles.MsgTimestamp.Render("  "+meta))
			}
		} else if m.previewLoading[att.URL] {
			parts = append(parts, m.styles.MsgTimestamp.Render("  Decrypting inline preview…"))
		}
	}
	if rx := render.FormatReactions(m.styles, msg.Reactions, m.me()); rx != "" {
		parts = append(parts, rx)
	}
	if msg.Parent == 0 && msg.Replies > 0 {
		noun := "replies"
		if msg.Replies == 1 {
			noun = "reply"
		}
		parts = append(parts, m.styles.MsgThreadLink.Render(fmt.Sprintf("↳ %d %s (press t/Enter to open thread)", msg.Replies, noun)))
	}

	content := strings.Join(parts, "\n")
	if selected {
		return m.styles.MsgSelected.Width(width).Padding(0, 1).Render(content)
	}
	return lipgloss.NewStyle().Width(width).Padding(0, 2).Render(content)
}

func (m *Model) renderJumpCard(ref render.PermalinkRef, width int) string {
	chLabel := fmt.Sprintf("#%d", ref.Channel)
	if ch, ok := m.channelByID(ref.Channel); ok {
		chLabel = ChannelLabel(ch, m.userByName, m.me())
	}
	if target := m.findMessage(ref.Channel, ref.ID); target != nil && target.Err == nil {
		author := target.Author
		if u, ok := m.userByName[target.Author]; ok {
			author = u.DisplayName()
		}
		preview := truncateStr(strings.Join(strings.Fields(target.Text), " "), width-6)
		return m.styles.MsgJumpCard.Render(
			fmt.Sprintf("↪ %s in %s · %s (press J to jump)\n%s",
				author, chLabel, target.Time.Local().Format("Jan 2 15:04"), preview),
		)
	}
	return m.styles.MsgJumpCard.Render(fmt.Sprintf("↪ Jump mark → %s · message #%d (press J to jump)", chLabel, ref.ID))
}

func (m *Model) renderThreadPane(width, height int) string {
	borderColor := theme.Polar2
	if m.focus == FocusThread {
		borderColor = theme.Frost1
	}
	innerW := width - 2
	if innerW < 16 {
		innerW = 16
	}
	head := m.styles.SideHeader.Width(innerW).Render("THREAD  (Esc/Ctrl+T to close)")
	rootStr := ""
	if m.threadRoot != nil {
		rootStr = m.renderOneMessage(m.threadRoot, innerW, false)
	}
	sep := m.styles.DayDivider.Render(fmt.Sprintf("── %d reply(s) ──", len(m.threadReplies)))
	typingStr := ""
	if m.threadRoot != nil {
		typingStr = m.renderTypingLine(m.threadCh, m.threadRoot.ID, innerW)
	}

	used := lipgloss.Height(head) + lipgloss.Height(rootStr) + 2
	replyH := height - used
	if replyH < 3 {
		replyH = 3
	}
	repliesView := m.renderMessageStream(m.threadReplies, m.threadCursor, m.focus == FocusThread, innerW, replyH, m.threadMore)
	body := lipgloss.JoinVertical(lipgloss.Left, head, rootStr, sep, repliesView, typingStr)

	return lipgloss.NewStyle().
		BorderStyle(lipgloss.NormalBorder()).
		BorderLeft(true).
		BorderForeground(borderColor).
		Width(width).
		Height(height).
		Render(body)
}

func (m *Model) renderTypingLine(chID int64, parent int, width int) string {
	k := fmt.Sprintf("%d:%d", chID, parent)
	users := m.typing[k]
	if len(users) == 0 {
		return lipgloss.NewStyle().Width(width).Render("")
	}
	now := time.Now()
	var names []string
	for u, exp := range users {
		if now.Before(exp) {
			if info, ok := m.userByName[u]; ok {
				names = append(names, info.DisplayName())
			} else {
				names = append(names, u)
			}
		}
	}
	if len(names) == 0 {
		return lipgloss.NewStyle().Width(width).Render("")
	}
	sort.Strings(names)
	var text string
	switch len(names) {
	case 1:
		text = names[0] + " is typing…"
	case 2:
		text = names[0] + " and " + names[1] + " are typing…"
	default:
		text = "Several people are typing…"
	}
	return m.styles.TypingLine.Width(width).Padding(0, 2).Render(text)
}

func (m *Model) renderCompletions(width int) string {
	if m.focus != FocusComposer || len(m.completions) == 0 {
		return ""
	}
	var chips []string
	for i, c := range m.completions {
		if i == m.compIdx {
			chips = append(chips, m.styles.SuggestActive.Render(c.Display))
		} else {
			chips = append(chips, lipgloss.NewStyle().Padding(0, 1).Render(c.Display))
		}
	}
	return m.styles.SuggestBox.Width(width - 2).Render(strings.Join(chips, " ") + "  (Tab/Enter)")
}

func (m *Model) renderComposer(width int) string {
	label := ""
	switch {
	case m.editingMsg != nil:
		label = m.styles.TopStatusWarn.Render(fmt.Sprintf("Editing #%d (Esc to cancel)", m.editingMsg.ID)) + "\n"
	case m.editingSched != nil:
		label = m.styles.TopStatusWarn.Render("Editing the message scheduled for "+formatWhen(m.editingSched.SendAt, time.Now())+" (Enter save · Esc cancel)") + "\n"
	case m.quoting != nil:
		label = m.styles.MsgThreadLink.Render(m.quoteLabel(width)) + "\n"
	case m.composerTargetsThread():
		label = m.styles.MsgThreadLink.Render(fmt.Sprintf("↳ Replying in thread #%d (Ctrl+T to leave thread)", m.threadRoot.ID)) + "\n"
	}
	box := m.styles.ComposerBox
	if m.focus == FocusComposer {
		box = m.styles.ComposerFocus
	}
	return box.Width(width - 2).Render(label + m.composer.View())
}

func (m *Model) renderStatusBar() string {
	if m.confirmDeleteID > 0 {
		return m.styles.WarnBanner.Width(m.width).Render(
			fmt.Sprintf("Delete message #%d for everyone? Press y to confirm, any other key to cancel.", m.confirmDeleteID),
		)
	}
	if m.flash != "" {
		st := m.styles.FlashOK
		if m.flashErr {
			st = m.styles.FlashErr
		}
		return st.Width(m.width).Render(m.flash)
	}
	var hints string
	if m.focus == FocusComposer {
		hints = "INSERT  Enter:send · Ctrl+J/Shift+Enter:newline · Tab:complete · Ctrl+K:switch · Ctrl+U:upload · Esc:nav · Ctrl+C/Q:quit"
	} else {
		hints = "NORMAL  j/k:nav · i:compose · t:thread · r:react · e:edit · d:del · p:play · o:save · L:link · Ctrl+K:switch · ?:help · q:quit"
	}
	return m.styles.StatusBar.Width(m.width).Render(truncateStr(hints, m.width-2))
}

func (m *Model) renderOverlay(_ string) string {
	boxW := min(74, m.width-6)
	if boxW < 36 {
		boxW = 36
	}
	var body string
	switch m.overlay {
	case OverlaySwitcher:
		var lines []string
		lines = append(lines, m.styles.ModalTitle.Render("Quick Switcher  (Tab → Search messages · Esc to close)"))
		lines = append(lines, m.modalInput.View(), "")
		limit := min(len(m.switcherItems), 12)
		for i := 0; i < limit; i++ {
			it := m.switcherItems[i]
			dot := ""
			if it.Presence != "" {
				dot = theme.PresenceDot(it.Presence) + " "
			}
			badge := ""
			if it.Unread > 0 {
				badge = " " + m.styles.Badge.Render(fmt.Sprintf("%d", it.Unread))
			}
			sub := ""
			if it.Sublabel != "" {
				sub = "  " + m.styles.MsgTimestamp.Render(truncateStr(it.Sublabel, 28))
			}
			row := dot + it.Label + badge + sub
			if i == m.modalCursor {
				lines = append(lines, m.styles.ModalSelected.Width(boxW-6).Render("▸ "+row))
			} else {
				lines = append(lines, m.styles.ModalItem.Width(boxW-6).Render("  "+row))
			}
		}
		if len(m.switcherItems) == 0 {
			lines = append(lines, m.styles.MsgTimestamp.Render("  No matching conversations or people"))
		}
		body = strings.Join(lines, "\n")

	case OverlaySearch:
		var lines []string
		indexed := 0
		if m.search != nil {
			indexed = m.search.Count()
		}
		lines = append(lines, m.styles.ModalTitle.Render(fmt.Sprintf("Local Encrypted Search  (%d indexed · Enter to jump · Esc to close)", indexed)))
		lines = append(lines, m.modalInput.View(), "")
		q := search.Parse(m.modalInput.Value())
		limit := min(len(m.searchHits), 10)
		for i := 0; i < limit; i++ {
			hit := m.searchHits[i]
			snip := search.Snippet(hit.Text, q.Terms, boxW-14)
			row := fmt.Sprintf("%s  @%s  %s\n   %s",
				hit.ChannelName, hit.Author, hit.Time().Local().Format("Jan 2 15:04"), snip)
			if i == m.modalCursor {
				lines = append(lines, m.styles.ModalSelected.Width(boxW-6).Render(row))
			} else {
				lines = append(lines, m.styles.ModalItem.Width(boxW-6).Render(row))
			}
		}
		if len(m.searchHits) == 0 {
			if q.Empty() {
				lines = append(lines, m.styles.MsgTimestamp.Render("  Filters: from:user  in:#channel  has:file  is:thread"))
			} else {
				lines = append(lines, m.styles.MsgTimestamp.Render("  No matches in locally indexed messages"))
			}
		}
		body = strings.Join(lines, "\n")

	case OverlaySafety:
		var lines []string
		lines = append(lines, m.styles.ModalTitle.Render("Safety Numbers & Key Verification  (Enter: copy / approve changed key · Esc to close)"))
		lines = append(lines, m.modalInput.View(), "")
		limit := min(len(m.safetyUsers), 6)
		for i := 0; i < limit; i++ {
			u := m.safetyUsers[i]
			sn := "(unavailable)"
			changed := false
			if m.client != nil {
				if s, err := m.client.SafetyNumber(u.Name); err == nil {
					sn = s
				}
				changed = m.client.KeyChanged(u.Name)
			}
			status := m.styles.TopStatusOK.Render("✓ pinned")
			if changed {
				status = m.styles.TopStatusWarn.Render("⚠ KEY CHANGED — press Enter to approve")
			}
			row := fmt.Sprintf("%s (@%s)  %s\n   %s", u.DisplayName(), u.Name, status, sn)
			if i == m.modalCursor {
				lines = append(lines, m.styles.ModalSelected.Width(boxW-6).Render(row))
			} else {
				lines = append(lines, m.styles.ModalItem.Width(boxW-6).Render(row))
			}
		}
		if len(m.safetyUsers) == 0 {
			lines = append(lines, m.styles.MsgTimestamp.Render("  No other users with E2E keys yet"))
		}
		body = strings.Join(lines, "\n")

	case OverlayUpload, OverlayDownload:
		body = m.renderPickerModal(boxW)

	case OverlayScheduled:
		body = m.renderScheduledOverlay(boxW)

	case OverlaySections:
		body = m.renderSectionsOverlay(boxW)

	case OverlayMove:
		body = m.renderMoveOverlay(boxW)

	case OverlayReact:
		body = strings.Join([]string{
			m.styles.ModalTitle.Render("Add / Toggle Reaction  (1-6 quick pick, or type :shortcode: / emoji)"),
			"  1: 👍   2: 🎉   3: 🚀   4: 🔥   5: 👀   6: ✅",
			"",
			m.modalInput.View(),
		}, "\n")

	case OverlayHelp:
		rows := [][2]string{
			{"Ctrl+K", "Quick switcher (channels, DMs, people)"},
			{"Ctrl+F  or  /", "Local encrypted message search"},
			{"Ctrl+T  or  t", "Open / close thread pane"},
			{"Ctrl+U  or  /upload", "Encrypt & upload a file"},
			{"Ctrl+V  or  /verify", "Inspect safety numbers & approve changed keys"},
			{"Ctrl+B", "Toggle sidebar"},
			{"Alt+Up / Down  or  [ / ]", "Previous / next conversation"},
			{"Esc / i", "Switch between composer (INSERT) and vim nav (NORMAL)"},
			{"Enter / Ctrl+J", "Send message / insert newline (Shift+Enter & Alt+Enter also work)"},
			{"j / k / g / G", "Navigate messages / load older history / jump bottom"},
			{"r / e / d", "React / edit / delete selected message"},
			{"y / Y / J / L", "Copy permalink / plaintext / jump mark / open URL in browser"},
			{"o  or  /download", "Open folder picker to decrypt & save attachment"},
			{"p  or  /play", "Decrypt & play/view video, audio, or image in external player"},
			{"1–9", "Vote on selected poll / run a bot message's action"},
			{"/act N", "Run action N (button or menu option) of the selected bot message"},
			{"/<command>", "Run a bot's slash command (Tab completes; /name@bot when names clash)"},
			{"/dismiss", "Hide bot replies that only you see"},
			{"Q", "Quote-reply to the selected message (then type, Enter sends)"},
			{"/schedule <when> <text>", "Schedule a message: in 2h, 15:30, tomorrow 9:00, mon 9:00, 2027-01-05 08:00"},
			{"/scheduled", "Scheduled messages: send now, reschedule, edit, cancel"},
			{"f / m  (sidebar)", "Favourite / move the conversation to a section (or /fav, /move)"},
			{"K / J  (sidebar)", "Move the conversation up / down in its section"},
			{"S  or  /sections", "Create, rename, sort, reorder and delete sidebar sections"},
			{"/poll \"Q\" \"A\" \"B\"", "Create an encrypted poll"},
			{"/dm <user>  /logout", "Start a DM / log out and wipe local keys"},
			{"Ctrl+C / Ctrl+Q / q", "Quit hytte-tui (q in NORMAL mode, or /quit)"},
		}
		var lines []string
		lines = append(lines, m.styles.ModalTitle.Render("hytte-tui Keybindings  (Esc to close)"), "")
		for _, r := range rows {
			lines = append(lines, fmt.Sprintf("  %-26s %s", m.styles.HelpKey.Render(r[0]), m.styles.HelpDesc.Render(r[1])))
		}
		body = strings.Join(lines, "\n")
	}

	modal := m.styles.ModalBox.Width(boxW).Render(body)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal,
		lipgloss.WithWhitespaceBackground(theme.Polar0))
}

func formatDay(t time.Time) string {
	loc := t.Local()
	now := time.Now().Local()
	if loc.Year() == now.Year() && loc.YearDay() == now.YearDay() {
		return "Today"
	}
	yest := now.AddDate(0, 0, -1)
	if loc.Year() == yest.Year() && loc.YearDay() == yest.YearDay() {
		return "Yesterday"
	}
	if loc.Year() == now.Year() {
		return loc.Format("Monday, January 2")
	}
	return loc.Format("Monday, January 2, 2006")
}

func truncateStr(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen || maxLen <= 0 {
		return s
	}
	if maxLen == 1 {
		return "…"
	}
	return string(r[:maxLen-1]) + "…"
}
