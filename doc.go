// Package lingon provides the Lingon terminal relay and Go SDK.
//
// # Relay and terminal clients
//
// [Serve] runs the HTTPS and WebSocket relay and serves its Web UI. Start with
// [DefaultConfig] or [ConfigForDir] for programmatic configuration. Use
// [NewLoader] to read a config file and resolve its relative paths.
//
//   - [Interactive] runs a local terminal UI with optional relay publishing.
//   - [Attach] opens a terminal UI for relay sessions, a shared session or local
//     detached sessions.
//   - [Host] publishes a shell on a dedicated PTY without a local UI.
//   - [SendInput] sends scripted terminal input and discards terminal output.
//
// Interactive and Attach use the process's stdin and stdout as a terminal
// for the duration of the call. Host and SendInput work without a caller TUI.
//
// To run a relay with local defaults:
//
//	cfg := lingon.DefaultConfig()
//	cfg.Server.Listen = "127.0.0.1:12843"
//	return lingon.Serve(ctx, lingon.ServeOptions{Config: cfg})
//
// # Authentication
//
// Use [Login] with the relay base URL, including any path prefix. Login returns
// credentials for that endpoint. Persist them with [SaveAuth] if the program
// should reuse them later:
//
//	state, err := lingon.Login(ctx, lingon.LoginOptions{
//	    Endpoint: endpoint,
//	    Username: username,
//	    Password: password,
//	    TOTP:     code,
//	})
//	if err != nil {
//	    return err
//	}
//	if err := lingon.SaveAuth(authFile, state); err != nil {
//	    return err
//	}
//
// One auth file can hold credentials for several endpoints. Use
// [EnsureAccessToken] to load and, when needed, refresh credentials before
// passing an access token to a relay operation. Account-based Attach can do
// this itself when given AuthFile:
//
//	return lingon.Attach(ctx, lingon.AttachOptions{
//	    Endpoint:       endpoint,
//	    AuthFile:       authFile,
//	    SessionID:      "build-shell",
//	    RequestControl: true,
//	})
//
// To share a session, call [ShareCreate] with the owning account's access
// token. The recipient can pass the returned token as ShareToken and supply
// the relay's base URL separately. [ShareScopeView] grants viewing only, and
// [ShareScopeControl] also allows the recipient to request input control.
//
// # TLS trust
//
// Client options with TLSDir add ca.pem from that directory, if present, to
// system trust. An empty TLSDir uses [DefaultTLSDir]. Setting Insecure skips
// TLS certificate and hostname verification. Use [TLSExportCA] to distribute
// the public certificate for a relay using a Lingon-generated CA.
package lingon
