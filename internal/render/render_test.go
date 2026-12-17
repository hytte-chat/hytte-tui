package render

import (
	"strings"
	"testing"

	"hyttechat.com/hytte-tui/internal/theme"
	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

func TestReplaceShortcodesAndMatchEmoji(t *testing.T) {
	got := ReplaceShortcodes("ship it :rocket: `:rocket:` and ```\n:fire:\n``` :fire:")
	if !strings.Contains(got, "🚀") || !strings.Contains(got, "`:rocket:`") || !strings.Contains(got, "```\n:fire:\n```") || !strings.HasSuffix(got, "🔥") {
		t.Fatalf("unexpected ReplaceShortcodes output: %q", got)
	}
	matches := MatchEmoji(":roc", 5)
	if len(matches) == 0 || matches[0].Code != "rocket" {
		t.Fatalf("expected rocket first, got %+v", matches)
	}
}

func TestPermalinks(t *testing.T) {
	base := "https://chat.example.com"
	u := BuildPermalink(base, 4, 99, 0)
	if u != "https://chat.example.com/#c/4/m/99" {
		t.Fatalf("BuildPermalink = %q", u)
	}
	ref, ok := ParsePermalink(u, base)
	if !ok || ref.Channel != 4 || ref.Parent != 0 || ref.ID != 99 {
		t.Fatalf("ParsePermalink = %+v, %v", ref, ok)
	}

	tu := BuildPermalink(base, 4, 120, 99)
	tref, ok := ParsePermalink(tu, base)
	if !ok || tref.Channel != 4 || tref.Parent != 99 || tref.ID != 120 {
		t.Fatalf("thread ParsePermalink = %+v, %v", tref, ok)
	}

	// Cross-origin link must be ignored.
	if _, ok := ParsePermalink("https://evil.example.com/#c/4/m/99", base); ok {
		t.Fatal("expected cross-origin permalink to be rejected")
	}

	// Extract ignores fenced code blocks and deduplicates.
	body := "see " + u + " and " + u + " and ```\n" + tu + "\n```"
	refs := ExtractPermalinks(body, base)
	if len(refs) != 1 || refs[0].ID != 99 {
		t.Fatalf("ExtractPermalinks = %+v, want [99]", refs)
	}
}

func TestFormatPollAndMarkdown(t *testing.T) {
	var md Markdown
	out := md.Render("Hello **cabin** `code`", 60)
	if !strings.Contains(out, "cabin") || !strings.Contains(out, "code") {
		t.Fatalf("Markdown.Render = %q", out)
	}

	st := theme.Default()
	pollOut := FormatPoll(st, &e2e.PollPayload{
		Question: "Lunch?",
		Options:  []e2e.PollOption{{ID: "a", Label: "Ramen"}, {ID: "b", Label: "Tacos"}},
	}, &client.PollState{TotalVoters: 3}, map[string]int{"a": 2, "b": 1}, map[string]bool{"a": true}, 60)
	if !strings.Contains(pollOut, "Lunch?") || !strings.Contains(pollOut, "Ramen") || !strings.Contains(pollOut, "66%") {
		t.Fatalf("FormatPoll = %q", pollOut)
	}
}

func TestOSC8HyperlinksAndExtractLinks(t *testing.T) {
	var md Markdown
	longURL := "https://example.com/very/long/path/to/some/release/artifact/with/lots/of/query?foo=bar&baz=qux1234567890"
	rendered := md.Render("See "+longURL+" and [docs](https://docs.hyttechat.com/guides/bots) and `https://ignored.example.com`.", 50)
	if !strings.Contains(rendered, "\x1b]8;;"+longURL+"\x1b\\") {
		t.Fatalf("expected intact OSC 8 hyperlink for long URL, got %q", rendered)
	}
	if !strings.Contains(rendered, "\x1b]8;;https://docs.hyttechat.com/guides/bots\x1b\\") {
		t.Fatalf("expected OSC 8 hyperlink for markdown link, got %q", rendered)
	}
	if strings.Contains(rendered, "\x1b]8;;https://ignored.example.com") {
		t.Fatalf("inline code URL should not be turned into an OSC 8 link")
	}
	links := ExtractLinks("See " + longURL + " and [docs](https://docs.hyttechat.com/guides/bots) and `https://ignored.example.com`.")
	if len(links) != 2 || links[0] != "https://docs.hyttechat.com/guides/bots" || links[1] != longURL {
		t.Fatalf("ExtractLinks = %v", links)
	}
}
