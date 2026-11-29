package ptytest

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"pkt.systems/lingon/internal/protocolpb"
	"pkt.systems/lingon/internal/relaywire"
)

// WaitForRelaySessions waits for a relay session list matching ready. Use it
// before starting viewers that require published sessions at startup.
func (h *Harness) WaitForRelaySessions(ready func([]*protocolpb.SessionInfo) bool) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.t.Context(), 8*time.Second)
	defer cancel()
	client := h.server.Client()
	if h.proxy != nil {
		client = h.proxy.Client()
	}
	header := make(http.Header)
	header.Set("Authorization", "Bearer "+h.AccessToken())
	conn, _, err := websocket.Dial(ctx, h.Endpoint()+"/ws/client", &websocket.DialOptions{
		HTTPClient: client,
		HTTPHeader: header,
	})
	if err != nil {
		h.t.Fatalf("connect relay session list: %v", err)
	}
	defer conn.CloseNow()
	hello := &protocolpb.Frame{Payload: &protocolpb.Frame_Hello{Hello: &protocolpb.Hello{}}}
	if err := relaywire.WriteFrame(ctx, conn, hello); err != nil {
		h.t.Fatalf("subscribe to relay session list: %v", err)
	}
	for {
		frame, err := relaywire.ReadFrame(ctx, conn)
		if err != nil {
			h.t.Fatalf("wait for relay sessions: %v", err)
		}
		if list := frame.GetSessions(); list != nil && ready(list.GetSessions()) {
			return
		}
	}
}
