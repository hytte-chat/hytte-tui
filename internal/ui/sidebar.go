package ui

// Sidebar sections and favourites, synced with the web client through the
// sealed sidebar layout (client.SidebarPrefs). Changes are applied locally
// right away and saved as operations, batched like the web client does, so
// a save racing another device is merged instead of overwriting it.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte/pkg/client"
)

// sideGroup is one titled group of the sidebar: a section, Channels or
// Direct messages. idxs index m.channels.
type sideGroup struct {
	id    string // section id; "" for Channels / Direct messages
	title string
	sort  string
	idxs  []int
}

type prefsFlushMsg struct{ seq int }

type prefsSavedMsg struct {
	prefs *client.SidebarPrefs
	err   error
}

const prefsFlushDelay = 400 * time.Millisecond

// LayoutSidebar orders chs (already in the default order) into the user's
// sections, then Channels and Direct messages, as the web client does.
// label names a conversation for A–Z sorting.
func LayoutSidebar(chs []client.Channel, p *client.SidebarPrefs, label func(client.Channel) string) ([]client.Channel, []sideGroup) {
	byID := make(map[int64]client.Channel, len(chs))
	for _, ch := range chs {
		byID[ch.ID] = ch
	}
	placed := map[int64]bool{}
	var out []client.Channel
	var groups []sideGroup
	if p != nil {
		for _, s := range p.Sections {
			var items []client.Channel
			for _, id := range s.Channels {
				if ch, ok := byID[id]; ok && !placed[id] {
					placed[id] = true
					items = append(items, ch)
				}
			}
			byName := func(a, b client.Channel) bool { return strings.ToLower(label(a)) < strings.ToLower(label(b)) }
			switch s.Sort {
			case client.SortAlpha:
				sort.SliceStable(items, func(i, j int) bool { return byName(items[i], items[j]) })
			case client.SortRecent:
				sort.SliceStable(items, func(i, j int) bool {
					if items[i].LastID != items[j].LastID {
						return items[i].LastID > items[j].LastID
					}
					return byName(items[i], items[j])
				})
			}
			if s.ID == client.FavouritesSection && len(items) == 0 {
				continue
			}
			g := sideGroup{id: s.ID, title: strings.ToUpper(render.SanitizeInline(s.Name)), sort: s.Sort}
			for _, ch := range items {
				g.idxs = append(g.idxs, len(out))
				out = append(out, ch)
			}
			groups = append(groups, g)
		}
	}
	rest := []sideGroup{{title: "CHANNELS"}, {title: "DIRECT MESSAGES"}}
	for _, ch := range chs {
		if placed[ch.ID] {
			continue
		}
		k := 0
		if ch.Kind == client.KindDM || ch.Kind == client.KindGroup {
			k = 1
		}
		rest[k].idxs = append(rest[k].idxs, len(out))
		out = append(out, ch)
	}
	for _, g := range rest {
		if len(g.idxs) > 0 || g.title == "CHANNELS" {
			groups = append(groups, g)
		}
	}
	return out, groups
}

// relayout re-sorts the sidebar and keeps the cursor on its conversation.
func (m *Model) relayout() {
	var cursorID int64
	if m.sideCursor >= 0 && m.sideCursor < len(m.channels) {
		cursorID = m.channels[m.sideCursor].ID
	}
	label := func(ch client.Channel) string { return ChannelLabel(ch, m.userByName, m.me()) }
	m.channels, m.sideGroups = LayoutSidebar(sortChannels(m.channels, m.userByName, m.me()), m.prefs, label)
	for i, ch := range m.channels {
		if ch.ID == cursorID {
			m.sideCursor = i
		}
	}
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

// onPrefs takes a layout from the server (any device), keeping local
// changes that aren't saved yet on top (replaying them is always safe).
func (m *Model) onPrefs(p *client.SidebarPrefs) {
	m.prefsBase = p
	m.prefs = client.ApplySidebarOps(p, append(append([]client.SidebarOp{}, m.prefsInflight...), m.prefsPending...)...)
	m.relayout()
}

// changeSidebar applies ops now and saves them shortly (batched).
func (m *Model) changeSidebar(ops ...client.SidebarOp) tea.Cmd {
	m.prefs = client.ApplySidebarOps(m.prefs, ops...)
	m.relayout()
	if m.client == nil {
		return nil
	}
	m.prefsPending = append(m.prefsPending, ops...)
	m.prefsSeq++
	seq := m.prefsSeq
	return tea.Tick(prefsFlushDelay, func(time.Time) tea.Msg { return prefsFlushMsg{seq: seq} })
}

func (m *Model) flushPrefs() tea.Cmd {
	if m.client == nil || m.prefsInflight != nil || len(m.prefsPending) == 0 {
		return nil
	}
	ops := m.prefsPending
	m.prefsPending = nil
	m.prefsInflight = ops
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		p, err := c.UpdateSidebar(ctx, ops...)
		return prefsSavedMsg{prefs: p, err: err}
	}
}

