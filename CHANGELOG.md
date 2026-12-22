# Changelog

All notable changes to `hytte-tui` will be documented in this file.

## [Unreleased]

## [0.4.0] - 2026-12-22

### Added
- **Quotes and forwards:** quote-replies show the quoted message above the reply as `│ @alice: excerpt`, using the original when it is loaded. Forwards show "↪ Forwarded from @alice · #channel" with the forwarded text. To quote-reply, select a message and press `Q`: the composer shows what you're quoting until you send (Esc cancels).
- **Voice messages** show as `🎤 Voice message 0:42`; `p` plays and `o` saves them like other attachments.
- **Scheduled messages:** `/schedule <when> <message>` schedules a message for the current conversation or thread. Times can be `in 30m`, `in 2h`, `15:30`, `9am`, `tomorrow`, `tomorrow 14:00`, `mon 9:00` or `2027-01-05 08:00`. `/scheduled` lists them with their time, conversation and status: `s` sends one now, `r` reschedules, `e` edits the text in the composer and `x` cancels (pressed twice).
- **User groups:** `@` completion offers groups, and a mention of a group you're in highlights the message (`@ you`) and notifies like a personal mention.
- **Bot commands:** `/` completes the commands of the bots in the conversation (`/name@bot` when names clash). Bot replies only you see appear above the composer; `/dismiss` hides them.
- **Bot buttons:** buttons and menu options on bot messages are numbered; select the message and press `1`–`9` or type `/act N`. Actions that ask for confirmation run when repeated within 15 seconds.
- **Sidebar sections and favourites**, synced with the web app: the sidebar shows your Favourites and sections in their sort order. In the sidebar, `f` stars a conversation, `m` moves it to a section (or a new one) and `K`/`J` move it up or down in a section in your own order; `/fav` and `/move` do the same for the open conversation. `S` or `/sections` creates, renames, sorts (your order, A–Z, recent activity), reorders and deletes sections. Collapsed sections are shown expanded.

### Changed
- Requires `hyttechat.com/hytte` v1.3.0.

## [0.3.0] - 2026-12-21

### Security
- **Terminal escape sequences:** control and escape sequences are stripped from all text that comes from the server or other users (messages, names, channel topics, attachment names, notifications), so a message can't rewrite your terminal or hide content.
- **Safe attachment saving:** attachment names are cleaned and length-limited, files are never written outside the chosen folder, and an existing file is never overwritten.
- **Opening attachments (`p` / `/open`):** only files whose actual content is a known image, audio or video format are opened, and the file extension and player are chosen from that check, not from the sender's claim. Anything else must be saved instead.
- **Previews:** image dimensions and animated GIF frames are checked before decoding, attachments with an unknown size aren't auto-previewed, and preview downloads are capped at the declared size. Video thumbnails still work, with `ffmpeg` restricted to local input, the detected container type, and bounded probing and output.
- **Server addresses:** plain `http://` is only used for exactly `localhost` or a loopback IP; look-alike hosts such as `localhost.example.com` now use `https://`.
- **Replay protection survives restarts:** seen message IDs are kept in a `.seen.json` file next to the trust pins.

### Changed
- Requires `hyttechat.com/hytte` v1.2.0.
- Editing one of your own messages re-sends its attachment names in cleaned-up form.

## [0.2.0] - 2026-12-18

### Added
- **Signed self-updates (`--update`):** Download, verify (Ed25519 `checksums.txt.sig` + SHA-256 via `hyttechat.com/hytte/pkg/update`), and install the latest `hytte-tui` release in place, with a non-blocking update notice printed on exit when a newer release is available.
- Ed25519 release checksum signatures (`checksums.txt.sig`) alongside Sigstore cosign bundles in GitHub Releases.

## [0.1.0] - 2026-12-17

### Added
- Full-screen Nord-themed terminal chat client built with Bubble Tea, Lip Gloss, and Glamour on top of `hyttechat.com/hytte/pkg/client`.
- Zero-plaintext end-to-end encryption: Argon2id password + TOTP sign-in with OS keyring session persistence (graceful fallback to per-start password prompt on headless/SSH systems; no secret written to disk).
- TOFU safety-number pinning (`FileTrust`) with changed-key warning banners and interactive `Ctrl+V` verification & approval modal.
- Three-pane responsive layout: sidebar (channels, private channels, DMs, unreads, presence), main message pane (syntax-highlighted Markdown, reactions, encrypted polls, jump-mark cards), collapsible thread pane, and multi-line composer with `:emoji:` and `@mention` autocompletion.
- Vim-style navigation (`j`/`k`/`g`/`G`, `Esc`/`i`, `[`/`]`), `Ctrl+K` fuzzy quick switcher, `Ctrl+F` local encrypted search (`from:`, `in:`, `has:file`, `is:thread`), encrypted file upload (`Ctrl+U` / `/upload`) and download (`o` / `/download`), OSC 52 copy-link (`y`) & jump marks (`J`), and terminal bell + OS desktop notifications.
