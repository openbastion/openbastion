// Package terminalstream defines the bounded WebSocket wire contract shared by
// the API Gateway and the proxies that open a terminal: SSH (ADR-0201) and Kubernetes (ADR-0238).
package terminalstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
)

const (
	// BrowserSubprotocol is negotiated between the browser and API Gateway.
	BrowserSubprotocol = "openbastion.terminal.v1"
	// ProxySubprotocol is negotiated only between API Gateway and SSH Proxy.
	ProxySubprotocol = "openbastion.ssh-terminal.v1"
	// KubernetesProxySubprotocol is negotiated only between API Gateway and Kubernetes Proxy (ADR-0238).
	KubernetesProxySubprotocol = "openbastion.kubernetes-terminal.v1"

	// MaxFrameBytes bounds each binary PTY frame in either direction.
	MaxFrameBytes = 64 << 10
	// MaxControlBytes bounds a text control frame, independently of WebSocket limits.
	MaxControlBytes = 256

	MinColumns = 20
	MaxColumns = 300
	MinRows    = 5
	MaxRows    = 100

	DefaultMaxBytesPerSecond        int64 = 1 << 20
	MinMaxBytesPerSecond            int64 = 1 << 16
	MaxMaxBytesPerSecond            int64 = 10 << 30
	MaxConcurrentAttachesPerSession       = 4
	HandshakeTimeoutSeconds               = 5
	ProxyReadyTimeoutSeconds              = 5
	// KubernetesReadyTimeoutSeconds leaves the proxy the time of five requests to the cluster.
	KubernetesReadyTimeoutSeconds = 15

	// PodChoiceTimeoutSeconds is how long an operator has to choose a pod (ADR-0238 §8).
	PodChoiceTimeoutSeconds = 60
	// MaxPods bounds the pods offered, and the two others the messages that offer and choose them.
	MaxPods            = 100
	MaxPodOfferBytes   = 32 << 10
	MaxPodChoiceBytes  = 512
	maxPodNameBytes    = 253
	typeChoosePod      = "choose-pod"
	kubernetesProtocol = "kubernetes"
	terminalChannel    = "terminal"
)

// kubernetesEndCodes is every reason the Kubernetes Proxy gives for a terminal it ended (ADR-0238). The
// browser is told one of them, and nothing else the proxy, or a cluster, may have written.
var kubernetesEndCodes = map[string]bool{
	"pin_mismatch": true, "target_auth_failed": true, "target_refused": true, "cluster_unreachable": true, "site_unreachable": true,
	"cluster_answer": true, "cluster_forbidden": true, "token_too_broad": true, "pod_unavailable": true,
	"pod_replaced": true, "pod_not_chosen": true, "node_access": true, "shell_unavailable": true, "configuration": true,
	"too_many_connections": true, "proxy_stopping": true, "audit_unavailable": true, "recording_unavailable": true,
	"session_revoked": true, "session_expired": true, "session_unavailable": true,
}

// KnownKubernetesEnd says whether code is one of the reasons a browser may be told.
func KnownKubernetesEnd(code string) bool { return kubernetesEndCodes[code] }

var (
	ErrMalformedControl = errors.New("terminalstream: malformed control message")
	ErrUnsupportedFrame = errors.New("terminalstream: unsupported frame")
	ErrFrameTooLarge    = errors.New("terminalstream: frame too large")
	ErrOutOfBounds      = errors.New("terminalstream: value outside allowed bounds")
)

// Resize is the only client-to-server text control frame after attach.
type Resize struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// DecodeResize accepts exactly one bounded JSON object, with no unknown fields,
// duplicate/trailing JSON values, or out-of-range dimensions.
func DecodeResize(data []byte) (Resize, error) {
	var resize Resize
	if err := decodeStrict(data, MaxControlBytes, &resize); err != nil {
		return Resize{}, err
	}
	if resize.Type != "resize" {
		return Resize{}, ErrUnsupportedFrame
	}
	if resize.Cols < MinColumns || resize.Cols > MaxColumns || resize.Rows < MinRows || resize.Rows > MaxRows {
		return Resize{}, ErrOutOfBounds
	}
	return resize, nil
}

var podName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

// IsPodName says whether name can be that of a pod.
func IsPodName(name string) bool { return len(name) <= maxPodNameBytes && podName.MatchString(name) }

