package rdp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxMCSConnectData = 1024
	maxRDPDesktopArea = uint64(16_777_216)

	mcsConnectInitialTag  = byte(0x65) // [APPLICATION 101]
	mcsConnectResponseTag = byte(0x66) // [APPLICATION 102]

	gccClientCoreType     = uint16(0xc001)
	gccClientSecurityType = uint16(0xc002)
	gccClientClusterType  = uint16(0xc004)
	gccServerCoreType     = uint16(0x0c01)
	gccServerSecurityType = uint16(0x0c02)
	gccServerNetworkType  = uint16(0x0c03)

	// Relative mouse capability is ignored by servers below 8.1.1 (MS-RDPBCGR 2.2.7.1.6).
	rdpClientVersion    = uint32(0x00080011)
	rdpClientBuild      = uint32(1)
	rdpColor8BPP        = uint16(0xca01)
	rdpColor16BPP       = uint16(0xca03) // RNS_UD_COLOR_16BPP_565
	rdpColor24BPP       = uint16(0xca04)
	rdpHighColor16BPP   = uint16(0x0010)
	rdpHighColor24BPP   = uint16(0x0018)
	rdpSupported24BPP   = uint16(0x0001)
	rdpSupported16BPP   = uint16(0x0002)
	rdpSupported15BPP   = uint16(0x0004)
	rdpSupported32BPP   = uint16(0x0008)
	rdpEncryption128Bit = uint32(0x00000002)
	// Every depth, as FreeRDP and Windows clients advertise: Windows Server 2022 closes the
	// connection, 1 ms after the Connect-Initial and without an answer, when only 24 and 32 bpp are
	// offered with these early capabilities (ADR-0071, CI run #26, pkg/rdp/mcs_windows_bisect_test.go).
	// The session stays 32 bpp: WANT_32BPP is requested, and a Demand Active or a bitmap at any
	// other depth is refused (mcs_capabilities.go, mcs_bitmap.go).
	rdpSupportedColorDepths     = rdpSupported24BPP | rdpSupported16BPP | rdpSupported15BPP | rdpSupported32BPP
	rdpClientErrInfo            = uint16(0x0001)
	rdpClusterRedirectSupported = uint32(0x00000001)
	rdpClusterRedirectVersion4  = uint32(0x0000000c)
	rdpClientWant32BPP          = uint16(0x0002)
	rdpSASDel                   = uint16(0xaa03)
	rdpKeyboardEnhanced         = uint32(4)
	rdpKeyboardFunctionKeys     = uint32(12)
	mcsGlobalChannelID          = uint16(1003)

	// rdpClientSupportGraphics is RNS_UD_CS_SUPPORT_DYNVC_GFX_PROTOCOL (MS-RDPBCGR 2.2.1.3.2).
	rdpClientSupportGraphics = uint16(0x0100)
)

// ErrMCSConnection reports a malformed or unsupported MCS/GCC connection exchange.
var ErrMCSConnection = errors.New("rdp: malformed or unsupported MCS/GCC connection exchange")

// ErrSessionEnded says the target ended the session the way the protocol ends one (ADR-0071 §3,
// "Fin"): an MCS Disconnect Provider Ultimatum. It is an end, not a failure: the operator is told
// the session ended. A connection that only closes is not one: crypto/tls gives io.EOF for a
// close_notify and for a dead target alike, and a dead target is not a session that ended.
var ErrSessionEnded = errors.New("rdp: the target ended the session")

