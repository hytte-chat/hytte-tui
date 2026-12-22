package ui

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"hyttechat.com/hytte-tui/internal/render"
	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

// H-4: every string that arrives from the server or another user is passed
// through render.SanitizeText/SanitizeInline when it enters the model, so no
// terminal escape sequence (OSC 52 clipboard writes, OSC 8 link spoofing,
// title changes, CSI screen clears…) can ever reach the TTY. Messages are
// copied first so the client's own cache is not mutated concurrently.

func sanitizeMessage(msg *client.Message) *client.Message {
	if msg == nil {
		return nil
	}
	cp := *msg
	cp.Author = render.SanitizeInline(cp.Author)
	cp.Text = render.SanitizeText(cp.Text)
	if len(cp.Attachments) > 0 {
		atts := make([]e2e.Attachment, len(cp.Attachments))
		for i, a := range cp.Attachments {
			a.Name = render.SanitizeInline(a.Name)
			a.Type = render.SanitizeInline(a.Type)
			atts[i] = a
		}
		cp.Attachments = atts
	}
	if cp.Poll != nil {
		p := *cp.Poll
		p.Question = render.SanitizeInline(p.Question)
		opts := make([]e2e.PollOption, len(p.Options))
		for i, o := range p.Options {
			o.Label = render.SanitizeInline(o.Label)
			opts[i] = o
		}
		p.Options = opts
		cp.Poll = &p
	}
	if q := cp.Quote; q != nil {
		cp.Quote = &e2e.Quote{ID: q.ID, A: render.SanitizeInline(q.A), TS: q.TS, X: render.SanitizeInline(q.X)}
	}
	if f := cp.Forward; f != nil {
		cp.Forward = &e2e.Forward{A: render.SanitizeInline(f.A), T: render.SanitizeText(f.T), TS: f.TS,
			From: render.SanitizeInline(f.From), C: render.SanitizeText(f.C)}
	}
	if ui := cp.UI; ui != nil {
		nu := &e2e.UI{}
		for _, b := range ui.Buttons {
			nu.Buttons = append(nu.Buttons, e2e.UIButton{ID: b.ID, Label: render.SanitizeInline(b.Label),
				Style: b.Style, Confirm: render.SanitizeInline(b.Confirm)})
		}
		if sel := ui.Select; sel != nil {
			ns := &e2e.UISelect{ID: sel.ID, Placeholder: render.SanitizeInline(sel.Placeholder)}
			for _, o := range sel.Options {
				ns.Options = append(ns.Options, e2e.UISelectItem{Value: o.Value, Label: render.SanitizeInline(o.Label)})
			}
			nu.Select = ns
		}
		cp.UI = nu
	}
	if len(cp.Reactions) > 0 {
		rs := make([]client.Reaction, len(cp.Reactions))
		for i, r := range cp.Reactions {
			r.Emoji = render.SanitizeInline(r.Emoji)
			users := make([]string, len(r.Users))
			for j, u := range r.Users {
				users[j] = render.SanitizeInline(u)
			}
			r.Users = users
			rs[i] = r
		}
		cp.Reactions = rs
	}
	return &cp
}

func sanitizeMessages(msgs []*client.Message) []*client.Message {
	out := make([]*client.Message, len(msgs))
	for i, m := range msgs {
		out[i] = sanitizeMessage(m)
	}
	return out
}

func sanitizeUser(u client.User) client.User {
	u.Name = render.SanitizeInline(u.Name)
	u.FullName = render.SanitizeInline(u.FullName)
	u.Nickname = render.SanitizeInline(u.Nickname)
	u.StatusEmoji = render.SanitizeInline(u.StatusEmoji)
	u.StatusText = render.SanitizeInline(u.StatusText)
	u.Status = render.SanitizeInline(u.Status)
	return u
}

func sanitizeChannel(ch client.Channel) client.Channel {
	ch.Name = render.SanitizeInline(ch.Name)
	ch.Topic = render.SanitizeInline(ch.Topic)
	if len(ch.Members) > 0 {
		ms := make([]string, len(ch.Members))
		for i, n := range ch.Members {
			ms[i] = render.SanitizeInline(n)
		}
		ch.Members = ms
	}
	if len(ch.Bots) > 0 {
		bs := make([]string, len(ch.Bots))
		for i, n := range ch.Bots {
			bs[i] = render.SanitizeInline(n)
		}
		ch.Bots = bs
	}
	return ch
}

const maxDownloadNameBytes = 200

// sanitizeDownloadName turns a sender-controlled attachment name into a safe
// basename for saving (M-4): no terminal escapes or control characters, no
// directory components (either separator), no "." / "..", and no leading dots,
// so attachments can never be saved as hidden dotfiles like .bash_profile.
func sanitizeDownloadName(raw string) string {
	name := render.SanitizeInline(raw)
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.TrimSpace(strings.TrimLeft(name, ". "))
	if len(name) > maxDownloadNameBytes {
		ext := path.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		name = strings.ToValidUTF8(name[:maxDownloadNameBytes-len(ext)], "") + ext
	}
	if name == "" || name == "/" || strings.ContainsAny(name, "/\x00") {
		return "hytte-attachment"
	}
	return name
}

// createUnique creates a new file named base inside dir, adding -1, -2, …
// before the extension on collision. It uses O_EXCL so an existing file is
// never overwritten, and verifies the result stays directly inside dir.
func createUnique(dir, base string, data []byte) (string, error) {
	dir = filepath.Clean(dir)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 0; i < 1000; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s-%d%s", stem, i, ext)
		}
		dst := filepath.Join(dir, name)
		if filepath.Dir(dst) != dir {
			return "", fmt.Errorf("refusing to save outside %s", dir)
		}
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			_ = os.Remove(dst)
			return "", err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(dst)
			return "", err
		}
		return dst, nil
	}
	return "", fmt.Errorf("too many files named %s in %s", base, dir)
}
