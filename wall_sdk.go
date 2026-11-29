package lingon

import (
	"context"

	"pkt.systems/lingon/internal/relayclient"
)

// WallOptions contains inputs for sending a wall message.
type WallOptions struct {
	Endpoint    string
	AccessToken string
	// Message is the text to broadcast. The relay strips terminal escapes and
	// normalizes whitespace.
	Message  string
	TLSDir   string
	Insecure bool
}

// WallResponse reports relay dispatch status and the number of live sessions
// reached by the broadcast. A successful result may have zero live sessions.
type WallResponse = relayclient.WallResponse

// WallInactivityOptions selects a session and its desired inactivity setting.
type WallInactivityOptions struct {
	Endpoint    string
	AccessToken string
	SessionID   string
	// Enabled explicitly arms or disarms inactivity monitoring.
	Enabled  bool
	TLSDir   string
	Insecure bool
}

// WallInactivityResponse reports the resulting setting and, when enabled, the
// configured inactivity duration.
type WallInactivityResponse = relayclient.WallInactivityResponse

// Wall records a wall event for the authenticated user's backlog and
// broadcasts it to the user's active sessions.
func Wall(ctx context.Context, opts WallOptions) (WallResponse, error) {
	return relayclient.SendWall(ctx, opts.Endpoint, opts.AccessToken, opts.Message, opts.TLSDir, opts.Insecure)
}

// WallInactivity sets inactivity wall monitoring for one owned session.
func WallInactivity(ctx context.Context, opts WallInactivityOptions) (WallInactivityResponse, error) {
	return relayclient.SetWallInactivity(
		ctx,
		opts.Endpoint,
		opts.AccessToken,
		opts.SessionID,
		opts.Enabled,
		opts.TLSDir,
		opts.Insecure,
	)
}
