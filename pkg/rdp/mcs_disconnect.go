package rdp

// marshalMCSDisconnectProviderUltimatum builds the T.125 MCS Disconnect Provider
// Ultimatum used for a deliberate client-side disconnect. The PDU contains the
// choice and one PER-encoded reason octet; it has no padded payload.
// Only the two reasons required by MS-RDPBCGR are emitted: provider initiated
// (1) and user requested (3).
func marshalMCSDisconnectProviderUltimatum(reason byte) []byte {
	if reason != 1 && reason != 3 {
		return nil
	}
	return []byte{
		0x03, 0x00, 0x00, 0x09, // TPKT: 9 bytes
		0x02, 0xf0, 0x80, // X.224 Data TPDU
		0x20 | (reason >> 1), (reason & 1) << 7, // MCS DPUM choice and PER reason
	}
}
