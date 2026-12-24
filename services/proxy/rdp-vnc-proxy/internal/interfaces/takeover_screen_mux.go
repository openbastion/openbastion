package interfaces

import (
	"context"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

type screenInputRead struct {
	data []byte
	err  error
}

// takeoverScreenMux preserves the requester's live screen while multiplexing a second, ticketed
// administrator input channel. Frames are first durably acknowledged by proxycore, then fanned
// out to the administrator. The mux never opens a target connection.
type takeoverScreenMux struct {
	primary     proxycore.ScreenSink
	requester   proxycore.ScreenInputSource
	hub         *infrastructure.TakeoverInputHub
	sessionID   string
	requesterID string
}

func (m *takeoverScreenMux) Send(ctx context.Context, message screenstream.Message) error {
	if err := m.primary.Send(ctx, message); err != nil {
		return err
	}
	adminMessage := message
	if message.Type == screenstream.TypeHello {
		// The administrator channel is keyboard/pointer only. Do not advertise capabilities
		// that the proxy will reject (clipboard, paste, resize) to the browser screen client.
		adminMessage.PasteKey = nil
		adminMessage.ClipboardToTarget = false
		adminMessage.ClipboardFromTarget = false
		adminMessage.Resizable = false
		if deadline, ok := m.hub.LeaseDeadline(m.sessionID); ok {
			adminMessage.ExpiresAt = deadline
		}
	}
	fanoutCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	_ = m.hub.PublishFrame(fanoutCtx, m.sessionID, adminMessage)
	return nil
}

func (m *takeoverScreenMux) ReceiveInput(ctx context.Context) ([]byte, error) {
	input, err := m.ReceiveAttributedInput(ctx)
	return input.Data, err
}

func (m *takeoverScreenMux) ReceiveAttributedInput(ctx context.Context) (proxycore.ScreenInput, error) {
	requesterInputs := make(chan screenInputRead, 1)
	go func() {
		for {
			data, err := m.requester.ReceiveInput(ctx)
			select {
			case requesterInputs <- screenInputRead{data: data, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	adminInputs := m.hub.AdminInputs(m.sessionID)
	for {
		select {
		case <-ctx.Done():
			return proxycore.ScreenInput{}, ctx.Err()
		case input, ok := <-adminInputs:
			if !ok {
				adminInputs = nil
				continue
			}
			return input, nil
		case result := <-requesterInputs:
			if result.err != nil {
				return proxycore.ScreenInput{}, result.err
			}
			active, mode, requestID := m.hub.State(m.sessionID)
			if active && mode == "exclusive" {
				continue
			}
			input := proxycore.ScreenInput{Data: result.data, ActorKind: "requester", ActorUserID: m.requesterID}
			if active {
				input.TakeoverRequestID, input.TakeoverMode = requestID, mode
			}
			return input, nil
		}
	}
}

func (m *takeoverScreenMux) SetKeyFrameRequester(requester func()) {
	m.hub.SetKeyFrameRequester(m.sessionID, requester)
}
