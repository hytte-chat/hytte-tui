// Package notify delivers terminal bell and desktop notifications (via beeep)
// for incoming DMs and @mentions.
package notify

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/gen2brain/beeep"

	"hyttechat.com/hytte-tui/internal/render"
)

// Notifier controls terminal bell and OS desktop notifications.
type Notifier struct {
	Desktop bool
	Bell    bool
	Out     io.Writer
}

var mentionRE = regexp.MustCompile(`(?i)(^|[^\w@])@([a-z0-9_-]{1,32})\b`)

// MentionsUser reports whether text mentions username, @channel, @all, or @here.
func MentionsUser(text, username string) bool {
	if text == "" || username == "" {
		return false
	}
	me := strings.ToLower(username)
	for _, m := range mentionRE.FindAllStringSubmatch(text, -1) {
		who := strings.ToLower(m[2])
		if who == me || who == "channel" || who == "all" || who == "here" {
			return true
		}
	}
	return false
}

// Alert rings the terminal bell and/or sends an OS desktop notification.
// Errors on headless systems without a desktop notification daemon are ignored.
func (n *Notifier) Alert(title, body string) {
	if n == nil {
		return
	}
	if n.Bell {
		w := n.Out
		if w == nil {
			w = os.Stdout
		}
		_, _ = fmt.Fprint(w, "\a")
	}
	if n.Desktop {
		title = render.SanitizeInline(title)
		b := strings.TrimSpace(render.SanitizeText(body))
		if len([]rune(b)) > 160 {
			b = string([]rune(b)[:159]) + "…"
		}
		go func() { _ = beeep.Notify(title, b, "") }()
	}
}
