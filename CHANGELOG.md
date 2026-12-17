# Changelog

All notable changes to `hytte-tui` will be documented in this file.

## [Unreleased]

### Added
- Full-screen Nord-themed terminal chat client built with Bubble Tea, Lip Gloss, and Glamour on top of `hyttechat.com/hytte/pkg/client`.
- Zero-plaintext end-to-end encryption: Argon2id password + TOTP sign-in with OS keyring session persistence (graceful fallback to per-start password prompt on headless/SSH systems; no secret written to disk).
- TOFU safety-number pinning (`FileTrust`) with changed-key warning banners and interactive `Ctrl+V` verification & approval modal.
- Three-pane responsive layout: sidebar (channels, private channels, DMs, unreads, presence), main message pane (syntax-highlighted Markdown, reactions, encrypted polls, jump-mark cards), collapsible thread pane, and multi-line composer with `:emoji:` and `@mention` autocompletion.
- Vim-style navigation (`j`/`k`/`g`/`G`, `Esc`/`i`, `[`/`]`), `Ctrl+K` fuzzy quick switcher, `Ctrl+F` local encrypted search (`from:`, `in:`, `has:file`, `is:thread`), encrypted file upload (`Ctrl+U` / `/upload`) and download (`o` / `/download`), OSC 52 copy-link (`y`) & jump marks (`J`), and terminal bell + OS desktop notifications.
