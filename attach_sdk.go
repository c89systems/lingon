package lingon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"pkt.systems/lingon/internal/attach"
	"pkt.systems/lingon/internal/authstore"
	"pkt.systems/lingon/internal/desktopnotify"
	"pkt.systems/lingon/internal/headless"
	"pkt.systems/lingon/internal/relay"
	"pkt.systems/lingon/internal/sessionorder"
	"pkt.systems/lingon/internal/trace"
	"pkt.systems/pslog"
)

// AttachOptions configures the transport, initial session and terminal UI for Attach.
type AttachOptions struct {
	// Endpoint is the relay base URL, including any base path. Use
	// "local://headless" with HeadlessConfigDir. It is optional with UnixSocket.
	Endpoint string
	// SessionID selects the initial session. Leave it empty to use the first
	// available session in multi-session mode.
	SessionID string
	// UnixSocket connects directly to one local headless session.
	UnixSocket string
	// HeadlessConfigDir selects the config root containing local headless
	// sessions and enables multi-session attach over their Unix sockets.
	HeadlessConfigDir string
	// AccessToken authenticates an account connection.
	AccessToken string
	// ShareToken opens one shared session using the bare relay token.
	ShareToken string
	// RequestControl asks to take control on connect, subject to authorization.
	RequestControl bool
	// Cols and Rows request a local and remote viewport; zero dimensions use the
	// current local size. With Restore, geometry initializes the selected remote
	// session first, then ordinary per-session restoration takes over.
	Cols, Rows int
	// Restore matches the selected session's viewport on entry/tab switching.
	// Manual window resizing updates only that remote session.
	Restore bool
	// HostnameOnly shortens reconnect banners to show the hostname.
	HostnameOnly bool
	// Theme selects the TUI palette by name. See ThemeNames.
	Theme string
	// DisableDesktopNotifications suppresses desktop inactivity alerts.
	DisableDesktopNotifications bool
	// DesktopNotifier overrides best-effort desktop inactivity notifications.
	DesktopNotifier desktopnotify.Notifier
	// AuthFile supplies and refreshes credentials for account-based relay
	// attach. It is optional when an AccessToken is supplied.
	AuthFile string
	TLSDir   string
	Insecure bool
	Logger   pslog.Logger
	Trace    *trace.Writer
}

// Attach runs a client on the process's stdin and stdout until it exits.
// It uses HeadlessConfigDir, UnixSocket, or ShareToken in that order when set.
// Otherwise it connects to the relay with account credentials.
func Attach(ctx context.Context, opts AttachOptions) error {
	if opts.HeadlessConfigDir != "" {
		events, stopWatcher, err := headless.StartStateWatcher(ctx, opts.HeadlessConfigDir)
		if err != nil {
			return err
		}
		defer func() {
			_ = stopWatcher()
		}()
		client := &attach.MultiClient{
			Cols: opts.Cols, Rows: opts.Rows,
			Restore:                     opts.Restore,
			Endpoint:                    opts.Endpoint,
			SessionID:                   opts.SessionID,
			RequestControl:              opts.RequestControl,
			AllowOfflineToggle:          true,
			HostnameOnly:                opts.HostnameOnly,
			DisableDesktopNotifications: opts.DisableDesktopNotifications,
			Theme:                       opts.Theme,
			Logger:                      opts.Logger,
			Trace:                       opts.Trace,
			DesktopNotifier:             opts.DesktopNotifier,
			SessionSource:               headlessSessionSource(opts.HeadlessConfigDir),
			SocketResolver:              headlessSocketResolver(opts.HeadlessConfigDir),
			SessionEvents:               events,
		}
		return client.Run(ctx)
	}
	if opts.UnixSocket != "" {
		client := &attach.Client{
			Cols: opts.Cols, Rows: opts.Rows,
			Restore:                     opts.Restore,
			Endpoint:                    opts.Endpoint,
			SessionID:                   opts.SessionID,
			UnixSocket:                  opts.UnixSocket,
			RequestControl:              opts.RequestControl,
			AllowOfflineToggle:          true,
			HostnameOnly:                opts.HostnameOnly,
			DisableDesktopNotifications: opts.DisableDesktopNotifications,
			Theme:                       opts.Theme,
			Logger:                      opts.Logger,
			Trace:                       opts.Trace,
			DesktopNotifier:             opts.DesktopNotifier,
		}
		return client.Run(ctx)
	}
	if opts.ShareToken != "" {
		client := &attach.Client{
			Cols: opts.Cols, Rows: opts.Rows,
			Restore:                     opts.Restore,
			Endpoint:                    opts.Endpoint,
			SessionID:                   opts.SessionID,
			AccessToken:                 opts.AccessToken,
			ShareToken:                  opts.ShareToken,
			RequestControl:              opts.RequestControl,
			HostnameOnly:                opts.HostnameOnly,
			DisableDesktopNotifications: opts.DisableDesktopNotifications,
			Theme:                       opts.Theme,
			TLSDir:                      opts.TLSDir,
			Insecure:                    opts.Insecure,
			Logger:                      opts.Logger,
			Trace:                       opts.Trace,
			DesktopNotifier:             opts.DesktopNotifier,
		}
		return client.Run(ctx)
	}
	client := &attach.MultiClient{
		Cols: opts.Cols, Rows: opts.Rows,
		Restore:                     opts.Restore,
		Endpoint:                    opts.Endpoint,
		SessionID:                   opts.SessionID,
		AccessToken:                 opts.AccessToken,
		RequestControl:              opts.RequestControl,
		HostnameOnly:                opts.HostnameOnly,
		DisableDesktopNotifications: opts.DisableDesktopNotifications,
		Theme:                       opts.Theme,
		AuthFile:                    opts.AuthFile,
		TLSDir:                      opts.TLSDir,
		Insecure:                    opts.Insecure,
		Logger:                      opts.Logger,
		Trace:                       opts.Trace,
		DesktopNotifier:             opts.DesktopNotifier,
	}
	return client.Run(ctx)
}

// Session represents a relay session summary.
type Session = relay.Session

// ListSessions returns the account's active relay sessions, ordered by display
// name (or ID when unnamed), with IDs breaking ties. It uses the supplied
// access token without refreshing it.
func ListSessions(ctx context.Context, endpoint, accessToken string) ([]Session, error) {
	return ListSessionsWithTLSDir(ctx, endpoint, accessToken, "")
}

// ListSessionsWithTLSDir returns the sessions visible to an authenticated user using tlsDir.
func ListSessionsWithTLSDir(ctx context.Context, endpoint, accessToken, tlsDir string) ([]Session, error) {
	return ListSessionsWithTLSDirInsecure(ctx, endpoint, accessToken, tlsDir, false)
}

// ListSessionsWithTLSDirInsecure returns the sessions visible to an authenticated user using tlsDir and insecure mode.
func ListSessionsWithTLSDirInsecure(ctx context.Context, endpoint, accessToken, tlsDir string, insecure bool) ([]Session, error) {
	httpURL, err := normalizeHTTPURL(endpoint)
	if err != nil {
		return nil, err
	}
	url := httpURL + "/sessions"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	client, err := newHTTPClientWithTLSDir(tlsDir, insecure)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list sessions failed: %s", resp.Status)
	}
	var out []Session
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		return sessionorder.Less(out[i].Name, out[i].ID, out[j].Name, out[j].ID)
	})
	return out, nil
}

func normalizeHTTPURL(endpoint string) (string, error) {
	return authstore.NormalizeEndpoint(endpoint)
}
