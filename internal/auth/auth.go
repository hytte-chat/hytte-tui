// Package auth signs hytte-tui in: it resumes a session kept in the OS
// keyring, or asks for username, password and TOTP code on the terminal.
//
// The keyring entry holds the session cookie, its CSRF token and the
// unwrapped private identity keys, so later starts need no password. Without
// a usable keyring (headless servers, SSH sessions without Secret Service)
// nothing is persisted and the password is asked on every start: no secret
// is ever written to disk by hytte-tui.
package auth

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"
	"golang.org/x/term"
	"hyttechat.com/hytte/pkg/client"
)

const keyringService = "hytte-tui"

// Prefs are the non-secret settings remembered between runs.
type Prefs struct {
	Server   string `json:"server"`
	Username string `json:"username"`
}

func prefsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "hytte-tui", "config.json")
}

// LoadPrefs reads the remembered server and username.
func LoadPrefs() Prefs {
	var p Prefs
	if path := prefsPath(); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &p)
		}
	}
	return p
}

// SavePrefs remembers server and username (no secrets).
func SavePrefs(p Prefs) error {
	path := prefsPath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(p, "", "  ")
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func account(server, user string) string {
	return strings.TrimRight(server, "/") + "|" + strings.ToLower(user)
}

func accountHash(server, user string) string {
	sum := sha256.Sum256([]byte(account(server, user)))
	return hex.EncodeToString(sum[:8])
}

// TrustPath returns the per-account TOFU safety-number pin file path
// (contains only public-key hashes, no secrets).
func TrustPath(server, user string) string {
	dir, err := os.UserConfigDir()
	if err != nil || server == "" || user == "" {
		return ""
	}
	return filepath.Join(dir, "hytte-tui", "trust-"+accountHash(server, user)+".json")
}

// SeenPath returns the per-account replay-guard file (envelope UUIDs seen),
// next to the trust pins.
func SeenPath(server, user string) string {
	if p := TrustPath(server, user); p != "" {
		return strings.TrimSuffix(p, ".json") + ".seen.json"
	}
	return ""
}

// SearchCachePath returns the per-account encrypted local search index path
// (sealed with the user's X25519 self-key).
func SearchCachePath(server, user string) string {
	dir, err := os.UserCacheDir()
	if err != nil || server == "" || user == "" {
		return ""
	}
	return filepath.Join(dir, "hytte-tui", "search-"+accountHash(server, user)+".enc")
}

// LoadSession returns the keyring session for server+user, if any.
func LoadSession(server, user string) (*client.Session, error) {
	raw, err := keyring.Get(keyringService, account(server, user))
	if err != nil {
		return nil, err
	}
	var s client.Session
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// SaveSession stores s in the keyring. It returns an error (and stores
// nothing) when no keyring is available.
func SaveSession(server string, s *client.Session) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return keyring.Set(keyringService, account(server, s.Username), string(data))
}

// DeleteSession forgets the keyring session.
func DeleteSession(server, user string) error {
	err := keyring.Delete(keyringService, account(server, user))
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// Prompter asks questions on the terminal.
type Prompter struct {
	In  *os.File
	Out io.Writer
	r   *bufio.Reader
}

// PromptLine reads a trimmed single line from the terminal.
func (p *Prompter) PromptLine(prompt string) (string, error) {
	return p.line(prompt)
}

func (p *Prompter) line(prompt string) (string, error) {
	if p.r == nil {
		p.r = bufio.NewReader(p.In)
	}
	fmt.Fprint(p.Out, prompt)
	s, err := p.r.ReadString('\n')
	if err != nil && s == "" {
		return "", err
	}
	return strings.TrimSpace(s), nil
}

func (p *Prompter) secret(prompt string) (string, error) {
	fmt.Fprint(p.Out, prompt)
	if term.IsTerminal(int(p.In.Fd())) {
		b, err := term.ReadPassword(int(p.In.Fd()))
		fmt.Fprintln(p.Out)
		return string(b), err
	}
	return p.line("")
}

// Options control SignIn.
type Options struct {
	Server    string
	Username  string
	NoKeyring bool // never read or write the keyring
	Fresh     bool // ignore a saved session
	Trust     client.TrustStore
	UserAgent string
	Logf      func(string, ...any)
}

func resolveTrust(o Options, user string) client.TrustStore {
	if o.Trust != nil {
		return o.Trust
	}
	if path := TrustPath(o.Server, user); path != "" {
		if t, err := client.OpenFileTrust(path); err == nil {
			return t
		}
	}
	return client.NewMemoryTrust()
}

// SignIn returns a client with an unlocked identity: from the keyring when
// possible, else after asking for the password (and TOTP code). The second
// result says whether the session came from the keyring.
func SignIn(ctx context.Context, o Options, p *Prompter) (*client.Client, bool, error) {
	cfg := client.Config{Server: o.Server, UserAgent: o.UserAgent, Logf: o.Logf}
	if !o.NoKeyring && !o.Fresh && o.Username != "" {
		if s, err := LoadSession(o.Server, o.Username); err == nil {
			cfg.Session = s
			cfg.Trust = resolveTrust(o, o.Username)
			cfg.SeenPath = SeenPath(o.Server, o.Username)
			c, err := client.New(cfg)
			if err == nil {
				return c, true, nil
			}
			_ = DeleteSession(o.Server, o.Username)
		}
	}
	user := o.Username
	if user == "" {
		var err error
		if user, err = p.line("Username: "); err != nil || user == "" {
			return nil, false, errors.New("a username is required")
		}
	}
	cfg.Session = nil
	cfg.Trust = resolveTrust(o, user)
	cfg.SeenPath = SeenPath(o.Server, user)
	c, err := client.New(cfg)
	if err != nil {
		return nil, false, err
	}
	for attempt := 0; ; attempt++ {
		pw, err := p.secret(fmt.Sprintf("Password for %s@%s: ", user, hostOf(o.Server)))
		if err != nil {
			return nil, false, err
		}
		fmt.Fprintln(p.Out, "Unlocking keys…")
		err = c.Login(ctx, user, pw, func(context.Context) (string, error) {
			return p.line("Authentication code (or a backup code): ")
		})
		if err == nil {
			break
		}
		var ae *client.APIError
		if attempt < 2 && errors.As(err, &ae) && ae.Status == 401 {
			fmt.Fprintf(p.Out, "%v — try again.\n", err)
			continue
		}
		return nil, false, err
	}
	if !o.NoKeyring {
		if err := SaveSession(o.Server, c.Session()); err != nil {
			fmt.Fprintf(p.Out, "Note: no system keyring available (%v); you'll be asked for your password next time.\n", err)
		}
	}
	return c, false, nil
}

// NormalizeServer cleans a user-supplied server URL, defaulting to https://
// (or http:// for localhost / loopback addresses) when no scheme is given.
func NormalizeServer(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		// L-11: only downgrade to plain http for an exact "localhost" host
		// or a real loopback IP — not for "localhost.evil.com" or
		// "127.attacker.example".
		s = "https://" + s
		if u, err := url.Parse(s); err == nil {
			host := strings.ToLower(u.Hostname())
			if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
				s = "http://" + strings.TrimPrefix(s, "https://")
			}
		}
	}
	return strings.TrimRight(s, "/")
}

func hostOf(server string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(server, "https://"), "http://")
	return strings.TrimRight(s, "/")
}
