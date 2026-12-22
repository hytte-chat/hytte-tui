package ui

// Scheduled messages: /schedule <when> <text>, and the /scheduled list
// (send now, reschedule, edit, cancel).

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte/pkg/client"
)

const maxScheduleAhead = 365 * 24 * time.Hour

var (
	clockRE  = regexp.MustCompile(`(?i)^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$`)
	inDurRE  = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)(m|min|mins|h|hr|hrs|d|w)$`)
	isoDate  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	weekdays = map[string]time.Weekday{
		"sun": time.Sunday, "sunday": time.Sunday, "mon": time.Monday, "monday": time.Monday,
		"tue": time.Tuesday, "tues": time.Tuesday, "tuesday": time.Tuesday, "wed": time.Wednesday, "wednesday": time.Wednesday,
		"thu": time.Thursday, "thurs": time.Thursday, "thursday": time.Thursday, "fri": time.Friday, "friday": time.Friday,
		"sat": time.Saturday, "saturday": time.Saturday,
	}
)

// ScheduleUsage explains the times /schedule understands.
const ScheduleUsage = `when: "in 30m", "in 2h", "in 1d", "15:30", "9am", "tomorrow" (9:00), "tomorrow 14:00", "mon 9:00", "2027-01-05 08:00"`

// parseClock reads "9", "9:30", "09:30", "9am", "5:15pm".
func parseClock(s string) (h, min int, ok bool) {
	mm := clockRE.FindStringSubmatch(strings.TrimSpace(s))
	if mm == nil {
		return 0, 0, false
	}
	h, _ = strconv.Atoi(mm[1])
	if mm[2] != "" {
		min, _ = strconv.Atoi(mm[2])
	}
	switch strings.ToLower(mm[3]) {
	case "am":
		if h < 1 || h > 12 {
			return 0, 0, false
		}
		if h == 12 {
			h = 0
		}
	case "pm":
		if h < 1 || h > 12 {
			return 0, 0, false
		}
		if h != 12 {
			h += 12
		}
	default:
		if mm[2] == "" { // a bare number is only a time with am/pm
			return 0, 0, false
		}
	}
	if h > 23 || min > 59 {
		return 0, 0, false
	}
	return h, min, true
}

func at(day time.Time, h, min int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), h, min, 0, 0, day.Location())
}

// ParseWhen reads a send time from the start of args and returns it with
// the rest (the message). Times are local; a time of day that has passed
// today means tomorrow, a weekday means its next occurrence (today if that
// time is still ahead).
func ParseWhen(args string, now time.Time) (time.Time, string, error) {
	f := strings.Fields(args)
	rest := func(n int) string {
		s := strings.TrimSpace(args)
		for i := 0; i < n; i++ {
			s = strings.TrimSpace(strings.TrimPrefix(s, f[i]))
		}
		return s
	}
	var t time.Time
	used := 0
	switch {
	case len(f) == 0:
		return time.Time{}, "", errors.New("missing time")
	case strings.EqualFold(f[0], "in") && len(f) > 1:
		mm := inDurRE.FindStringSubmatch(f[1])
		if mm == nil {
			return time.Time{}, "", fmt.Errorf("can't read %q as a duration (e.g. 30m, 2h, 1d)", f[1])
		}
		n, _ := strconv.ParseFloat(mm[1], 64)
		unit := map[string]time.Duration{"m": time.Minute, "min": time.Minute, "mins": time.Minute,
			"h": time.Hour, "hr": time.Hour, "hrs": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[strings.ToLower(mm[2])]
		t, used = now.Add(time.Duration(n*float64(unit))).Truncate(time.Minute), 2
	case strings.EqualFold(f[0], "today") || strings.EqualFold(f[0], "tomorrow") || weekdays[strings.ToLower(f[0])] != 0 || strings.EqualFold(f[0], "sun") || strings.EqualFold(f[0], "sunday"):
		h, min, used2 := 9, 0, 1
		if len(f) > 1 {
			if hh, mi, ok := parseClock(f[1]); ok {
				h, min, used2 = hh, mi, 2
			}
		}
		day := now
		switch w := strings.ToLower(f[0]); w {
		case "today":
			if used2 == 1 {
				return time.Time{}, "", errors.New(`"today" needs a time, e.g. today 17:00`)
			}
		case "tomorrow":
			day = now.AddDate(0, 0, 1)
		default:
			wd := weekdays[w]
			d := (int(wd) - int(now.Weekday()) + 7) % 7
			day = now.AddDate(0, 0, d)
			if !at(day, h, min).After(now) {
				day = day.AddDate(0, 0, 7)
			}
		}
		t, used = at(day, h, min), used2
	case isoDate.MatchString(f[0]):
		d, err := time.ParseInLocation("2006-01-02", f[0], now.Location())
		if err != nil {
			return time.Time{}, "", fmt.Errorf("can't read the date %q", f[0])
		}
		h, min, used2 := 9, 0, 1
		if len(f) > 1 {
			if hh, mi, ok := parseClock(f[1]); ok {
				h, min, used2 = hh, mi, 2
			}
		}
		t, used = at(d, h, min), used2
	default:
		if strings.Contains(f[0], "T") && isoDate.MatchString(strings.SplitN(f[0], "T", 2)[0]) {
			d, err := time.ParseInLocation("2006-01-02T15:04", f[0], now.Location())
			if err != nil {
				return time.Time{}, "", fmt.Errorf("can't read %q (use 2027-01-05T08:00)", f[0])
			}
			t, used = d, 1
			break
		}
		h, min, ok := parseClock(f[0])
		if !ok {
			return time.Time{}, "", fmt.Errorf("can't read %q as a time", f[0])
		}
		t, used = at(now, h, min), 1
		if !t.After(now) {
			t = at(now.AddDate(0, 0, 1), h, min)
		}
	}
	if !t.After(now) {
		return time.Time{}, "", errors.New("that time has already passed")
	}
	if t.Sub(now) > maxScheduleAhead {
		return time.Time{}, "", errors.New("messages can be scheduled at most a year ahead")
	}
	return t, rest(used), nil
}

func formatWhen(t, now time.Time) string {
	lt := t.Local()
	switch {
	case sameDay(lt, now):
		return "today " + lt.Format("15:04")
	case sameDay(lt, now.AddDate(0, 0, 1)):
		return "tomorrow " + lt.Format("15:04")
	case lt.Sub(now) < 6*24*time.Hour:
		return lt.Format("Mon 15:04")
	case lt.Year() == now.Year():
		return lt.Format("Mon Jan 2 15:04")
	}
	return lt.Format("Mon Jan 2 2006 15:04")
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Local().Date()
	return ay == by && am == bm && ad == bd
}

func (m *Model) scheduleCmd(args string) tea.Cmd {
	t, text, err := ParseWhen(args, time.Now())
	if err != nil {
		return m.setFlash("/schedule <when> <message>: "+err.Error()+" · "+ScheduleUsage, true)
	}
	if text == "" {
		return m.setFlash("/schedule <when> <message>: the message is missing", true)
	}
	if m.client == nil || m.activeCh == 0 {
		return m.setFlash("No active conversation", true)
	}
	ch, parent := m.composerConv()
	where := "#?"
	if c, ok := m.channelByID(ch); ok {
		where = ChannelLabel(c, m.userByName, m.me())
	}
	if parent > 0 {
		where += " (thread)"
	}
	c := m.client
	when := formatWhen(t, time.Now())
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := c.Schedule(ctx, ch, parent, text, t); err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{flash: "Scheduled for " + when + " in " + where + " (/scheduled to change it)"}
	}
}

// ── The /scheduled list ─────────────────────────────────────────────────────

func (m *Model) listScheduled(c *client.Client, ctx context.Context) scheduledLoadedMsg {
	items, err := c.ListScheduled(ctx)
	for _, it := range items {
		it.Text = render.SanitizeText(it.Text)
		it.Error = render.SanitizeInline(it.Error)
	}
	return scheduledLoadedMsg{items: items, err: err}
}

func (m *Model) openScheduledOverlay() tea.Cmd {
	m.scheduled = nil
	m.modalCursor = 0
	m.prompt = ""
	m.confirmSched = 0
	m.overlay = OverlayScheduled
	m.composer.Blur()
	return m.loadScheduledCmd()
}

func (m *Model) loadScheduledCmd() tea.Cmd {
	c := m.client
	if c == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return m.listScheduled(c, ctx)
	}
}

// scheduledDo runs fn, then reloads the list (the server handles one
// connection's packets in order, so the list shows the change).
func (m *Model) scheduledDo(flash string, fn func(ctx context.Context, c *client.Client) error) tea.Cmd {
	c := m.client
	if c == nil {
		return nil
	}
	return tea.Batch(m.setFlash(flash, false), func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := fn(ctx, c); err != nil {
			return scheduledLoadedMsg{err: err}
		}
		res := m.listScheduled(c, ctx)
		res.reload = true
		return res
	})
}

func (m *Model) handleScheduledKey(msg tea.KeyMsg) tea.Cmd {
	if m.prompt == "reschedule" {
		switch msg.String() {
		case "esc":
			m.prompt = ""
			m.modalInput.Reset()
			return nil
		case "enter":
			t, rest, err := ParseWhen(m.modalInput.Value(), time.Now())
			if err == nil && rest != "" {
				err = fmt.Errorf("can't read %q", rest)
			}
			if err != nil {
				return m.setFlash(err.Error()+" · "+ScheduleUsage, true)
			}
			id := m.promptSched
			m.prompt = ""
			m.modalInput.Reset()
			return m.scheduledDo("Rescheduled for "+formatWhen(t, time.Now()), func(ctx context.Context, c *client.Client) error {
				return c.RescheduleMessage(ctx, id, t)
			})
		}
		var cmd tea.Cmd
		m.modalInput, cmd = m.modalInput.Update(msg)
		return cmd
	}
	key := msg.String()
	var cur *client.Scheduled
	if m.modalCursor >= 0 && m.modalCursor < len(m.scheduled) {
		cur = m.scheduled[m.modalCursor]
	}
	if key != "x" && key != "d" && key != "delete" {
		m.confirmSched = 0
	}
	switch key {
	case "up", "k":
		if m.modalCursor > 0 {
			m.modalCursor--
		}
	case "down", "j":
		if m.modalCursor < len(m.scheduled)-1 {
			m.modalCursor++
		}
	case "s":
		if cur == nil {
			return nil
		}
		if cur.Status == "reencrypt" {
			return m.setFlash("It's being encrypted again for a new conversation key; try again in a moment", true)
		}
		id := cur.ID
		return m.scheduledDo("Sending now…", func(ctx context.Context, c *client.Client) error {
			return c.RescheduleMessage(ctx, id, time.Now())
		})
	case "r":
		if cur == nil {
			return nil
		}
		m.promptSched = cur.ID
		m.startPrompt("reschedule", "New time, e.g. tomorrow 9:00 or in 2h (Enter save · Esc back)", "")
	case "e":
		if cur == nil {
			return nil
		}
		if !cur.Editable {
			return m.setFlash("This message can't be edited on this device", true)
		}
		m.closeOverlay()
		m.editingSched = cur
		m.editingMsg = nil
		m.quoting = nil
		m.composer.SetValue(cur.Text)
		m.composer.CursorEnd()
		m.focus = FocusComposer
		return m.composer.Focus()
	case "x", "d", "delete":
		if cur == nil {
			return nil
		}
		if m.confirmSched != cur.ID {
			m.confirmSched = cur.ID
			return m.setFlash("Cancel this scheduled message? It won't be sent. Press x again to cancel it", true)
		}
		m.confirmSched = 0
		id := cur.ID
		return m.scheduledDo("Scheduled message cancelled", func(ctx context.Context, c *client.Client) error {
			return c.CancelScheduled(ctx, id)
		})
	case "q", "enter":
		m.closeOverlay()
	}
	return nil
}

func (m *Model) saveScheduledEditCmd(s *client.Scheduled, text string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := c.EditScheduled(ctx, s, text); err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{flash: "Scheduled message updated (" + formatWhen(s.SendAt, time.Now()) + ")"}
	}
}

func (m *Model) renderScheduledOverlay(boxW int) string {
	lines := []string{
		m.styles.ModalTitle.Render("Scheduled messages  (Esc close)"),
		m.styles.MsgTimestamp.Render("  s send now · r reschedule · e edit · x cancel · /schedule <when> <text> to add"),
		"",
	}
	if m.scheduled == nil {
		lines = append(lines, m.styles.MsgTimestamp.Render("  Loading…"))
	} else if len(m.scheduled) == 0 {
		lines = append(lines, m.styles.MsgTimestamp.Render("  No scheduled messages. Add one with /schedule tomorrow 9:00 <message>."))
	}
	now := time.Now()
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
		row := fmt.Sprintf("%s · %s%s\n   %s", formatWhen(s.SendAt, now), where, status, truncateStr(text, boxW-10))
		if i == m.modalCursor {
			lines = append(lines, m.styles.ModalSelected.Width(boxW-6).Render(row))
		} else {
			lines = append(lines, m.styles.ModalItem.Width(boxW-6).Render(row))
		}
	}
	if m.prompt == "reschedule" {
		lines = append(lines, "", m.modalInput.View())
	}
	return strings.Join(lines, "\n")
}
