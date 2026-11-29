package lingon

import (
	"context"
	"time"

	"pkt.systems/lingon/internal/desktopnotify"
	"pkt.systems/lingon/internal/session"
	"pkt.systems/lingon/internal/trace"
	"pkt.systems/pslog"
)

// InteractiveOptions configures a local interactive Lingon session.
type InteractiveOptions struct {
	// ConfigFile selects the config file passed to newly created detached terminals.
	ConfigFile string
	// HeadlessExecutable overrides the Lingon executable for embedded hosts.
	HeadlessExecutable string
	// ConfigDir identifies the host configuration root used by detached terminals.
	ConfigDir string
	// Endpoint is the relay base URL. It is required when Publish is true.
	Endpoint string
	// Token is an initial relay access token.
	Token string
	// AuthFile supplies and refreshes relay credentials when publishing.
	AuthFile string
	// SessionID identifies the initial terminal. When empty, a publishing host
	// generates an ID and a local-only host uses DefaultSessionID.
	SessionID string
	// Cols and Rows request initial geometry. Zero uses the terminal size.
	Cols int
	Rows int
	// Shell overrides the default shell executable.
	Shell string
	// Term sets TERM for the child PTY.
	Term string
	// Respawn starts a new shell when the current shell exits.
	Respawn bool
	// Offline starts with relay publishing paused.
	Offline bool
	Theme   string
	// Publish enables relay publishing. Supply Token or AuthFile.
	Publish bool
	// PublishControl requests the controller lease for the host on connect.
	PublishControl bool
	HostnameOnly   bool
	// ScrollbackLines caps retained history rows. Nonpositive values use
	// DefaultScrollbackLines.
	ScrollbackLines int
	// MaxReplayScreens bounds pending publisher output in units of one encoded
	// full-screen snapshot. Nonpositive values use 10.
	MaxReplayScreens            int
	TLSDir                      string
	Insecure                    bool
	DisableDesktopNotifications bool
	DesktopNotifier             desktopnotify.Notifier
	Logger                      pslog.Logger
	Trace                       *trace.Writer
	// OnExit is called once when Interactive returns, including after startup
	// errors. It receives the initial session ID, start time and run error.
	OnExit func(sessionID string, startedAt time.Time, err error)
	// Restore follows each selected local or attached session's window size.
	Restore bool
}

// Interactive starts a local terminal UI on the process's stdin and stdout.
// It can publish its PTY sessions to the relay and open attached tabs.
func Interactive(ctx context.Context, opts InteractiveOptions) error {
	startedAt := time.Now()
	runner := session.New(session.Options{
		ConfigDir:                   opts.ConfigDir,
		ConfigFile:                  opts.ConfigFile,
		HeadlessExecutable:          opts.HeadlessExecutable,
		Endpoint:                    opts.Endpoint,
		Token:                       opts.Token,
		AuthFile:                    opts.AuthFile,
		SessionID:                   opts.SessionID,
		Cols:                        opts.Cols,
		Rows:                        opts.Rows,
		Shell:                       opts.Shell,
		Term:                        opts.Term,
		Respawn:                     opts.Respawn,
		Restore:                     opts.Restore,
		Offline:                     opts.Offline,
		Theme:                       opts.Theme,
		Publish:                     opts.Publish,
		PublishControl:              opts.PublishControl,
		HostnameOnly:                opts.HostnameOnly,
		ScrollbackLines:             opts.ScrollbackLines,
		MaxReplayScreens:            opts.MaxReplayScreens,
		TLSDir:                      opts.TLSDir,
		Insecure:                    opts.Insecure,
		DisableDesktopNotifications: opts.DisableDesktopNotifications,
		DesktopNotifier:             opts.DesktopNotifier,
		Logger:                      opts.Logger,
		Trace:                       opts.Trace,
	})
	err := runner.Run(ctx)
	if opts.OnExit != nil {
		opts.OnExit(runner.SessionID(), startedAt, err)
	}
	return err
}
