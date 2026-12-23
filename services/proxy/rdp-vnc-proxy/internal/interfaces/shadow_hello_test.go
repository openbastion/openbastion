package interfaces

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/screenstream"
)

// duringUpgrade runs a function when the handler takes the connection over: after the observer
// subscribed to the hub, before the first message is written to it.
type duringUpgrade struct {
	http.ResponseWriter
	run func()
}

func (w duringUpgrade) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.run()
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// The key frame an observer asks for by arming can land while its WebSocket still opens. The Gateway
// closes a stream that does not start with a HELLO, so nothing published then may replace it.
func TestShadowScreenStartsWithHelloWhateverIsPublishedDuringTheUpgrade(t *testing.T) {
	now := time.Now().UTC()
	pixels := shadowTestPNG(t)
	for name, tc := range map[string]struct {
		during func(*HTTPServer)
		want   screenstream.MessageType
	}{
		"key frame": {func(s *HTTPServer) {
			s.shadowHub.Publish("s", screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: pixels})
		}, screenstream.TypeFrame},
		"revocation": {func(s *HTTPServer) { s.shadowHub.Revoke("s", "r") }, screenstream.TypeEnd},
	} {
		t.Run(name, func(t *testing.T) {
			s := testHTTPServer(readyGate{})
			s.allowedOrigins = []string{"example.test"}
			ticket := armShadowTest(t, s, "s", "r")
			routes := s.Routes()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				routes.ServeHTTP(duringUpgrade{w, func() { tc.during(s) }}, r)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/internal/v1/shadow-screen", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + ticket}, "Origin": []string{"https://example.test"}}, Subprotocols: []string{shadowSubprotocol}})
			if err != nil {
				t.Fatal(err)
			}
			defer client.CloseNow()
			for i, want := range []screenstream.MessageType{screenstream.TypeHello, tc.want} {
				_, data, err := client.Read(ctx)
				if err != nil {
					t.Fatalf("message %d: %v", i, err)
				}
				message, err := screenstream.Decode(data)
				if err != nil {
					t.Fatal(err)
				}
				if message.Type != want {
					t.Fatalf("message %d has type %d, want %d", i, message.Type, want)
				}
			}
		})
	}
}