// PodOffer is the text frame that asks the operator in which pod of a selection to open the shell. It
// comes before any ready message, and nothing else does (ADR-0238 §8).
type PodOffer struct {
	Type     string   `json:"type"`
	Protocol string   `json:"protocol"`
	Channel  string   `json:"channel"`
	Pods     []string `json:"pods"`
	// Cut: the selection has more pods than these.
	Cut bool `json:"cut"`
}

// PodChoice is the answer to a PodOffer.
type PodChoice struct {
	Type string `json:"type"`
	Pod  string `json:"pod"`
}

// NewPodOffer offers pods.
func NewPodOffer(pods []string, cut bool) PodOffer {
	return PodOffer{Type: typeChoosePod, Protocol: kubernetesProtocol, Channel: terminalChannel, Pods: pods, Cut: cut}
}

// DecodePodOffer accepts 1 to MaxPods distinct names of pods, and nothing beside.
func DecodePodOffer(data []byte) (PodOffer, error) {
	var offer PodOffer
	if err := decodeStrict(data, MaxPodOfferBytes, &offer); err != nil {
		return PodOffer{}, err
	}
	if offer.Type != typeChoosePod || offer.Protocol != kubernetesProtocol || offer.Channel != terminalChannel {
		return PodOffer{}, ErrUnsupportedFrame
	}
	if len(offer.Pods) == 0 || len(offer.Pods) > MaxPods {
		return PodOffer{}, ErrOutOfBounds
	}
	seen := make(map[string]bool, len(offer.Pods))
	for _, name := range offer.Pods {
		if seen[name] || !IsPodName(name) {
			return PodOffer{}, ErrOutOfBounds
		}
		seen[name] = true
	}
	return offer, nil
}

// DecodePodChoice accepts the name of one pod. Whether it was offered is the proxy's to say.
func DecodePodChoice(data []byte) (PodChoice, error) {
	var choice PodChoice
	if err := decodeStrict(data, MaxPodChoiceBytes, &choice); err != nil {
		return PodChoice{}, err
	}
	if choice.Type != typeChoosePod {
		return PodChoice{}, ErrUnsupportedFrame
	}
	if !IsPodName(choice.Pod) {
		return PodChoice{}, ErrOutOfBounds
	}
	return choice, nil
}

// decodeStrict reads one JSON object of at most limit bytes, without unknown nor repeated keys.
func decodeStrict(data []byte, limit int, into any) error {
	if len(data) == 0 || len(data) > limit {
		return ErrFrameTooLarge
	}
	if err := rejectDuplicateKeys(data); err != nil {
		return ErrMalformedControl
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return ErrMalformedControl
	}
	return nil
}

// ValidateBinaryFrame enforces the maximum payload size for terminal input/output.
// A zero-length frame is rejected: it carries no PTY data and can be used to
// consume unbounded relay work without advancing the terminal stream.
func ValidateBinaryFrame(data []byte) error {
	if len(data) == 0 {
		return ErrUnsupportedFrame
	}
	if len(data) > MaxFrameBytes {
		return ErrFrameTooLarge
	}
	return nil
}

// rejectDuplicateKeys rejects repeated top-level JSON object keys. encoding/json
// otherwise silently keeps the last value, which is unsafe for protocol controls.
func rejectDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return ErrMalformedControl
	}
	seen := make(map[string]struct{}, 3)
	for dec.More() {
		tok, err = dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return ErrMalformedControl
		}
		if _, exists := seen[key]; exists {
			return ErrMalformedControl
		}
		seen[key] = struct{}{}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return ErrMalformedControl
		}
	}
	if _, err := dec.Token(); err != nil {
		return ErrMalformedControl
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return ErrMalformedControl
	}
	return nil
}

// ParseWebTerminalRate parses SSH_WEB_TERMINAL_MAX_BYTES_PER_SECOND. An absent
// value selects the bounded default; zero and malformed values are rejected.
func ParseWebTerminalRate(raw string) (int64, error) {
	return ParseRate("SSH_WEB_TERMINAL_MAX_BYTES_PER_SECOND", raw)
}

// ParseRate is ParseWebTerminalRate for the variable name of another proxy.
func ParseRate(name, raw string) (int64, error) {
	if raw == "" {
		return DefaultMaxBytesPerSecond, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < MinMaxBytesPerSecond || n > MaxMaxBytesPerSecond {
		return 0, fmt.Errorf("%s must be an integer from %d to %d bytes/s, got %q", name, MinMaxBytesPerSecond, MaxMaxBytesPerSecond, raw)
	}
	return n, nil
}
