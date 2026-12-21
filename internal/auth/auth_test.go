package auth

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeServer(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"chat.example.com", "https://chat.example.com"},
		{"chat.example.com/", "https://chat.example.com"},
		{"https://chat.example.com///", "https://chat.example.com"},
		{"http://chat.example.com/", "http://chat.example.com"},
		{"localhost:8080", "http://localhost:8080"},
		{"127.0.0.1:8080/", "http://127.0.0.1:8080"},
		{"[::1]:8080", "http://[::1]:8080"},
		{"LocalHost:8080", "http://LocalHost:8080"},
		// L-11: look-alike hosts must not be downgraded to plaintext.
		{"localhost.evil.com", "https://localhost.evil.com"},
		{"localhostattacker.com:8080", "https://localhostattacker.com:8080"},
		{"127.attacker.example", "https://127.attacker.example"},
		{"[::1].evil.com", "https://[::1].evil.com"},
	}
	for _, tc := range cases {
		if got := NormalizeServer(tc.in); got != tc.want {
			t.Errorf("NormalizeServer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHostOf(t *testing.T) {
	if got := hostOf("https://chat.example.com/"); got != "chat.example.com" {
		t.Fatalf("hostOf = %q", got)
	}
	if got := hostOf("http://localhost:8080/"); got != "localhost:8080" {
		t.Fatalf("hostOf = %q", got)
	}
}

func TestPrefsAndPaths(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "cfg"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))
	t.Setenv("HOME", tmp)

	want := Prefs{Server: "https://chat.example.com", Username: "alice"}
	if err := SavePrefs(want); err != nil {
		t.Fatalf("SavePrefs: %v", err)
	}
	got := LoadPrefs()
	if got != want {
		t.Fatalf("LoadPrefs = %+v, want %+v", got, want)
	}

	tp1 := TrustPath("https://chat.example.com/", "Alice")
	tp2 := TrustPath("https://chat.example.com", "alice")
	if tp1 == "" || tp1 != tp2 {
		t.Fatalf("TrustPath normalization mismatch: %q vs %q", tp1, tp2)
	}
	if !strings.HasSuffix(tp1, ".json") {
		t.Fatalf("unexpected trust path: %q", tp1)
	}

	cp1 := SearchCachePath("https://chat.example.com/", "Alice")
	cp2 := SearchCachePath("https://chat.example.com", "alice")
	if cp1 == "" || cp1 != cp2 || !strings.HasSuffix(cp1, ".enc") {
		t.Fatalf("unexpected search cache path: %q vs %q", cp1, cp2)
	}

	if TrustPath("", "alice") != "" || SearchCachePath("https://x", "") != "" {
		t.Fatalf("expected empty path when server or user is missing")
	}
}

func TestPrompterLineAndSecret(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	go func() {
		_, _ = w.WriteString("  alice  \nsuper-secret\n")
		_ = w.Close()
	}()

	var out bytes.Buffer
	p := &Prompter{In: r, Out: &out}

	line, err := p.PromptLine("User: ")
	if err != nil || line != "alice" {
		t.Fatalf("PromptLine = (%q, %v), want (alice, nil)", line, err)
	}
	sec, err := p.secret("Pass: ")
	if err != nil || sec != "super-secret" {
		t.Fatalf("secret = (%q, %v), want (super-secret, nil)", sec, err)
	}
	if !strings.Contains(out.String(), "User: ") || !strings.Contains(out.String(), "Pass: ") {
		t.Fatalf("unexpected prompt output: %q", out.String())
	}
}