func (m *Model) onPrefsSaved(msg prefsSavedMsg) tea.Cmd {
	m.prefsInflight = nil
	if msg.err != nil {
		// Drop what didn't save and show the server's layout again.
		m.prefsPending = nil
		return tea.Batch(m.setFlash("Couldn't save the sidebar: "+msg.err.Error(), true), m.loadPrefsCmd())
	}
	m.onPrefs(msg.prefs)
	return m.flushPrefs()
}

func (m *Model) isFavourite(id int64) bool {
	return m.prefs.SectionOf(id) == client.FavouritesSection
}

func (m *Model) sectionName(id string) string {
	if s := m.prefs.Section(id); s != nil {
		return render.SanitizeInline(s.Name)
	}
	return ""
}

func (m *Model) toggleFavourite(ch client.Channel) tea.Cmd {
	label := ChannelLabel(ch, m.userByName, m.me())
	if m.isFavourite(ch.ID) {
		return tea.Batch(m.changeSidebar(client.PlaceChannel(ch.ID, "")), m.setFlash("Removed "+label+" from favourites", false))
	}
	return tea.Batch(m.changeSidebar(client.PlaceChannel(ch.ID, client.FavouritesSection)), m.setFlash("Added "+label+" to favourites", false))
}

// moveInSection moves conversation ch one place up (-1) or down (+1)
// within its section, if that section is in manual order.
func (m *Model) moveInSection(ch client.Channel, dir int) tea.Cmd {
	secID := m.prefs.SectionOf(ch.ID)
	s := m.prefs.Section(secID)
	if s == nil {
		return m.setFlash("Only conversations in a section can be reordered (m: move to a section)", true)
	}
	if s.Sort != client.SortManual {
		return m.setFlash(render.SanitizeInline(s.Name)+" is sorted "+sortLabel(s.Sort)+": set it to your own order first (S: sections)", true)
	}
	// Position among the conversations actually listed (as shown).
	var shown []int64
	for _, g := range m.sideGroups {
		if g.id == secID {
			for _, i := range g.idxs {
				shown = append(shown, m.channels[i].ID)
			}
		}
	}
	pos := -1
	for i, id := range shown {
		if id == ch.ID {
			pos = i
		}
	}
	next := pos + dir
	if pos < 0 || next < 0 || next >= len(shown) {
		return nil
	}
	// Index in the stored list (it may hold conversations not shown here).
	index := 0
	for i, id := range s.Channels {
		if id == shown[next] {
			index = i
		}
	}
	return m.changeSidebar(client.PlaceChannelAt(ch.ID, secID, index))
}

func sortLabel(s string) string {
	switch s {
	case client.SortAlpha:
		return "A–Z"
	case client.SortRecent:
		return "by recent activity"
	}
	return "in your order"
}

func nextSort(s string) string {
	switch s {
	case client.SortManual:
		return client.SortAlpha
	case client.SortAlpha:
		return client.SortRecent
	}
	return client.SortManual
}

// ── Move overlay: pick a section for one conversation ───────────────────────

type moveTarget struct {
	id    string // "" = no section; "+new" = new section
	label string
}