// MCSClientSettings describes the deliberately small client settings profile
// advertised after CredSSP. HYBRID uses TLS/CredSSP, not Standard RDP Security.
// No virtual channel is requested unless DynamicChannels is on.
type MCSClientSettings struct {
	DesktopWidth  uint16
	DesktopHeight uint16
	ClientName    string
	Timeout       time.Duration
	// PointerShapes announces a cache of 25 pointer shapes and has ReadBitmapUpdate return the
	// pointer updates, decoded and bounded, rather than ignore them (ADR-0091). Off, the pointer is
	// ignored as before and no cache is announced.
	PointerShapes bool
	// DynamicChannels announces the one static channel of the closed list, drdynvc, and joins it
	// (ADR-0095). Off, no channel is announced and the connection is as it was, to the byte.
	DynamicChannels bool
	// DesktopResize sets desktopResizeFlag in the bitmap capabilities: the client follows a new
	// desktop size by a Deactivation-Reactivation Sequence, which is how Windows applies a display
	// control layout without the graphics pipeline (ADR-0095; MS-RDPBCGR 2.2.7.1.2). Off, the flag
	// stays 0, as before.
	DesktopResize bool
	// ClipboardChannel announces the static channel of the clipboard, cliprdr, and joins it
	// (ADR-0096): text only, in each direction its session allows. Off, it is not announced.
	ClipboardChannel bool
	// GraphicsPipeline sets RNS_UD_CS_SUPPORT_DYNVC_GFX_PROTOCOL in the early capabilities: the
	// target may then open the graphics pipeline (MS-RDPEGFX) on drdynvc, and stops sending bitmap
	// updates once it does (ADR-0101). It needs DynamicChannels. Off, the flag stays 0, as before.
	GraphicsPipeline bool
	// ColorDepth is the depth the client asks for (ADR-0132): 0 or 32, 24 bpp in highColorDepth
	// and RNS_UD_CS_WANT_32BPP_SESSION, as before; 16, 16 bpp (5-6-5) in postBeta2ColorDepth and
	// highColorDepth, without WANT_32BPP, as FreeRDP asks for /bpp:16. Only a request: the target's
	// policy may lower it (ADR-0086), and the graphics pipeline draws at 32 bpp whatever it is. Any
	// other value is refused, nothing sent.
	ColorDepth uint16
	// Licenses keeps the licenses a Remote Desktop Session Host issues, and LicenseScope names the
	// target they are kept for (ADR-0099, option B): the license is presented again at the next
	// connection with the same scope. Nil, a host that issues one gets it accepted and forgotten.
	Licenses     *LicenseCache
	LicenseScope string

	// keyboardLayout replaces CS_CORE keyboardLayout, 0 otherwise. Unexported: only this package's
	// tests set it (ADR-0071 isolation, CI run #41: in a session Windows opened, a click reaches
	// Notepad and the keys do not).
	keyboardLayout uint32
}

// MCSConnectResponse contains the only server settings accepted by this stage.
// Channel connection (Erect Domain, Attach User and Channel Join) follows via ConnectMCSChannels.
type MCSConnectResponse struct {
	ServerVersion uint32
	IOChannelID   uint16
	// StaticChannelIDs are the IDs of the announced static channels, in the order announced.
	StaticChannelIDs []uint16
}

// MarshalMCSConnectInitial builds the TPKT/X.224/MCS Connect-Initial PDU with
// a GCC Conference-Create-Request. It advertises 32 bpp, HYBRID, and no channels.
func MarshalMCSConnectInitial(settings MCSClientSettings) ([]byte, error) {
	if settings.Timeout < 0 || settings.DesktopWidth == 0 || settings.DesktopHeight == 0 ||
		uint64(settings.DesktopWidth)*uint64(settings.DesktopHeight) > maxRDPDesktopArea ||
		!validRDPClientName(settings.ClientName) || (settings.GraphicsPipeline && !settings.DynamicChannels) {
		return nil, ErrMCSConnection
	}

	clientData, err := marshalClientDataBlocks(settings)
	if err != nil {
		return nil, err
	}
	gccData, err := marshalGCCConferenceCreateRequest(clientData)
	clear(clientData)
	if err != nil {
		return nil, err
	}
	if len(gccData) > maxMCSConnectData {
		clear(gccData)
		return nil, ErrMCSConnection
	}
	mcsData, err := marshalMCSConnectInitial(gccData)
	clear(gccData)
	if err != nil {
		return nil, err
	}
	packetLength := 4 + 3 + len(mcsData)
	if packetLength > maxTPKTPacket || packetLength > 0xffff {
		clear(mcsData)
		return nil, ErrMCSConnection
	}
	packet := make([]byte, packetLength)
	packet[0], packet[1] = 3, 0
	binary.BigEndian.PutUint16(packet[2:4], uint16(packetLength))
	copy(packet[4:7], []byte{2, 0xf0, 0x80}) // X.224 Class 0 Data TPDU
	copy(packet[7:], mcsData)
	clear(mcsData)
	return packet, nil
}

// ParseMCSConnectResponse validates a complete server Connect-Response and the
// strict HYBRID/no-virtual-channel settings profile requested by this client.
func ParseMCSConnectResponse(packet []byte) (MCSConnectResponse, error) {
	return parseMCSConnectResponse(packet, 0)
}

