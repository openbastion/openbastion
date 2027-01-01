package internal

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
)

// link posts to Host Telemetry, and to nothing else.
type link struct{ client *http.Client }

// reply is what came back. wait: how long the centre asks to be left alone.
type reply struct {
	status int
	wait   time.Duration
}

func newLink(c Config, identity tls.Certificate, protocol string) (link, error) {
	pool, err := authority(c)
	if err != nil {
		return link{}, err
	}
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: agentlink.AnswerTimeout}, Config: agentlink.Telemetry.ClientTLS(protocol, identity, pool, c.TrustDomain)}
	return link{&http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy: nil, // the environment of a host decides nothing here
			DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				ctx, cancel := context.WithTimeout(ctx, agentlink.AnswerTimeout)
				defer cancel()
				return dialer.DialContext(ctx, "tcp", c.Server)
			},
			MaxConnsPerHost: 1, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 20 * time.Second, DisableCompression: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("a redirection is not followed") },
	}}, nil
}

// post sends body, and reads the JSON of a 200 or a 409 into answer.
func (l link) post(ctx context.Context, path string, body []byte, answer any) (reply, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://host-telemetry"+path, bytes.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.client.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return reply{}, err
	}
	r := reply{status: resp.StatusCode}
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
		r.wait = time.Duration(min(seconds, 300)) * time.Second
	}
	if r.status == http.StatusOK || r.status == http.StatusConflict {
		if err := json.Unmarshal(data, answer); err != nil {
			return reply{}, errors.New("the answer is not one of Host Telemetry")
		}
	}
	return r, nil
}