func (m *Model) moveTargets(ch client.Channel) []moveTarget {
	none := "Channels (no section)"
	if ch.Kind == client.KindDM || ch.Kind == client.KindGroup {
		none = "Direct messages (no section)"
	}
	out := []moveTarget{{id: "", label: none}}
	for _, s := range m.prefs.Sections {
		out = append(out, moveTarget{id: s.ID, label: render.SanitizeInline(s.Name)})
	}
	return append(out, moveTarget{id: "+new", label: "New section…"})
}

func (m *Model) openMoveOverlay(ch client.Channel) {
	m.moveCh = ch
	m.overlay = OverlayMove
	m.modalCursor = 0
	cur := m.prefs.SectionOf(ch.ID)
	for i, t := range m.moveTargets(ch) {
		if t.id == cur {
			m.modalCursor = i
		}
	}
	m.prompt = ""
	m.composer.Blur()
}

func (m *Model) startPrompt(kind, placeholder, value string) {
	m.prompt = kind
	m.modalInput.Reset()
	m.modalInput.Placeholder = placeholder
	m.modalInput.SetValue(value)
	m.modalInput.CursorEnd()
	m.modalInput.Focus()
}

func (m *Model) handleMoveKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	targets := m.moveTargets(m.moveCh)
	if m.prompt == "newSectionFor" {
		return m.handlePromptKey(msg)
	}
	switch key {
	case "up", "k":
		if m.modalCursor > 0 {
			m.modalCursor--
		}
	case "down", "j":
		if m.modalCursor < len(targets)-1 {
			m.modalCursor++
		}
	case "enter":
		t := targets[m.modalCursor]
		if t.id == "+new" {
			if len(m.prefs.Sections)-1 >= client.MaxSidebarSections {
				return m.setFlash("You have the most sections there can be", true)
			}
			m.startPrompt("newSectionFor", "New section name (Enter create · Esc back)", "")
			return nil
		}
		m.closeOverlay()
		label := ChannelLabel(m.moveCh, m.userByName, m.me())
		return tea.Batch(m.changeSidebar(client.PlaceChannel(m.moveCh.ID, t.id)), m.setFlash("Moved "+label+" to "+t.label, false))
	}
	return nil
}

// ── Sections overlay: create, rename, sort, reorder, delete ─────────────────

func (m *Model) openSectionsOverlay() {
	m.overlay = OverlaySections
	m.modalCursor = 0
	m.prompt = ""
	m.confirmSection = ""
	m.composer.Blur()
}

func (m *Model) handleSectionsKey(msg tea.KeyMsg) tea.Cmd {
	if m.prompt != "" {
		return m.handlePromptKey(msg)
	}
	key := msg.String()
	secs := m.prefs.Sections
	if m.modalCursor >= len(secs) {
		m.modalCursor = len(secs) - 1
	}
	cur := secs[m.modalCursor]
	custom := cur.ID != client.FavouritesSection
	if key != "d" {
		m.confirmSection = ""
	}
	switch key {
	case "up", "k":
		if m.modalCursor > 0 {
			m.modalCursor--
		}
	case "down", "j":
		if m.modalCursor < len(secs)-1 {
			m.modalCursor++
		}
	case "n":
		if len(secs)-1 >= client.MaxSidebarSections {
			return m.setFlash("You have the most sections there can be", true)
		}
		m.startPrompt("newSection", "New section name (Enter create · Esc back)", "")
	case "r":
		if !custom {
			return m.setFlash("Favourites can't be renamed", true)
		}
		m.promptSection = cur.ID
		m.startPrompt("renameSection", "Section name (Enter save · Esc back)", render.SanitizeInline(cur.Name))
	case "s":
		ns := nextSort(cur.Sort)
		return tea.Batch(m.changeSidebar(client.SortSection(cur.ID, ns)), m.setFlash(render.SanitizeInline(cur.Name)+": sorted "+sortLabel(ns), false))
	case "K", "shift+up":
		if custom && m.modalCursor > 1 {
			m.modalCursor--
			return m.changeSidebar(client.MoveSection(cur.ID, m.modalCursor))
		}
	case "J", "shift+down":
		if custom && m.modalCursor < len(secs)-1 {
			m.modalCursor++
			return m.changeSidebar(client.MoveSection(cur.ID, m.modalCursor))
		}
	case "d", "delete":
		if !custom {
			return m.setFlash("Favourites can't be deleted", true)
		}
		if m.confirmSection != cur.ID {
			m.confirmSection = cur.ID
			return m.setFlash("Delete "+render.SanitizeInline(cur.Name)+"? Its conversations go back to Channels and Direct messages. Press d again to delete", true)
		}
		m.confirmSection = ""
		if m.modalCursor > 0 {
			m.modalCursor--
		}
		return tea.Batch(m.changeSidebar(client.DeleteSection(cur.ID)), m.setFlash("Deleted "+render.SanitizeInline(cur.Name), false))
	case "q":
		m.closeOverlay()
	}
	return nil
}

