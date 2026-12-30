package pgwire

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// FuzzClient gives the bytes of somebody who has shown nothing yet to what reads them.
func FuzzClient(f *testing.F) {
	packet := func(code uint32, body string) []byte {
		return append(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(len(body)+8)), code), body...)
	}
	f.Add(packet(SSLRequestCode, ""))
	f.Add(packet(CancelRequestCode, "12345678"))
	f.Add(packet(ProtocolVersion3, "user\x00app\x00database\x00shop\x00DateStyle\x00ISO\x00\x00"))
	f.Add([]byte("p\x00\x00\x00\x0bticket\x00"))
	f.Add([]byte{0x7f, 0xff, 0xff, 0xff, 0, 3, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if packet, err := ReadStartupPacket(bytes.NewReader(data)); err == nil && packet.Kind == Startup {
			if request, err := ReadStartupRequest(packet.Parameters); err == nil {
				if request.User == "" || packet.Parameters["options"] != "" || packet.Parameters["replication"] != "" {
					t.Fatalf("%q was taken as %+v", packet.Parameters, request)
				}
			}
		}
		if message, err := ReadFrontendMessageWithin(bytes.NewReader(data), 64); err == nil {
			if len(message.Payload) > 64 {
				t.Fatalf("a message of %d bytes was kept", len(message.Payload))
			}
			_, _ = ParsePasswordMessage(message)
		}
	})
}