// parseMCSConnectResponse is ParseMCSConnectResponse for a client that announced the given number
// of static channels: SC_NET must give each its own ID (ADR-0095 §1).
func parseMCSConnectResponse(packet []byte, announcedChannels int) (MCSConnectResponse, error) {
	var response MCSConnectResponse
	if len(packet) < 7+2 || len(packet) > maxTPKTPacket || packet[0] != 3 || packet[1] != 0 ||
		int(binary.BigEndian.Uint16(packet[2:4])) != len(packet) {
		return response, fmt.Errorf("%w: MCS Connect-Response TPKT header", ErrMCSConnection)
	}
	if !equalBytes(packet[4:7], []byte{2, 0xf0, 0x80}) {
		return response, fmt.Errorf("%w: MCS Connect-Response X.224 data TPDU", ErrMCSConnection)
	}
	mcs := packet[7:]
	outer, rest, err := readMCSBER(mcs, []byte{0x7f, mcsConnectResponseTag})
	if err != nil || len(rest) != 0 {
		return response, fmt.Errorf("%w: MCS Connect-Response BER envelope", ErrMCSConnection)
	}
	body := outer
	result, body, err := readMCSBER(body, []byte{0x0a}) // ENUMERATED
	if err != nil || len(result) != 1 || result[0] != 0 {
		return response, fmt.Errorf("%w: MCS Connect-Response result", ErrMCSConnection)
	}
	calledConnectID, body, err := readMCSBER(body, []byte{0x02})
	if err != nil || !validBERInteger(calledConnectID) {
		return response, fmt.Errorf("%w: MCS Connect-Response calledConnectId", ErrMCSConnection)
	}
	domainParameters, body, err := readMCSBER(body, []byte{0x30})
	if err != nil || !validMCSBERDomainParameters(domainParameters) {
		return response, fmt.Errorf("%w: MCS Connect-Response domainParameters", ErrMCSConnection)
	}
	userData, body, err := readMCSBER(body, []byte{0x04})
	if err != nil || len(body) != 0 || len(userData) == 0 || len(userData) > maxMCSConnectData {
		return response, fmt.Errorf("%w: MCS Connect-Response userData", ErrMCSConnection)
	}
	response, err = parseGCCConferenceCreateResponse(userData, announcedChannels)
	if err != nil {
		return MCSConnectResponse{}, fmt.Errorf("%w: GCC ConferenceCreate-Response: %v", ErrMCSConnection, err)
	}
	return response, nil
}