// handlePromptKey edits the one-line prompt of the sidebar overlays.
func (m *Model) handlePromptKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.prompt = ""
		m.modalInput.Reset()
		return nil
	case "enter":
		name := strings.TrimSpace(m.modalInput.Value())
		kind := m.prompt
		m.prompt = ""
		m.modalInput.Reset()
		if name == "" {
			return m.setFlash("Give the section a name", true)
		}
		switch kind {
		case "newSection":
			m.modalCursor = len(m.prefs.Sections)
			return m.changeSidebar(client.AddSection(client.NewSectionID(), name))
		case "renameSection":
			return m.changeSidebar(client.RenameSection(m.promptSection, name))
		case "newSectionFor":
			id := client.NewSectionID()
			m.closeOverlay()
			label := ChannelLabel(m.moveCh, m.userByName, m.me())
			return tea.Batch(m.changeSidebar(client.AddSection(id, name), client.PlaceChannel(m.moveCh.ID, id)),
				m.setFlash("Moved "+label+" to "+name, false))
		}
		return nil
	}
	var cmd tea.Cmd
	m.modalInput, cmd = m.modalInput.Update(msg)
	return cmd
}

func (m *Model) renderMoveOverlay(boxW int) string {
	title := "Move " + ChannelLabel(m.moveCh, m.userByName, m.me()) + " to…  (↑/↓ · Enter · Esc close)"
	lines := []string{m.styles.ModalTitle.Render(title), ""}
	cur := m.prefs.SectionOf(m.moveCh.ID)
	for i, t := range m.moveTargets(m.moveCh) {
		mark := "  "
		if t.id == cur {
			mark = "✓ "
		}
		row := mark + t.label
		if i == m.modalCursor {
			lines = append(lines, m.styles.ModalSelected.Width(boxW-6).Render("▸ "+row))
		} else {
			lines = append(lines, m.styles.ModalItem.Width(boxW-6).Render("  "+row))
		}
	}
	if m.prompt != "" {
		lines = append(lines, "", m.modalInput.View())
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderSectionsOverlay(boxW int) string {
	lines := []string{
		m.styles.ModalTitle.Render("Sidebar sections  (Esc close)"),
		m.styles.MsgTimestamp.Render("  n new · r rename · s sort · K/J move up/down · d delete"),
		"",
	}
	for i, s := range m.prefs.Sections {
		name := render.SanitizeInline(s.Name)
		if s.ID == client.FavouritesSection {
			name = "★ " + name
		}
		row := fmt.Sprintf("%s  %s", name, m.styles.MsgTimestamp.Render(fmt.Sprintf("%d · %s", len(s.Channels), sortLabel(s.Sort))))
		if i == m.modalCursor {
			lines = append(lines, m.styles.ModalSelected.Width(boxW-6).Render("▸ "+row))
		} else {
			lines = append(lines, m.styles.ModalItem.Width(boxW-6).Render("  "+row))
		}
	}
	if len(m.prefs.Sections) == 1 {
		lines = append(lines, "", m.styles.MsgTimestamp.Render("  No sections yet: press n to create one, then m on a conversation in the sidebar to move it there."))
	}
	if m.prompt != "" {
		lines = append(lines, "", m.modalInput.View())
	}
	return strings.Join(lines, "\n")
}
