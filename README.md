# hytte-tui

An end-to-end encrypted terminal client for [hytte](https://hyttechat.com) — built
with [Bubble Tea](https://github.com/charmbracelet/bubbletea),
[Lip Gloss](https://github.com/charmbracelet/lipgloss), and
[Glamour](https://github.com/charmbracelet/glamour) on top of hytte's shared Go E2E SDK (`pkg/client`).

Everything is encrypted, decrypted, and signed locally in your terminal — identical to the hytte web app. The server never sees plaintext messages, attachments, polls, or search queries.

## Features

- **Zero-knowledge auth & key unlock**: Argon2id password derivation + TOTP / backup-code MFA, with optional OS keyring session persistence. On headless servers or SSH sessions without a keyring, `hytte-tui` simply asks for your password at startup and never writes secrets to disk.
- **Safety numbers & TOFU**: Automatic trust-on-first-use identity pinning with warning banners when a teammate's identity key changes, and an interactive `Ctrl+V` verification & approval modal.
- **Nord theme & responsive layout**: Sidebar (channels, private channels, DMs, unread badges, presence), main message pane (syntax-highlighted Markdown, reactions, encrypted polls, jump-mark previews), collapsible thread pane, and multi-line composer.
- **Fast keyboard workflow**: Vim-style navigation (`j`/`k`/`g`/`G`), `Ctrl+K` fuzzy quick switcher, `:emoji:` and `@mention` tab-completion, interactive TUI file & folder picker for encrypted upload/download, high-resolution inline images & animated GIFs via `go-termimg` (**Kitty Graphics Protocol** with `U+10EEEE` Unicode placeholders, **Sixel**, **iTerm2**, and automatic halfblock fallback + video thumbnail & external playback via `p`), unbroken OSC 8 clickable links (`Ctrl+Click` + `L` to open), and OSC 52 copy-link (`y`) / jump marks (`J`).
- **Local encrypted search (`Ctrl+F`)**: Full-text search over decrypted messages with `from:`, `in:`, `has:file`, and `is:thread` filters. Optionally persisted on disk sealed with AES-256-GCM under a key derived from your own X25519 identity (`--no-cache` disables disk persistence).
- **Notifications**: Terminal bell and OS desktop notifications for DMs and `@mentions` (`@you`, `@here`, `@channel`, `@all`, and user groups you're in).
- **hytte 1.3**: quote-replies (`Q`) and forwards, voice messages (play/save), scheduled messages (`/schedule`, `/scheduled`), favourites and sidebar sections synced with the web app, bot slash commands with completion, replies only you see, and bot buttons as numbered actions.

## Quick Start

```bash
# Install with Go
go install hyttechat.com/hytte-tui@latest

# Or build from source
go build -o hytte-tui .

# Connect to your hytte server
hytte-tui -s https://chat.example.com -u alice
```

You can also set `HYTTE_SERVER` and `HYTTE_USER` in your shell environment, or let `hytte-tui` remember your last server and username in its non-secret config file.

## Flags

| Flag | Default | Description |
| --- | --- | --- |
| `-s`, `-server` | `$HYTTE_SERVER` | hytte server URL |
| `-u`, `-user` | `$HYTTE_USER` | Account username |
| `-no-keyring` | `false` | Never read or write the OS keyring |
| `-fresh` | `false` | Ignore a saved keyring session and sign in again |
| `-logout` | `false` | Sign out, clear keyring session & local search cache, then exit |
| `-notify` | `true` | Enable OS desktop notifications for mentions and DMs |
| `-bell` | `true` | Ring terminal bell for mentions and DMs |
| `-no-cache` | `false` | Keep local search index in memory only |
| `-downloads` | `.` | Directory for decrypted attachment downloads |
| `-images` | `auto` | Inline image protocol (`auto`, `kitty`, `sixel`, `iterm2`, `halfblocks`, `off`) |
| `-update` | `false` | Download, verify (Ed25519 + SHA-256), and install the latest release in place |
| `-v`, `-version` | `false` | Print version and exit |

## Keybindings

### Global
| Key | Action |
| --- | --- |
| `Ctrl+K` | Quick switcher (channels, DMs, start DM with anyone) |
| `Ctrl+F` | Local encrypted search |
| `Ctrl+T` | Toggle thread pane |
| `Ctrl+U` | Upload & encrypt a file |
| `Ctrl+V` | Safety numbers & changed-key approval |
| `Ctrl+B` | Toggle sidebar |
| `Alt+Up` / `Alt+Down` | Previous / next conversation |
| `Ctrl+J` / `Shift+Enter` | Insert newline in composer (`Alt+Enter` also works) |
| `Ctrl+C` / `Ctrl+Q` | Quit immediately from any mode |

### Navigation Mode (`Esc` from composer, `i` to return)
| Key | Action |
| --- | --- |
| `j` / `k` | Move selection down / up |
| `g` / `G` | Jump to top (load older history) / jump to latest |
| `h` / `l` | Move focus left / right between panes |
| `[` / `]` | Previous / next conversation |
| `t` / `Enter` | Open thread for selected message |
| `r` | Quick react to selected message |
| `e` / `d` | Edit / delete your own selected message |
| `y` / `Y` | Copy permalink / copy message text (OSC 52) |
| `J` / `L` | Jump to a permalink / open web link in browser |
| `o` | Open folder picker to decrypt & save attachment |
| `p` | Decrypt & play video/audio or view image in external player |
| `1`–`9` | Vote on the selected poll, or run that action of a bot message |
| `Q` | Quote-reply to the selected message (then type; `Esc` cancels) |
| `f` / `m` (sidebar) | Favourite / move the conversation to a section |
| `K` / `J` (sidebar) | Move the conversation up / down in its section |
| `S` (sidebar) | Manage sidebar sections (create, rename, sort, reorder, delete) |
| `/` | Open local search |
| `?` | Show keybindings help |

## Slash Commands

- `/upload [path] [caption]` — open the file picker (or upload a path directly)
- `/download [dir]` — open the folder picker (or save directly to `dir`)
- `/play` / `/open` — decrypt & play/open the selected attachment (or open link)
- `/poll "Question" "Option 1" "Option 2"` — create an encrypted poll
- `/dm <username>` — open or start a direct message
- `/verify` — open the safety-numbers dialog
- `/approve <username>` — approve a teammate's changed identity key
- `/react <emoji>` — react to the selected message
- `/search [query]` — open local encrypted search
- `/jump <permalink>` — jump to a message permalink
- `/schedule <when> <message>` — schedule a message (`in 2h`, `15:30`, `9am`, `tomorrow 14:00`, `mon 9:00`, `2027-01-05 08:00`)
- `/scheduled` — your scheduled messages: send now, reschedule, edit, cancel
- `/fav`, `/move`, `/sections` — favourite or move the open conversation, manage sidebar sections
- `/<command>` — run a bot's slash command (`/name@bot` when names clash); `/act N` runs action N of the selected bot message; `/dismiss` hides bot replies only you see
- `/help` — show keybindings
- `/logout` — sign out, delete keyring session, and wipe encrypted search cache
- `/quit` — exit `hytte-tui`

## License

MIT — see [LICENSE.md](LICENSE.md).