func validRDPClientName(name string) bool {
	if name == "" || !utf8.ValidString(name) {
		return false
	}
	runes := []rune(name)
	units := utf16.Encode(runes)
	if len(units) == 0 || len(units) > 15 {
		return false
	}
	for _, r := range runes {
		if r == 0 || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func marshalClientDataBlocks(settings MCSClientSettings) ([]byte, error) {
	core := make([]byte, 212) // CS_CORE through serverSelectedProtocol; omit optional DPI fields.
	offset := 0
	put32 := func(v uint32) { binary.LittleEndian.PutUint32(core[offset:offset+4], v); offset += 4 }
	put16 := func(v uint16) { binary.LittleEndian.PutUint16(core[offset:offset+2], v); offset += 2 }
	put32(rdpClientVersion)
	put16(settings.DesktopWidth)
	put16(settings.DesktopHeight)
	put16(rdpColor8BPP) // Ignored when postBeta2ColorDepth is present.
	put16(rdpSASDel)
	put32(settings.keyboardLayout) // 0: let the server select the account's default keyboard layout.
	put32(rdpClientBuild)
	name := utf16.Encode([]rune(settings.ClientName))
	for _, unit := range name {
		put16(unit)
	}
	put16(0) // clientName terminator
	offset += (16 - len(name) - 1) * 2
	put32(rdpKeyboardEnhanced)
	put32(0) // keyboardSubType
	put32(rdpKeyboardFunctionKeys)
	offset += 64 // imeFileName, unused
	postBeta2, highColor, early := rdpColor24BPP, rdpHighColor24BPP, rdpClientErrInfo|rdpClientWant32BPP
	switch settings.ColorDepth {
	case 0, 32:
	case 16:
		postBeta2, highColor, early = rdpColor16BPP, rdpHighColor16BPP, rdpClientErrInfo
	default:
		clear(core)
		return nil, ErrMCSConnection
	}
	put16(postBeta2)
	put16(1) // clientProductId
	put32(0) // serialNumber
	put16(highColor)
	put16(rdpSupportedColorDepths)
	if settings.GraphicsPipeline {
		early |= rdpClientSupportGraphics
	}
	put16(early)
	productID := utf16.Encode([]rune("OpenBastion"))
	for _, unit := range productID {
		put16(unit)
	}
	offset += (32 - len(productID)) * 2 // clientDigProductId, fixed 64 bytes.
	core[offset] = 0                    // connectionType (not marked valid)
	offset++
	core[offset] = 0 // pad1octet
	offset++
	put32(protocolHybrid) // serverSelectedProtocol
	if offset != len(core) {
		clear(core)
		return nil, ErrMCSConnection
	}

	blocks := make([]byte, 0, 228)
	blocks = appendGCCBlock(blocks, gccClientCoreType, core)
	clear(core)
	// Match FreeRDP's baseline GCC block sequence. CS_CLUSTER is emitted even
	// when no redirection or redirected session is requested.
	cluster := make([]byte, 8) // flags=REDIRECTION_SUPPORTED | REDIRECTION_VERSION4
	binary.LittleEndian.PutUint32(cluster[:4], rdpClusterRedirectSupported|rdpClusterRedirectVersion4)
	blocks = appendGCCBlock(blocks, gccClientClusterType, cluster)
	clear(cluster)
	// TS_UD_CS_SEC advertises a valid Standard RDP Security capability as
	// required by MS-RDPBCGR. The negotiated protocol remains HYBRID (TLS +
	// CredSSP); this legacy capability is not used to protect this session.
	security := make([]byte, 8)
	binary.LittleEndian.PutUint32(security[:4], rdpEncryption128Bit)
	blocks = appendGCCBlock(blocks, gccClientSecurityType, security)
	clear(security)
	if names := rdpStaticChannelNames(settings); len(names) > 0 {
		network, err := marshalClientNetworkData(names)
		if err != nil {
			clear(blocks)
			return nil, err
		}
		blocks = appendGCCBlock(blocks, gccClientNetworkType, network)
	}
	if len(blocks) > maxMCSConnectData {
		clear(blocks)
		return nil, ErrMCSConnection
	}
	return blocks, nil
}

func appendGCCBlock(dst []byte, blockType uint16, payload []byte) []byte {
	length := len(payload) + 4
	dst = append(dst, byte(blockType), byte(blockType>>8), byte(length), byte(length>>8))
	return append(dst, payload...)
}

func marshalGCCConferenceCreateRequest(clientData []byte) ([]byte, error) {
	if len(clientData) == 0 || len(clientData) > maxMCSConnectData {
		return nil, ErrMCSConnection
	}
	connectPDU := make([]byte, 0, 14+len(clientData))
	connectPDU = append(connectPDU, 0x00, 0x08, 0x00, 0x10, 0x00, 0x01, 0xc0, 0x00, 'D', 'u', 'c', 'a')
	connectPDU = appendPERLength(connectPDU, len(clientData))
	connectPDU = append(connectPDU, clientData...)
	if len(connectPDU) != 14+len(clientData) {
		clear(connectPDU)
		return nil, ErrMCSConnection
	}
	gcc := []byte{0x00, 0x05, 0x00, 0x14, 0x7c, 0x00, 0x01}
	gcc = appendPERLength(gcc, len(connectPDU))
	gcc = append(gcc, connectPDU...)
	clear(connectPDU)
	return gcc, nil
}

func marshalMCSConnectInitial(gccData []byte) ([]byte, error) {
	if len(gccData) == 0 || len(gccData) > maxMCSConnectData {
		return nil, ErrMCSConnection
	}
	var body []byte
	body = appendBER(body, 0x04, []byte{1})    // callingDomainSelector
	body = appendBER(body, 0x04, []byte{1})    // calledDomainSelector
	body = appendBER(body, 0x01, []byte{0xff}) // upwardFlag TRUE
	body = appendBER(body, 0x30, marshalMCSDomainParameters([]uint32{34, 2, 0, 1, 0, 1, 65535, 2}))
	body = appendBER(body, 0x30, marshalMCSDomainParameters([]uint32{1, 1, 1, 1, 0, 1, 1056, 2}))
	body = appendBER(body, 0x30, marshalMCSDomainParameters([]uint32{65535, 64535, 65535, 1, 0, 1, 65535, 2}))
	body = appendBER(body, 0x04, gccData)
	return appendBERHighTag(nil, []byte{0x7f, mcsConnectInitialTag}, body), nil
}

func marshalMCSDomainParameters(values []uint32) []byte {
	var encoded []byte
	for _, value := range values {
		encoded = appendBERInteger(encoded, value)
	}
	return encoded
}

func appendBER(dst []byte, tag byte, value []byte) []byte {
	dst = append(dst, tag)
	dst = appendBERLength(dst, len(value))
	return append(dst, value...)
}

func appendBERHighTag(dst, tag, value []byte) []byte {
	dst = append(dst, tag...)
	dst = appendBERLength(dst, len(value))
	return append(dst, value...)
}

func appendBERLength(dst []byte, length int) []byte {
	switch {
	case length < 0x80:
		return append(dst, byte(length))
	case length <= 0xff:
		return append(dst, 0x81, byte(length))
	case length <= 0xffff:
		return append(dst, 0x82, byte(length>>8), byte(length))
	default:
		return append(dst, 0x83, byte(length>>16), byte(length>>8), byte(length))
	}
}

func appendBERInteger(dst []byte, value uint32) []byte {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	start := 0
	for start < 3 && encoded[start] == 0 && encoded[start+1]&0x80 == 0 {
		start++
	}
	if encoded[start]&0x80 != 0 {
		return appendBER(dst, 0x02, append([]byte{0}, encoded[start:]...))
	}
	return appendBER(dst, 0x02, encoded[start:])
}

func readMCSBER(data, expectedTag []byte) ([]byte, []byte, error) {
	if len(expectedTag) == 0 || len(data) < len(expectedTag)+1 || !equalBytes(data[:len(expectedTag)], expectedTag) {
		return nil, nil, ErrMCSConnection
	}
	header := len(expectedTag)
	first := data[header]
	header++
	length := int(first)
	if first == 0x80 {
		return nil, nil, ErrMCSConnection
	}
	if first&0x80 != 0 {
		count := int(first & 0x7f)
		if count == 0 || count > 3 || len(data) < header+count || data[header] == 0 {
			return nil, nil, ErrMCSConnection
		}
		length = 0
		for _, b := range data[header : header+count] {
			length = length<<8 | int(b)
		}
		if length < 128 || count > 1 && length < 256 || count > 2 && length < 65536 {
			return nil, nil, ErrMCSConnection
		}
		header += count
	}
	if length > maxTPKTPacket || header+length > len(data) {
		return nil, nil, ErrMCSConnection
	}
	return data[header : header+length], data[header+length:], nil
}

func validBERInteger(value []byte) bool {
	if len(value) == 0 || len(value) > 5 {
		return false
	}
	if len(value) > 1 && value[0] == 0 && value[1]&0x80 == 0 {
		return false
	}
	if len(value) > 1 && value[0] == 0xff && value[1]&0x80 != 0 {
		return false
	}
	return true
}

func validMCSBERDomainParameters(value []byte) bool {
	// MS-RDPBCGR specifies that the client ignores the DomainParameters values.
	// Validate the eight BER INTEGER encodings and sequence boundary only.
	for i := 0; i < 8; i++ {
		integer, rest, err := readMCSBER(value, []byte{0x02})
		if err != nil || !validBERInteger(integer) {
			return false
		}
		value = rest
	}
	return len(value) == 0
}

func appendPERLength(dst []byte, length int) []byte {
	if length < 0x80 {
		return append(dst, byte(length))
	}
	if length <= 0x3fff {
		return append(dst, byte(0x80|(length>>8)), byte(length))
	}
	return dst
}

func readPERLength(data []byte) (int, []byte, error) {
	if len(data) == 0 {
		return 0, nil, ErrMCSConnection
	}
	first := data[0]
	if first&0x80 == 0 {
		return int(first), data[1:], nil
	}
	if first&0xc0 != 0x80 || len(data) < 2 {
		return 0, nil, ErrMCSConnection
	}
	// A real server uses this form for small lengths too (FreeRDP: 80 14): PER is not DER here.
	return int(first&0x3f)<<8 | int(data[1]), data[2:], nil
}

func parseGCCConferenceCreateResponse(data []byte, announcedChannels int) (MCSConnectResponse, error) {
	var response MCSConnectResponse
	if len(data) < 16 || len(data) > maxMCSConnectData || !equalBytes(data[:7], []byte{0x00, 0x05, 0x00, 0x14, 0x7c, 0x00, 0x01}) {
		return response, fmt.Errorf("%w: GCC ConferenceCreate-Response header", ErrMCSConnection)
	}
	_, rest, err := readPERLength(data[7:])
	if err != nil || len(rest) < 1 || rest[0] != 0x14 {
		return response, fmt.Errorf("%w: GCC ConferenceCreate-Response PER length or choice", ErrMCSConnection)
	}
	rest = rest[1:]
	if len(rest) < 12 {
		return response, fmt.Errorf("%w: GCC ConferenceCreate-Response conference parameters", ErrMCSConnection)
	}
	// nodeID (2), tag length and tag (2), result (1) and number of sets (1) are ignored by the RDP
	// client (MS-RDPBCGR 4.1.4: 14 76 0a 01 01 00 01 c0 00 "McDn"). Only the conference choice and
	// the mandatory H.221 key matter.
	rest = rest[6:]
	if rest[0] != 0xc0 || rest[1] != 0 || !equalBytes(rest[2:6], []byte("McDn")) {
		return response, fmt.Errorf("%w: GCC ConferenceCreate-Response H.221 key", ErrMCSConnection)
	}
	rest = rest[6:]
	userDataLength, rest, err := readPERLength(rest)
	if err != nil || userDataLength == 0 || userDataLength > maxMCSConnectData || len(rest) != userDataLength {
		return response, fmt.Errorf("%w: GCC ConferenceCreate-Response server data length", ErrMCSConnection)
	}
	response, err = parseServerDataBlocks(rest, announcedChannels)
	if err != nil {
		return MCSConnectResponse{}, fmt.Errorf("%w: GCC server data blocks: %v", ErrMCSConnection, err)
	}
	return response, nil
}

func parseServerDataBlocks(data []byte, announcedChannels int) (MCSConnectResponse, error) {
	var response MCSConnectResponse
	seen := map[uint16]bool{}
	for len(data) > 0 {
		if len(data) < 4 {
			return response, fmt.Errorf("%w: truncated GCC server data block header", ErrMCSConnection)
		}
		blockType := binary.LittleEndian.Uint16(data[:2])
		blockLength := int(binary.LittleEndian.Uint16(data[2:4]))
		if blockLength < 4 || blockLength > len(data) || seen[blockType] {
			return response, fmt.Errorf("%w: invalid or duplicate GCC server data block type 0x%04x", ErrMCSConnection, blockType)
		}
		seen[blockType] = true
		payload := data[4:blockLength]
		switch blockType {
		case gccServerCoreType:
			if len(payload) != 8 && len(payload) != 12 {
				return response, fmt.Errorf("%w: invalid GCC SC_CORE length %d", ErrMCSConnection, len(payload))
			}
			response.ServerVersion = binary.LittleEndian.Uint32(payload[:4])
			if !validRDPServerVersion(response.ServerVersion) || binary.LittleEndian.Uint32(payload[4:8]) != protocolHybrid {
				return MCSConnectResponse{}, fmt.Errorf("%w: unsupported GCC SC_CORE version or selected protocol", ErrMCSConnection)
			}
		case gccServerSecurityType:
			if len(payload) != 8 || binary.LittleEndian.Uint32(payload[:4]) != 0 || binary.LittleEndian.Uint32(payload[4:8]) != 0 {
				return MCSConnectResponse{}, fmt.Errorf("%w: unsupported GCC SC_SECURITY profile", ErrMCSConnection)
			}
		case gccServerNetworkType:
			ioChannelID, staticIDs, err := parseServerNetworkData(payload, announcedChannels)
			if err != nil {
				return MCSConnectResponse{}, err
			}
			response.IOChannelID, response.StaticChannelIDs = ioChannelID, staticIDs
		default:
			return MCSConnectResponse{}, fmt.Errorf("%w: unsupported GCC server data block type 0x%04x", ErrMCSConnection, blockType)
		}
		data = data[blockLength:]
	}
	if !seen[gccServerCoreType] || !seen[gccServerSecurityType] || !seen[gccServerNetworkType] || response.IOChannelID == 0 {
		return MCSConnectResponse{}, fmt.Errorf("%w: missing required GCC SC_CORE, SC_SECURITY, or SC_NET block", ErrMCSConnection)
	}
	return response, nil
}

func validRDPServerVersion(version uint32) bool {
	return version >= 0x00080004 && version <= 0x00080011
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func readMCSConnectResponse(r io.Reader) ([]byte, error) {
	return readTPKTPacket(r, maxTPKTPacket)
}

// readRDPServerUpdatePacket reads one bounded TPKT slow-path packet or one
// Fast-Path Output PDU. The bool result identifies the fast-path form.
func readRDPServerUpdatePacket(r io.Reader, maxPacket int) ([]byte, bool, error) {
	if maxPacket < 9 || maxPacket > maxRDPFastPathPacket {
		return nil, false, ErrMCSConnection
	}
	var first [1]byte
	if _, err := io.ReadFull(r, first[:]); err != nil {
		return nil, false, ErrMCSConnection
	}
	if first[0] == 3 {
		var rest [3]byte
		if _, err := io.ReadFull(r, rest[:]); err != nil {
			return nil, false, ErrMCSConnection
		}
		length := int(binary.BigEndian.Uint16(rest[1:3]))
		if rest[0] != 0 || length < 9 || length > maxPacket {
			return nil, false, fmt.Errorf("%w: TPKT of %d bytes (bound %d)", ErrMCSConnection, length, maxPacket)
		}
		packet := make([]byte, length)
		packet[0] = first[0]
		copy(packet[1:4], rest[:])
		if _, err := io.ReadFull(r, packet[4:]); err != nil {
			clear(packet)
			return nil, false, ErrMCSConnection
		}
		return packet, false, nil
	}
	// TLS is the security layer. Reject legacy RDP encryption and non-fast-path
	// action values rather than attempting to interpret their payload.
	if first[0] != 0 {
		return nil, false, ErrMCSConnection
	}
	var lengthFirst [1]byte
	if _, err := io.ReadFull(r, lengthFirst[:]); err != nil {
		return nil, false, ErrMCSConnection
	}
	length := int(lengthFirst[0])
	headerLength := 2
	var lengthSecond [1]byte
	if lengthFirst[0]&0x80 != 0 {
		if _, err := io.ReadFull(r, lengthSecond[:]); err != nil {
			return nil, false, ErrMCSConnection
		}
		length = int(lengthFirst[0]&0x7f)<<8 | int(lengthSecond[0])
		headerLength++ // The long form is not reserved for long packets: FreeRDP uses it for small ones.
	}
	// A pointer update is as short as its 3-byte header (MS-RDPBCGR 2.2.9.1.2.1).
	if length < headerLength+3 || length > maxPacket {
		return nil, false, fmt.Errorf("%w: Fast-Path PDU of %d bytes (bound %d)", ErrMCSConnection, length, maxPacket)
	}
	packet := make([]byte, length)
	packet[0], packet[1] = first[0], lengthFirst[0]
	if headerLength == 3 {
		packet[2] = lengthSecond[0]
	}
	if _, err := io.ReadFull(r, packet[headerLength:]); err != nil {
		clear(packet)
		return nil, false, ErrMCSConnection
	}
	return packet, true, nil
}

// readTPKTPacket reads one complete TPKT with a caller-selected, protocol-
// specific bound. Handshake and control exchanges keep their small legacy cap;
// the graphics receive path uses the larger RDP MCS bound.
func readTPKTPacket(r io.Reader, maxPacket int) ([]byte, error) {
	var header [4]byte
	if maxPacket < 9 || maxPacket > 0xffff {
		return nil, ErrMCSConnection
	}
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, fmt.Errorf("%w: reading TPKT header: %w", ErrMCSConnection, err)
	}
	length := int(binary.BigEndian.Uint16(header[2:]))
	if header[0] != 3 || header[1] != 0 || length < 9 || length > maxPacket {
		return nil, fmt.Errorf("%w: unexpected response header % x (TPKT length %d, limit %d)", ErrMCSConnection, header, length, maxPacket)
	}
	packet := make([]byte, length)
	copy(packet, header[:])
	if _, err := io.ReadFull(r, packet[4:]); err != nil {
		clear(packet)
		return nil, fmt.Errorf("%w: reading TPKT payload (%d bytes): %w", ErrMCSConnection, length-4, err)
	}
	return packet, nil
}
