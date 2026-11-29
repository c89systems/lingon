package lingon

import (
	"context"

	"pkt.systems/lingon/internal/relayhost"
	"pkt.systems/pslog"
)

// HostOptions configures a relay-published shell with its own PTY.
type HostOptions struct {
	// Endpoint is the required relay base URL, including any base path.
	Endpoint string
	// Token is the required relay access token.
	Token string
	// SessionID is the required relay session ID.
	SessionID string
	// Cols and Rows set the initial PTY size. Nonpositive values use 80 and
	// 24 respectively.
	Cols int
	Rows int
	// ScrollbackLines caps retained history rows. Zero disables retention.
	ScrollbackLines int
	TLSDir          string
	Insecure        bool
	Logger          pslog.Logger
}

// Host starts the shell named by SHELL, or /bin/sh if unset, on a dedicated
// PTY and publishes it to the relay. Host runs without a local terminal UI.
// It blocks while the host is running and tears down the PTY on return.
func Host(ctx context.Context, opts HostOptions) error {
	return (&relayhost.Host{
		Endpoint:        opts.Endpoint,
		Token:           opts.Token,
		SessionID:       opts.SessionID,
		Cols:            opts.Cols,
		Rows:            opts.Rows,
		ScrollbackLines: opts.ScrollbackLines,
		TLSDir:          opts.TLSDir,
		Insecure:        opts.Insecure,
		Logger:          opts.Logger,
	}).Run(ctx)
}
