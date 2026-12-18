// Command hytte-tui is a full-screen, end-to-end encrypted terminal client for hytte.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"

	"hyttechat.com/hytte-tui/internal/auth"
	"hyttechat.com/hytte-tui/internal/media"
	"hyttechat.com/hytte-tui/internal/notify"
	"hyttechat.com/hytte-tui/internal/search"
	"hyttechat.com/hytte-tui/internal/ui"
	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/update"
)

var (
	version          = "dev"
	releasePubKeyHex = "790aeec464373a158ce257bb90adc5b84c3a2e8c7b56fbdd9f71078ac79a0825"
)

func newUpdater() *update.Client {
	return &update.Client{
		Repo:       "hytte-chat/hytte-tui",
		BinaryName: "hytte-tui",
		PubKeyHex:  releasePubKeyHex,
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "hytte-tui: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("hytte-tui", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	var (
		serverFlag  string
		userFlag    string
		noKeyring   bool
		fresh       bool
		logoutFlag  bool
		desktopNot  bool
		bellNot     bool
		noCache     bool
		downloadDir string
		imagesMode  string
		showVersion bool
		doUpdate    bool
	)

	fs.StringVar(&serverFlag, "server", "", "hytte server URL (env: HYTTE_SERVER)")
	fs.StringVar(&serverFlag, "s", "", "shorthand for -server")
	fs.StringVar(&userFlag, "user", "", "account username (env: HYTTE_USER)")
	fs.StringVar(&userFlag, "u", "", "shorthand for -user")
	fs.BoolVar(&noKeyring, "no-keyring", false, "do not read or write the OS keyring")
	fs.BoolVar(&fresh, "fresh", false, "ignore any saved keyring session and sign in again")
	fs.BoolVar(&logoutFlag, "logout", false, "sign out, clear saved session and local search cache, then exit")
	fs.BoolVar(&desktopNot, "notify", true, "enable OS desktop notifications for mentions and DMs")
	fs.BoolVar(&bellNot, "bell", true, "ring terminal bell for mentions and DMs")
	fs.BoolVar(&noCache, "no-cache", false, "keep the local search index in memory only (do not write encrypted cache)")
	fs.StringVar(&downloadDir, "downloads", "", "directory for downloaded attachments (default: current directory)")
	fs.StringVar(&imagesMode, "images", "auto", "inline image protocol: auto, kitty, sixel, iterm2, halfblocks, or off")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")
	fs.BoolVar(&showVersion, "v", false, "shorthand for -version")
	fs.BoolVar(&doUpdate, "update", false, "update hytte-tui to the latest release and exit")

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "hytte-tui %s — end-to-end encrypted terminal client for hytte\n\n", version)
		fmt.Fprintln(os.Stderr, "Usage:")
		fmt.Fprintln(os.Stderr, "  hytte-tui [flags]")
		fmt.Fprintln(os.Stderr, "\nFlags:")
		fs.PrintDefaults()
		fmt.Fprintln(os.Stderr, "\nEnvironment:")
		fmt.Fprintln(os.Stderr, "  HYTTE_SERVER   default server URL")
		fmt.Fprintln(os.Stderr, "  HYTTE_USER     default username")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if showVersion {
		fmt.Printf("hytte-tui %s\n", version)
		return nil
	}
	if doUpdate {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return newUpdater().Run(ctx, version, os.Stdout)
	}

	prefs := auth.LoadPrefs()
	server := firstNonEmpty(serverFlag, os.Getenv("HYTTE_SERVER"), prefs.Server)
	user := firstNonEmpty(userFlag, os.Getenv("HYTTE_USER"), prefs.Username)
	server = auth.NormalizeServer(server)

	if logoutFlag {
		return doLogout(server, user)
	}

	prompter := &auth.Prompter{In: os.Stdin, Out: os.Stderr}
	if server == "" {
		raw, err := prompter.PromptLine("Server URL (e.g. https://chat.example.com): ")
		if err != nil {
			return err
		}
		server = auth.NormalizeServer(raw)
		if server == "" {
			return errors.New("a server URL is required")
		}
	}

	rootCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	ua := "hytte-tui/" + version
	opts := auth.Options{
		Server:    server,
		Username:  user,
		NoKeyring: noKeyring,
		Fresh:     fresh,
		UserAgent: ua,
	}

	c, resumed, err := auth.SignIn(rootCtx, opts, prompter)
	if err != nil {
		return err
	}

	runCtx, cancelRun := context.WithCancel(rootCtx)
	defer cancelRun()

	runErr := make(chan error, 1)
	startRun := func(cl *client.Client) {
		go func() {
			runErr <- cl.Run(runCtx)
		}()
	}
	startRun(c)

	// If we resumed a keyring session, verify it is still valid before entering
	// alt-screen so an expired session cleanly falls back to password sign-in.
	if resumed {
		readyCtx, cancelReady := context.WithTimeout(runCtx, 5*time.Second)
		readyDone := make(chan error, 1)
		go func() { readyDone <- c.WaitReady(readyCtx) }()

		select {
		case err := <-runErr:
			cancelReady()
			cancelRun()
			var ae *client.APIError
			if errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden) {
				_ = auth.DeleteSession(server, user)
				fmt.Fprintln(os.Stderr, "Saved session expired — please sign in again.")
				opts.Fresh = true
				c, _, err = auth.SignIn(rootCtx, opts, prompter)
				if err != nil {
					return err
				}
				runCtx, cancelRun = context.WithCancel(rootCtx)
				defer cancelRun()
				runErr = make(chan error, 1)
				startRun(c)
			} else {
				return err
			}
		case <-readyDone:
			cancelReady()
		}
	}

	if sess := c.Session(); sess != nil && sess.Username != "" {
		user = sess.Username
	}
	if user != "" {
		_ = auth.SavePrefs(auth.Prefs{Server: server, Username: user})
	}

	var cachePath string
	if !noCache && user != "" {
		cachePath = auth.SearchCachePath(server, user)
	}
	idx := search.Open(cachePath, c.Identity())

	notifier := &notify.Notifier{
		Desktop: desktopNot,
		Bell:    bellNot,
		Out:     os.Stderr,
	}

	// hytte-tui always uses the dark Nord theme; telling lipgloss up front
	// prevents termenv from sending an OSC 11 background query on /dev/tty
	// after Bubble Tea takes over stdin (which would stall input for seconds).
	lipgloss.SetHasDarkBackground(true)

	var termOut *os.File
	if term.IsTerminal(int(os.Stdout.Fd())) {
		termOut = os.Stdout
		// Detect Kitty / Sixel / iTerm2 / Halfblocks + cell pixel size ONCE
		// before Bubble Tea takes over /dev/tty so queries never stall input.
		media.InitGraphics(imagesMode)
	} else {
		media.InitGraphics("off")
	}

	model := ui.New(ui.Config{
		Client:       c,
		ServerURL:    server,
		Search:       idx,
		Notify:       notifier,
		DownloadDir:  downloadDir,
		ClipboardOut: os.Stderr,
		TermOut:      termOut,
		OnLogout: func(ctx context.Context) error {
			err := c.Logout(ctx)
			_ = auth.DeleteSession(server, user)
			_ = search.Wipe(cachePath)
			return err
		},
	})
	defer model.Cleanup()

	prog := tea.NewProgram(model, tea.WithAltScreen())
	if termOut != nil {
		defer func() {
			if clearSeq := media.ClearKittySequence(); clearSeq != "" {
				_, _ = termOut.WriteString(clearSeq)
			}
			_, _ = termOut.WriteString("\x1b[<u\x1b[>4;0m")
		}()
	}

	// If the server rejects our session while the TUI is open, exit cleanly.
	var fatalRunErr error
	go func() {
		err := <-runErr
		if err != nil && !errors.Is(err, context.Canceled) {
			fatalRunErr = err
			prog.Quit()
		}
	}()

	// Check for newer releases in the background (silent on dev builds / network errors).
	updateNotice := make(chan string, 1)
	go func() {
		uCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if latest, err := newUpdater().Check(uCtx, version); err == nil && latest != "" {
			updateNotice <- latest
		}
	}()

	_, runProgErr := prog.Run()
	cancelRun()

	if !model.LoggedOut() {
		_ = idx.Save()
	}

	if runProgErr != nil {
		return runProgErr
	}
	if fatalRunErr != nil && !model.LoggedOut() {
		return fatalRunErr
	}
	select {
	case latest := <-updateNotice:
		fmt.Fprintf(os.Stderr, "Update available: hytte-tui %s → %s (run `hytte-tui --update`)\n", version, latest)
	default:
	}
	return nil
}

func doLogout(server, user string) error {
	if server == "" || user == "" {
		return errors.New("specify -server and -user (or have a saved session) to log out")
	}
	if sess, err := auth.LoadSession(server, user); err == nil {
		if c, err := client.New(client.Config{Server: server, Session: sess, UserAgent: "hytte-tui/" + version}); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = c.Logout(ctx)
			cancel()
		}
	}
	_ = auth.DeleteSession(server, user)
	_ = search.Wipe(auth.SearchCachePath(server, user))
	fmt.Fprintf(os.Stderr, "Signed out %s@%s and cleared local cache.\n", user, strings.TrimPrefix(strings.TrimPrefix(server, "https://"), "http://"))
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
