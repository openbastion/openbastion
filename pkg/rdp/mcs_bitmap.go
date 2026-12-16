package rdp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"sync/atomic"
	"time"
)

const (
	rdpPDU2Update             = byte(2)
	rdpPDU2Pointer            = byte(0x1b)
	rdpUpdateOrders           = uint16(0)
	rdpUpdateBitmap           = uint16(1)
	rdpOrderStandard          = byte(0x01)
	rdpOrderBounds            = byte(0x04)
	rdpOrderTypeChange        = byte(0x08)
	rdpOrderDeltaCoordinates  = byte(0x10)
	rdpOrderZeroBoundsDeltas  = byte(0x20)
	rdpOrderZeroFieldByteBit0 = byte(0x40)
	rdpOrderZeroFieldByteBit1 = byte(0x80)
	rdpOrderZeroFieldByteMask = rdpOrderZeroFieldByteBit0 | rdpOrderZeroFieldByteBit1
	rdpOrderOpaqueRect        = byte(0x0a)
	rdpOrderDstBlt            = byte(0x00)
	rdpOrderPatBlt            = byte(0x01)
	rdpOrderScrBlt            = byte(0x02)
	rdpOrderMultiDstBlt       = byte(0x0f)
	rdpOrderMultiPatBlt       = byte(0x10)
	rdpOrderMultiScrBlt       = byte(0x11)
	rdpOrderLineTo            = byte(0x09)
	rdpOrderPolygonSC         = byte(0x14)
	rdpOrderPolygonCB         = byte(0x15)
	rdpOrderPolyline          = byte(0x16)
	rdpOrderEllipseSC         = byte(0x19)
	rdpOrderEllipseCB         = byte(0x1a)
	rdpROP2Black              = byte(0x01)
	rdpROP2NotMergePen        = byte(0x02)
	rdpROP2MaskNotPen         = byte(0x03)
	rdpROP2NotCopyPen         = byte(0x04)
	rdpROP2MaskPenNot         = byte(0x05)
	rdpROP2Not                = byte(0x06)
	rdpROP2XorPen             = byte(0x07)
	rdpROP2NotMaskPen         = byte(0x08)
	rdpROP2MaskPen            = byte(0x09)
	rdpROP2NotXorPen          = byte(0x0a)
	rdpROP2Nop                = byte(0x0b)
	rdpROP2MergeNotPen        = byte(0x0c)
	rdpROP2CopyPen            = byte(0x0d)
	rdpROP2MergePenNot        = byte(0x0e)
	rdpROP2MergePen           = byte(0x0f)
	rdpROP2White              = byte(0x10)
	rdpOrderMultiOpaqueRect   = byte(0x12)
	rdpOpaqueRectFieldMask    = byte(0x7f)     // Four coordinates plus three RGB bytes.
	rdpPatBltFieldMask        = uint16(0x027f) // Four coordinates, ROP, colors, and solid BrushStyle.
	rdpPatBltPatCopy          = byte(0xf0)
	rdpPatBltPatInvert        = byte(0x5a)
	rdpPatBltPatAnd           = byte(0xa0)
	rdpPatBltPatOr            = byte(0xfa)
	rdpPatBltNotPatCopy       = byte(0x0f)
	rdpScrBltFieldMask        = byte(0x7f) // Four destination coordinates, ROP, and two source coordinates.
	rdpScrBltSrcCopy          = byte(0xcc)
	rdpPatBltSolidBrush       = byte(0x00)
	rdpMultiDstBltFieldMask   = byte(0x7f) // Four coordinates, ROP, count and delta list.
	rdpDstBltBlackness        = byte(0x00)
	rdpDstBltWhiteness        = byte(0xff)
	rdpDstBltInvert           = byte(0x55)
	rdpDstBltCopy             = byte(0xaa)
	maxRDPPrimaryOrders       = 1024
	maxRDPMultiDstBltRects    = 45
	maxRDPMultiDstBltBytes    = 395
	maxRDPLinePixels          = 32_768
	maxRDPDeltaPoints         = 34
	maxRDPDeltaBytes          = 147
	maxRDPPolylinePoints      = maxRDPDeltaPoints
	maxRDPPolylineBytes       = maxRDPDeltaBytes
	maxRDPPolygonPoints       = maxRDPDeltaPoints // Local strict-profile limit for delta entries.
	maxRDPPolygonBytes        = maxRDPDeltaBytes  // Local cbData payload limit; 148 bytes including cbData.
	maxRDPPolygonSpans        = 1_114_095         // 17 spans per row at the maximum 16-bit desktop height.
	rdpBitmapCompressed       = uint16(0x0001)
	rdpBitmapNoCompHdr        = uint16(0x0400)
	maxRDPBitmapRects         = 64
	// maxRDPBitmapUpdateRects bounds the rectangles of one bitmap update: Windows sends its whole
	// screen at once, as 64 x 64 tiles (260 for 1280 x 800, CI run #36). 4096 is the largest desktop
	// accepted (maxRDPDesktopArea) in such tiles; the PDU size bounds it further (19 bytes at least
	// per rectangle), and the pixels decoded per update stay bounded by maxRDPDesktopArea. Orders
	// keep maxRDPBitmapRects.
	maxRDPBitmapUpdateRects = 4096
	// rdpBitmapEdgeOverhang bounds how far a bitmap's destination may go past the desktop's right or
	// bottom edge: less than one 64-pixel tile, which is what Windows cuts its screen into.
	rdpBitmapEdgeOverhang = 64
	// Keep each fragment below the conservative MCS/TPKT bound. A complete
	// Share Data PDU has a 16-bit totalLength, so reassembly cannot exceed it.
	maxRDPBitmapTPKTPacket      = 16_383
	maxRDPBitmapReassemblyBytes = int(^uint16(0))
	maxRDPBitmapFragments       = 5
)

// rdpBitmapRectangleOperation describes how a decoded graphics operation affects the
// existing framebuffer. The zero value replaces pixels from the RGBA payload.
type rdpBitmapRectangleOperation uint8

const (
	rdpBitmapRectangleReplace rdpBitmapRectangleOperation = iota
	rdpBitmapRectangleDstInvert
	rdpBitmapRectanglePatInvert
	rdpBitmapRectanglePatAnd
	rdpBitmapRectanglePatOr
	rdpBitmapRectangleScrCopy
	rdpBitmapRectangleLine
	rdpBitmapRectangleROP3
	rdpBitmapRectanglePolygon
	rdpBitmapRectangleEllipse
)

// RDPBitmapRectangle is one ordered framebuffer operation from a server graphics
// update. Pixels is tightly packed RGBA for replacement, source-bitmap ROP3 and
// pattern operations; patternPixels optionally supplies a cached brush tile.
type RDPBitmapRectangle struct {
	X               uint16
	Y               uint16
	Width           uint16
	Height          uint16
	Pixels          []byte
	operation       rdpBitmapRectangleOperation
	sourceX         uint16
	sourceY         uint16
	linePoints      [][2]uint16
	lineColor       [4]byte
	lineROP2        byte
	polygonPoints   [][2]uint16
	polygonColor    [4]byte
	polygonFillMode byte
	polygonROP2     byte
	ellipseColor    [4]byte
	ellipseROP2     byte
	rop3            byte
	patternColor    [4]byte
	patternPixels   []byte
	patternOriginX  int32
	patternOriginY  int32
	clipBounds      [4]uint16 // Inclusive left, top, right, bottom; present only with TS_BOUNDS.
	hasClipBounds   bool
}

// RDPBitmapUpdate contains ordered framebuffer operations from one complete graphics update.
type RDPBitmapUpdate struct {
	Rectangles []RDPBitmapRectangle
	// DesktopWidth and DesktopHeight are the desktop the rectangles are drawn on, as the server
	// stated it at the last (re)activation: a reactivation may change it (MS-RDPBCGR 1.3.1.3).
	DesktopWidth, DesktopHeight uint16
	// Pointer is a pointer update, with no rectangles, when MCSClientSettings.PointerShapes is on.
	Pointer *RDPPointerUpdate
	// Reactivated says a reactivation came before this update: the pointer cache is gone with the
	// old share (MS-RDPBCGR 1.3.1.3).
	Reactivated bool
}

// parseRDPBitmapMCSFragment validates one TPKT/X.224/MCS envelope and returns
// its userData and the two-bit MCS segmentation value (begin=2, end=1).
func parseRDPBitmapMCSFragment(packet []byte, expectedChannelID uint16) ([]byte, byte, error) {
	if len(packet) < 7+7 || len(packet) > maxRDPBitmapTPKTPacket || packet[0] != 3 || packet[1] != 0 ||
		int(binary.BigEndian.Uint16(packet[2:4])) != len(packet) || !equalBytes(packet[4:7], []byte{2, 0xf0, 0x80}) ||
		expectedChannelID != mcsGlobalChannelID {
		return nil, 0, ErrMCSConnection
	}
	mcs := packet[7:]
	// Bits 7..6 are the data priority, which says nothing this client depends on: Windows Server
	// 2022 sends some Share Data at top priority (CI of PR #94), FreeRDP ignores it. Bits 5..4
	// carry the MCS begin/end segmentation flags; the four reserved padding bits must be 0.
	if mcs[0] != mcsSendDataIndication ||
		binary.BigEndian.Uint16(mcs[3:5]) != expectedChannelID || mcs[5]&0x0f != 0 {
		return nil, 0, ErrMCSConnection
	}
	length, userData, err := readPERLength(mcs[6:])
	if err != nil || length == 0 || length != len(userData) {
		return nil, 0, ErrMCSConnection
	}
	return userData, (mcs[5] >> 4) & 0x03, nil
}

// parseRDPBitmapShareData decodes one fully reassembled bitmap or orders Share Data PDU.
func parseRDPBitmapShareData(userData []byte, shareID uint32, desktopWidth, desktopHeight uint16) (RDPBitmapUpdate, error) {
	update, _, err := parseRDPBitmapShareDataWithOrderState(userData, shareID, desktopWidth, desktopHeight, rdpPrimaryOrderState{})
	return update, err
}

// rdpPrimaryOrderState retains connection-scoped primary field caches, shared clipping bounds,
// the negotiated bitmap cache and the order families used by a Share Data PDU. The session commits
// a cloned state only after every order in the PDU has been decoded and checked against negotiation.
type rdpPrimaryOrderState struct {
	orderType            byte
	hasOrderType         bool
	dstBltFields         [5]int32
	scrBltFields         [7]int32
	memBltFields         [9]int32
	mem3BltFields        [16]int32
	bounds               [4]int32
	cache                *rdpBitmapCacheState
	brushCache           *rdpBrushCacheState
	dstBltUsed           bool
	memBltUsed           bool
	mem3BltUsed          bool
	patBltOpaqueRectUsed bool
	scrBltUsed           bool
	multiDstBltUsed      bool
	multiPatBltUsed      bool
	multiScrBltUsed      bool
	lineToUsed           bool
	polylineUsed         bool
	polygonSCUsed        bool
	ellipseSCUsed        bool
	polygonCBUsed        bool
	ellipseCBUsed        bool
	polygonCBCoords      [2]int32
	ellipseCBCoords      [4]int32
	multiOpaqueRectUsed  bool
}

func parseRDPBitmapShareDataWithOrderState(userData []byte, shareID uint32, desktopWidth, desktopHeight uint16, state rdpPrimaryOrderState) (RDPBitmapUpdate, rdpPrimaryOrderState, error) {
	return parseRDPBitmapShareDataAt(userData, shareID, desktopWidth, desktopHeight, 32, state)
}

func parseRDPBitmapShareDataAt(userData []byte, shareID uint32, desktopWidth, desktopHeight, sessionBPP uint16, state rdpPrimaryOrderState) (RDPBitmapUpdate, rdpPrimaryOrderState, error) {
	var result RDPBitmapUpdate
	if len(userData) < 18+4 || len(userData) > maxRDPBitmapReassemblyBytes || shareID == 0 ||
		(sessionBPP != 15 && sessionBPP != 16 && sessionBPP != 32) ||
		desktopWidth == 0 || desktopHeight == 0 || uint64(desktopWidth)*uint64(desktopHeight) > maxRDPDesktopArea {
		return result, state, ErrMCSConnection
	}
	if int(binary.LittleEndian.Uint16(userData[0:2])) != len(userData) ||
		binary.LittleEndian.Uint16(userData[2:4]) != rdpShareDataPDU ||
		binary.LittleEndian.Uint32(userData[6:10]) != shareID || userData[14] != rdpPDU2Update ||
		userData[15] != 0 || binary.LittleEndian.Uint16(userData[16:18]) != 0 {
		return result, state, ErrMCSConnection
	}
	payload := userData[18:]
	if len(payload) < 2 {
		return RDPBitmapUpdate{}, state, ErrMCSConnection
	}
	switch binary.LittleEndian.Uint16(payload[:2]) {
	case rdpUpdateBitmap:
		update, err := parseRDPBitmapUpdateDataAt(payload[2:], desktopWidth, desktopHeight, sessionBPP)
		return update, state, err
	case rdpUpdateOrders:
		// DstBlt is color-depth independent; other order profiles are 32-bpp only.
		return parseRDPOrdersUpdateDataAt(payload[2:], desktopWidth, desktopHeight, sessionBPP, state)
	default:
		return RDPBitmapUpdate{}, state, ErrMCSConnection
	}
}

// isSupportedRDPROP2 reports whether operation is one of the 16 defined GDI ROP2 operations.
func isSupportedRDPROP2(operation byte) bool {
	switch operation {
	case rdpROP2Black, rdpROP2NotMergePen, rdpROP2MaskNotPen, rdpROP2NotCopyPen, rdpROP2MaskPenNot, rdpROP2Not, rdpROP2XorPen, rdpROP2NotMaskPen, rdpROP2MaskPen, rdpROP2NotXorPen, rdpROP2Nop, rdpROP2MergeNotPen, rdpROP2CopyPen, rdpROP2MergePenNot, rdpROP2MergePen, rdpROP2White:
		return true
	default:
		return false
	}
}

// readRDPPrimaryFieldFlags reads the variable field-flag bytes for an order. The high two
// control bits count trailing zero bytes omitted from the wire; omitted bytes are restored as zero.
func readRDPPrimaryFieldFlags(data []byte, fieldCount int, control byte) (uint32, []byte, error) {
	if fieldCount < 1 || fieldCount > 23 {
		return 0, data, ErrMCSConnection
	}
	byteCount := (fieldCount + 1 + 7) / 8
	omitted := int((control & rdpOrderZeroFieldByteMask) >> 6)
	if omitted > byteCount {
		return 0, data, ErrMCSConnection
	}
	present := byteCount - omitted
	if len(data) < present {
		return 0, data, ErrMCSConnection
	}
	var flags uint32
	for i := 0; i < present; i++ {
		flags |= uint32(data[i]) << (8 * i)
	}
	validMask := uint32(1<<fieldCount) - 1
	if flags&^validMask != 0 {
		return 0, data, ErrMCSConnection
	}
	return flags, data[present:], nil
}

// readRDPPrimaryCoord reads a COORD_FIELD and updates its per-order cached value. Delta
// coordinates are signed one-byte offsets from that field's previous value.
func readRDPPrimaryCoord(data []byte, previous int32, delta bool) (int32, []byte, error) {
	if delta {
		if len(data) < 1 {
			return 0, data, ErrMCSConnection
		}
		value := previous + int32(int8(data[0]))
		if value < math.MinInt16 || value > math.MaxInt16 {
			return 0, data, ErrMCSConnection
		}
		return value, data[1:], nil
	}
	if len(data) < 2 {
		return 0, data, ErrMCSConnection
	}
	return int32(int16(binary.LittleEndian.Uint16(data[:2]))), data[2:], nil
}

// readRDPPrimaryBounds decodes the shared clipping rectangle. Unspecified edges retain their
// previous values; delta encodings take precedence when both forms are present for an edge.
func readRDPPrimaryBounds(data []byte, previous [4]int32) ([4]int32, []byte, error) {
	if len(data) < 1 {
		return previous, data, ErrMCSConnection
	}
	flags := data[0]
	data = data[1:]
	current := previous
	for i := 0; i < len(current); i++ {
		absolute := flags&(1<<i) != 0
		delta := flags&(1<<(i+4)) != 0
		switch {
		case delta:
			if len(data) < 1 {
				return previous, data, ErrMCSConnection
			}
			value := current[i] + int32(int8(data[0]))
			if value < math.MinInt16 || value > math.MaxInt16 {
				return previous, data, ErrMCSConnection
			}
			current[i] = value
			data = data[1:]
		case absolute:
			if len(data) < 2 {
				return previous, data, ErrMCSConnection
			}
			current[i] = int32(int16(binary.LittleEndian.Uint16(data[:2])))
			data = data[2:]
		}
	}
	if current[0] > current[2] || current[1] > current[3] {
		return previous, data, ErrMCSConnection
	}
	return current, data, nil
}

// clipRDPPrimaryRectangle intersects an inclusive destination rectangle with the desktop and,
// when present, the order's inclusive bounds. A fully clipped order is a valid no-op.
func clipRDPPrimaryRectangle(left, top, width, height int32, bounds *[4]int32, desktopWidth, desktopHeight uint16) (int32, int32, int32, int32, bool) {
	if width <= 0 || height <= 0 {
		return 0, 0, 0, 0, false
	}
	right, bottom := left+width-1, top+height-1
	left, top = max(left, 0), max(top, 0)
	right, bottom = min(right, int32(desktopWidth)-1), min(bottom, int32(desktopHeight)-1)
	if bounds != nil {
		left, top = max(left, bounds[0]), max(top, bounds[1])
		right, bottom = min(right, bounds[2]), min(bottom, bounds[3])
	}
	if left > right || top > bottom {
		return 0, 0, 0, 0, false
	}
	return left, top, right - left + 1, bottom - top + 1, true
}

// resolveRDPPrimaryOrderClip applies TS_BOUNDS to the session-shared rectangle and returns its
// intersection with the desktop. Bounds are inclusive; an empty intersection is a valid no-op.
func resolveRDPPrimaryOrderClip(control byte, state *rdpPrimaryOrderState, desktopWidth, desktopHeight uint16) ([4]uint16, bool, bool, error) {
	var clipped [4]uint16
	if state == nil || desktopWidth == 0 || desktopHeight == 0 ||
		(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
		return clipped, false, false, ErrMCSConnection
	}
	if control&rdpOrderBounds == 0 {
		return clipped, false, true, nil
	}
	left := max(state.bounds[0], int32(0))
	top := max(state.bounds[1], int32(0))
	right := min(state.bounds[2], int32(desktopWidth)-1)
	bottom := min(state.bounds[3], int32(desktopHeight)-1)
	if left > right || top > bottom {
		return clipped, true, false, nil
	}
	clipped = [4]uint16{uint16(left), uint16(top), uint16(right), uint16(bottom)}
	return clipped, true, true, nil
}

// clipRDPLinePoints filters an already-rasterized line to inclusive bounds. It deliberately
// preserves the rasterizer's pixel order and never changes the source geometry.
func clipRDPLinePoints(points [][2]uint16, bounds [4]uint16) [][2]uint16 {
	clipped := make([][2]uint16, 0, len(points))
	for _, point := range points {
		if point[0] >= bounds[0] && point[0] <= bounds[2] && point[1] >= bounds[1] && point[1] <= bounds[3] {
			clipped = append(clipped, point)
		}
	}
	return clipped
}

// rdpBitmapSpansIntersectBounds reports whether any rasterized pixel is inside the inclusive bounds.
func rdpBitmapSpansIntersectBounds(spans []rdpBitmapSpan, bounds [4]uint16) bool {
	for _, span := range spans {
		if span.Y >= bounds[1] && span.Y <= bounds[3] && span.Width != 0 &&
			uint32(span.X) <= uint32(bounds[2]) && uint32(span.X)+uint32(span.Width) > uint32(bounds[0]) {
			return true
		}
	}
	return false
}

// clipRDPBitmapSpans limits already-rasterized horizontal spans to an inclusive rectangle.
// It preserves absolute span coordinates so cached brush phase and ROP2 coverage are unchanged.
func clipRDPBitmapSpans(spans []rdpBitmapSpan, bounds [4]uint16) []rdpBitmapSpan {
	maxSpans := (int(bounds[3]) - int(bounds[1]) + 1) * (maxRDPPolygonPoints/2 + 1)
	clipped := make([]rdpBitmapSpan, 0, min(len(spans), maxSpans))
	for _, span := range spans {
		if span.Y < bounds[1] || span.Y > bounds[3] || span.Width == 0 {
			continue
		}
		left := max(uint32(span.X), uint32(bounds[0]))
		right := min(uint32(span.X)+uint32(span.Width)-1, uint32(bounds[2]))
		if left > right {
			continue
		}
		width := right - left + 1
		clipped = append(clipped, rdpBitmapSpan{X: uint16(left), Y: span.Y, Width: uint16(width)})
	}
	return clipped
}

// parseRDPScrBltOrder decodes ScrBlt with cached fields, signed coordinate deltas and
// the shared clipping rectangle. Only SRCCOPY is accepted; source coordinates are adjusted
// when destination clipping removes pixels from the left or top edge.
func parseRDPScrBltOrder(data []byte, control byte, state *rdpPrimaryOrderState, result *RDPBitmapUpdate,
	totalPixels *uint64, desktopWidth, desktopHeight uint16) ([]byte, error) {
	if state == nil || result == nil || totalPixels == nil ||
		(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
		return data, ErrMCSConnection
	}
	flags, rest, err := readRDPPrimaryFieldFlags(data, 7, control)
	if err != nil {
		return data, ErrMCSConnection
	}
	data = rest
	var bounds *[4]int32
	if control&rdpOrderBounds != 0 {
		if control&rdpOrderZeroBoundsDeltas == 0 {
			state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
			if err != nil {
				return data, ErrMCSConnection
			}
		}
		bounds = &state.bounds
	}
	delta := control&rdpOrderDeltaCoordinates != 0
	for field := 0; field < len(state.scrBltFields); field++ {
		if flags&(1<<field) == 0 {
			continue
		}
		if field == 4 { // bRop is a byte field between the destination and source coordinates.
			if len(data) < 1 {
				return data, ErrMCSConnection
			}
			state.scrBltFields[field] = int32(data[0])
			data = data[1:]
			continue
		}
		state.scrBltFields[field], data, err = readRDPPrimaryCoord(data, state.scrBltFields[field], delta)
		if err != nil {
			return data, ErrMCSConnection
		}
	}
	left, top, width, height := state.scrBltFields[0], state.scrBltFields[1], state.scrBltFields[2], state.scrBltFields[3]
	if width <= 0 || height <= 0 || byte(state.scrBltFields[4]) != rdpScrBltSrcCopy ||
		left < 0 || top < 0 || left+width > int32(desktopWidth) || top+height > int32(desktopHeight) {
		return data, ErrMCSConnection
	}
	clippedLeft, clippedTop, clippedWidth, clippedHeight, visible := clipRDPPrimaryRectangle(
		left, top, width, height, bounds, desktopWidth, desktopHeight)
	if visible {
		sourceX := state.scrBltFields[5] + clippedLeft - left
		sourceY := state.scrBltFields[6] + clippedTop - top
		if err := appendRDPPrimaryRectangle(result, totalPixels, clippedLeft, clippedTop, clippedWidth, clippedHeight,
			desktopWidth, desktopHeight, rdpBitmapRectangleScrCopy, 0, 0, 0, sourceX, sourceY); err != nil {
			return data, ErrMCSConnection
		}
	}
	state.scrBltUsed = true
	return data, nil
}

// parseRDPDstBltOrder decodes the complete DstBlt field profile, including cached fields, signed
// coordinate deltas, shared clipping bounds and the four destination-only ROP3 operations.
func parseRDPDstBltOrder(data []byte, control byte, state *rdpPrimaryOrderState, result *RDPBitmapUpdate,
	totalPixels *uint64, desktopWidth, desktopHeight uint16) ([]byte, error) {
	if state == nil || result == nil || totalPixels == nil ||
		(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
		return data, ErrMCSConnection
	}
	flags, rest, err := readRDPPrimaryFieldFlags(data, 5, control)
	if err != nil {
		return data, ErrMCSConnection
	}
	data = rest
	var bounds *[4]int32
	if control&rdpOrderBounds != 0 {
		if control&rdpOrderZeroBoundsDeltas == 0 {
			state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
			if err != nil {
				return data, ErrMCSConnection
			}
		}
		bounds = &state.bounds
	}
	delta := control&rdpOrderDeltaCoordinates != 0
	for field := 0; field < 4; field++ {
		if flags&(1<<field) == 0 {
			continue
		}
		state.dstBltFields[field], data, err = readRDPPrimaryCoord(data, state.dstBltFields[field], delta)
		if err != nil {
			return data, ErrMCSConnection
		}
	}
	if flags&(1<<4) != 0 {
		if len(data) < 1 {
			return data, ErrMCSConnection
		}
		state.dstBltFields[4] = int32(data[0])
		data = data[1:]
	}
	left, top, width, height := state.dstBltFields[0], state.dstBltFields[1], state.dstBltFields[2], state.dstBltFields[3]
	if width <= 0 || height <= 0 {
		return data, ErrMCSConnection
	}
	var operation rdpBitmapRectangleOperation
	var red, green, blue byte
	switch byte(state.dstBltFields[4]) {
	case rdpDstBltBlackness:
		operation = rdpBitmapRectangleReplace
	case rdpDstBltInvert:
		operation = rdpBitmapRectangleDstInvert
	case rdpDstBltCopy: // DSTCOPY: the destination is unchanged.
		state.dstBltUsed = true
		return data, nil
	case rdpDstBltWhiteness:
		operation = rdpBitmapRectangleReplace
		red, green, blue = 0xff, 0xff, 0xff
	default:
		return data, ErrMCSConnection
	}
	clippedLeft, clippedTop, clippedWidth, clippedHeight, visible := clipRDPPrimaryRectangle(left, top, width, height, bounds, desktopWidth, desktopHeight)
	if visible {
		if operation == rdpBitmapRectangleReplace && byte(state.dstBltFields[4]) == rdpDstBltBlackness {
			red, green, blue = 0, 0, 0
		}
		if err := appendRDPPrimaryRectangle(result, totalPixels, clippedLeft, clippedTop, clippedWidth, clippedHeight,
			desktopWidth, desktopHeight, operation, red, green, blue, 0, 0); err != nil {
			return data, ErrMCSConnection
		}
	}
	state.dstBltUsed = true
	return data, nil
}

// parseRDPOrdersUpdateData accepts deliberately narrow primary-order profiles:
// DstBlt, ScrBlt, MemBlt and Mem3Blt have cached-field, delta-coordinate and clipping-bounds
// profiles; PatBlt accepts only its bounded cached-brush/solid ROP subset. PolygonCB and EllipseCB
// use independent, cache-backed profiles with explicit fields, per-family absolute/delta coordinate
// state and the session-shared clipping rectangle. Other
// decoded order families remain unadvertised until their negotiated profiles are implemented.
// parseRDPPolygonSCOrder decodes the strict solid-color polygon profile and applies
// the shared session bounds only after the complete original geometry is rasterized.
func parseRDPPolygonSCOrder(data []byte, control byte, state *rdpPrimaryOrderState, update *RDPBitmapUpdate,
	totalPixels *uint64, desktopWidth, desktopHeight uint16) ([]byte, error) {
	if state == nil || update == nil || totalPixels == nil ||
		(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) ||
		control&rdpOrderDeltaCoordinates != 0 {
		return data, ErrMCSConnection
	}
	flags, rest, err := readRDPPrimaryFieldFlags(data, 7, control)
	if err != nil || flags != 0x7f {
		return data, ErrMCSConnection
	}
	data = rest
	var clipBounds [4]uint16
	hasClipBounds := control&rdpOrderBounds != 0
	if hasClipBounds && control&rdpOrderZeroBoundsDeltas == 0 {
		state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
		if err != nil {
			return data, ErrMCSConnection
		}
	}
	clipBounds, hasClipBounds, clipVisible, err := resolveRDPPrimaryOrderClip(control, state, desktopWidth, desktopHeight)
	if err != nil || len(data) < 11 {
		return data, ErrMCSConnection
	}
	startX := int32(int16(binary.LittleEndian.Uint16(data[0:2])))
	startY := int32(int16(binary.LittleEndian.Uint16(data[2:4])))
	if !isSupportedRDPROP2(data[4]) || data[5] != 0x01 || startX < 0 || startY < 0 ||
		startX >= int32(desktopWidth) || startY >= int32(desktopHeight) {
		return data, ErrMCSConnection
	}
	polygonColor := [4]byte{data[6], data[7], data[8], 0xff}
	deltaEntries, encodedLength := int(data[9]), int(data[10])
	if deltaEntries < 2 || deltaEntries > maxRDPPolygonPoints || encodedLength == 0 ||
		encodedLength > maxRDPPolygonBytes || encodedLength > len(data)-11 {
		return data, ErrMCSConnection
	}
	deltaPoints, decodeErr := decodeRDPDeltaPoints(data[11:11+encodedLength], deltaEntries, startX, startY, desktopWidth, desktopHeight)
	if decodeErr != nil {
		return data, ErrMCSConnection
	}
	polygonPoints := make([][2]uint16, 1, len(deltaPoints)+1)
	polygonPoints[0] = [2]uint16{uint16(startX), uint16(startY)}
	polygonPoints = append(polygonPoints, deltaPoints...)
	spans, bounds, pixels, rasterErr := rasterizeRDPPolygon(polygonPoints, 0x01, desktopWidth, desktopHeight)
	if rasterErr != nil || pixels > maxRDPDesktopArea-*totalPixels {
		return data, ErrMCSConnection
	}
	if hasClipBounds && clipVisible {
		clipVisible = rdpBitmapSpansIntersectBounds(spans, clipBounds)
	}
	if clipVisible {
		if len(update.Rectangles) >= maxRDPBitmapRects {
			return data, ErrMCSConnection
		}
		update.Rectangles = append(update.Rectangles, RDPBitmapRectangle{
			X: bounds[0], Y: bounds[1], Width: bounds[2], Height: bounds[3], operation: rdpBitmapRectanglePolygon,
			polygonPoints: polygonPoints, polygonColor: polygonColor, polygonFillMode: 0x01, polygonROP2: data[4],
			clipBounds: clipBounds, hasClipBounds: hasClipBounds,
		})
	}
	*totalPixels += pixels
	state.polygonSCUsed = true
	return data[11+encodedLength:], nil
}

// parseRDPEllipseSCOrder decodes the strict solid-color ellipse profile with absolute
// inclusive geometry and the same session-scoped clipping contract as PolygonSC.
func parseRDPEllipseSCOrder(data []byte, control byte, state *rdpPrimaryOrderState, update *RDPBitmapUpdate,
	totalPixels *uint64, desktopWidth, desktopHeight uint16) ([]byte, error) {
	if state == nil || update == nil || totalPixels == nil ||
		(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) ||
		control&rdpOrderDeltaCoordinates != 0 {
		return data, ErrMCSConnection
	}
	flags, rest, err := readRDPPrimaryFieldFlags(data, 7, control)
	if err != nil || flags != 0x7f {
		return data, ErrMCSConnection
	}
	data = rest
	var clipBounds [4]uint16
	hasClipBounds := control&rdpOrderBounds != 0
	if hasClipBounds && control&rdpOrderZeroBoundsDeltas == 0 {
		state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
		if err != nil {
			return data, ErrMCSConnection
		}
	}
	clipBounds, hasClipBounds, clipVisible, err := resolveRDPPrimaryOrderClip(control, state, desktopWidth, desktopHeight)
	if err != nil || len(data) < 13 {
		return data, ErrMCSConnection
	}
	left := int32(int16(binary.LittleEndian.Uint16(data[0:2])))
	top := int32(int16(binary.LittleEndian.Uint16(data[2:4])))
	right := int32(int16(binary.LittleEndian.Uint16(data[4:6])))
	bottom := int32(int16(binary.LittleEndian.Uint16(data[6:8])))
	if !isSupportedRDPROP2(data[8]) || data[9] != 0x01 || left < 0 || top < 0 || right < left || bottom < top ||
		right >= int32(desktopWidth) || bottom >= int32(desktopHeight) {
		return data, ErrMCSConnection
	}
	ellipseColor := [4]byte{data[10], data[11], data[12], 0xff}
	width, height := uint16(right-left+1), uint16(bottom-top+1)
	spans, bounds, pixels, rasterErr := rasterizeRDPEllipse(uint16(left), uint16(top), width, height, desktopWidth, desktopHeight)
	if rasterErr != nil || pixels > maxRDPDesktopArea-*totalPixels {
		return data, ErrMCSConnection
	}
	if hasClipBounds && clipVisible {
		clipVisible = rdpBitmapSpansIntersectBounds(spans, clipBounds)
	}
	if clipVisible {
		if len(update.Rectangles) >= maxRDPBitmapRects {
			return data, ErrMCSConnection
		}
		update.Rectangles = append(update.Rectangles, RDPBitmapRectangle{
			X: bounds[0], Y: bounds[1], Width: bounds[2], Height: bounds[3], operation: rdpBitmapRectangleEllipse,
			ellipseColor: ellipseColor, ellipseROP2: data[8], clipBounds: clipBounds, hasClipBounds: hasClipBounds,
		})
	}
	*totalPixels += pixels
	state.ellipseSCUsed = true
	return data[13:], nil
}

// parseRDPPolygonCBOrder decodes the deliberately narrow cached-brush profile.
// Every required field is present; BrushExtra is forbidden because the brush comes from
// the negotiated cache. This avoids implicit per-order field-cache state.
func parseRDPPolygonCBOrder(data []byte, control byte, state *rdpPrimaryOrderState, update *RDPBitmapUpdate, totalPixels *uint64, desktopWidth, desktopHeight uint16) ([]byte, error) {
	const fieldMask = uint32(0x1bff) // x/y, ROP2, fill, colors, origin, style/index, count and delta list.
	const allowedControl = rdpOrderStandard | rdpOrderBounds | rdpOrderTypeChange | rdpOrderDeltaCoordinates | rdpOrderZeroBoundsDeltas | rdpOrderZeroFieldByteMask
	if state == nil || update == nil || totalPixels == nil || control&^allowedControl != 0 ||
		(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
		return data, ErrMCSConnection
	}
	flags, rest, err := readRDPPrimaryFieldFlags(data, 13, control)
	if err != nil || flags != fieldMask {
		return data, ErrMCSConnection
	}
	data = rest
	var clipBounds [4]uint16
	hasClipBounds := control&rdpOrderBounds != 0
	if hasClipBounds && control&rdpOrderZeroBoundsDeltas == 0 {
		state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
		if err != nil {
			return data, ErrMCSConnection
		}
	}
	clipBounds, hasClipBounds, clipVisible, err := resolveRDPPrimaryOrderClip(control, state, desktopWidth, desktopHeight)
	if err != nil {
		return data, ErrMCSConnection
	}
	deltaCoordinates := control&rdpOrderDeltaCoordinates != 0
	startX, data, err := readRDPPrimaryCoord(data, state.polygonCBCoords[0], deltaCoordinates)
	if err != nil {
		return data, ErrMCSConnection
	}
	startY, data, err := readRDPPrimaryCoord(data, state.polygonCBCoords[1], deltaCoordinates)
	if err != nil || len(data) < 14 {
		return data, ErrMCSConnection
	}
	ropField, fillMode := data[0], data[1]
	if ropField&0x60 != 0 || !isSupportedRDPROP2(ropField&0x1f) || fillMode != 0x01 {
		return data, ErrMCSConnection
	}
	back := [4]byte{data[2], data[3], data[4], 0xff}
	fore := [4]byte{data[5], data[6], data[7], 0xff}
	originX, originY := int32(int8(data[8])), int32(int8(data[9]))
	brushStyle, brushIndex := data[10], data[11]
	brushFormat := brushStyle & 0x0f
	if brushStyle&0x80 == 0 || brushStyle&0x70 != 0 ||
		(brushFormat != rdpBrushFormat1BPP && brushFormat != rdpBrushFormat24BPP) || brushIndex >= rdpBrushCacheEntries {
		return data, ErrMCSConnection
	}
	count := int(data[12])
	encodedLength := int(data[13])
	data = data[14:]
	if count < 2 || count > maxRDPPolygonPoints || encodedLength == 0 || encodedLength > maxRDPPolygonBytes || encodedLength > len(data) {
		return data, ErrMCSConnection
	}
	if startX < 0 || startY < 0 || startX >= int32(desktopWidth) || startY >= int32(desktopHeight) {
		return data, ErrMCSConnection
	}
	brush, err := cachedRDPBrush(state, brushFormat, brushIndex)
	if err != nil {
		return data, ErrMCSConnection
	}
	patternPixels, err := cachedRDPPrimaryBrushPattern(brush, fore, back)
	if err != nil {
		return data, ErrMCSConnection
	}
	deltas, err := decodeRDPDeltaPoints(data[:encodedLength], count, startX, startY, desktopWidth, desktopHeight)
	if err != nil {
		return data, ErrMCSConnection
	}
	points := make([][2]uint16, 1, len(deltas)+1)
	points[0] = [2]uint16{uint16(startX), uint16(startY)}
	points = append(points, deltas...)
	spans, bounds, pixels, err := rasterizeRDPPolygon(points, fillMode, desktopWidth, desktopHeight)
	if err != nil || pixels > maxRDPDesktopArea-*totalPixels {
		return data, ErrMCSConnection
	}
	if hasClipBounds && clipVisible {
		clipVisible = rdpBitmapSpansIntersectBounds(spans, clipBounds)
	}
	if clipVisible {
		if len(update.Rectangles) >= maxRDPBitmapRects {
			return data, ErrMCSConnection
		}
		update.Rectangles = append(update.Rectangles, RDPBitmapRectangle{
			X: bounds[0], Y: bounds[1], Width: bounds[2], Height: bounds[3], operation: rdpBitmapRectanglePolygon,
			polygonPoints: points, polygonFillMode: fillMode, polygonROP2: ropField & 0x1f,
			patternPixels: patternPixels, patternOriginX: originX, patternOriginY: originY,
			clipBounds: clipBounds, hasClipBounds: hasClipBounds,
		})
	}
	*totalPixels += pixels
	state.polygonCBCoords = [2]int32{startX, startY}
	state.polygonCBUsed = true
	return data[encodedLength:], nil
}

// parseRDPEllipseCBOrder decodes the same cached-color-brush profile for inclusive bounds.
func parseRDPEllipseCBOrder(data []byte, control byte, state *rdpPrimaryOrderState, update *RDPBitmapUpdate, totalPixels *uint64, desktopWidth, desktopHeight uint16) ([]byte, error) {
	const fieldMask = uint32(0x0fff) // Four coordinates, ROP2/fill/colors, brush origin/style/index; no BrushExtra.
	const allowedControl = rdpOrderStandard | rdpOrderBounds | rdpOrderTypeChange | rdpOrderDeltaCoordinates | rdpOrderZeroBoundsDeltas | rdpOrderZeroFieldByteMask
	if state == nil || update == nil || totalPixels == nil || control&^allowedControl != 0 ||
		(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
		return data, ErrMCSConnection
	}
	flags, rest, err := readRDPPrimaryFieldFlags(data, 13, control)
	if err != nil || flags != fieldMask {
		return data, ErrMCSConnection
	}
	data = rest
	var clipBounds [4]uint16
	hasClipBounds := control&rdpOrderBounds != 0
	if hasClipBounds && control&rdpOrderZeroBoundsDeltas == 0 {
		state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
		if err != nil {
			return data, ErrMCSConnection
		}
	}
	clipBounds, hasClipBounds, clipVisible, err := resolveRDPPrimaryOrderClip(control, state, desktopWidth, desktopHeight)
	if err != nil {
		return data, ErrMCSConnection
	}
	coords := state.ellipseCBCoords
	deltaCoordinates := control&rdpOrderDeltaCoordinates != 0
	for i := range coords {
		coords[i], data, err = readRDPPrimaryCoord(data, state.ellipseCBCoords[i], deltaCoordinates)
		if err != nil {
			return data, ErrMCSConnection
		}
	}
	if len(data) < 12 {
		return data, ErrMCSConnection
	}
	ropField, fillMode := data[0], data[1]
	if ropField&0x60 != 0 || !isSupportedRDPROP2(ropField&0x1f) || fillMode != 0x01 {
		return data, ErrMCSConnection
	}
	back := [4]byte{data[2], data[3], data[4], 0xff}
	fore := [4]byte{data[5], data[6], data[7], 0xff}
	originX, originY := int32(int8(data[8])), int32(int8(data[9]))
	brushStyle, brushIndex := data[10], data[11]
	brushFormat := brushStyle & 0x0f
	if brushStyle&0x80 == 0 || brushStyle&0x70 != 0 ||
		(brushFormat != rdpBrushFormat1BPP && brushFormat != rdpBrushFormat24BPP) || brushIndex >= rdpBrushCacheEntries ||
		coords[0] < 0 || coords[1] < 0 || coords[2] < coords[0] || coords[3] < coords[1] ||
		coords[2] >= int32(desktopWidth) || coords[3] >= int32(desktopHeight) {
		return data, ErrMCSConnection
	}
	brush, err := cachedRDPBrush(state, brushFormat, brushIndex)
	if err != nil {
		return data, ErrMCSConnection
	}
	patternPixels, err := cachedRDPPrimaryBrushPattern(brush, fore, back)
	if err != nil {
		return data, ErrMCSConnection
	}
	left, top := uint16(coords[0]), uint16(coords[1])
	width, height := uint16(coords[2]-coords[0]+1), uint16(coords[3]-coords[1]+1)
	spans, bounds, pixels, err := rasterizeRDPEllipse(left, top, width, height, desktopWidth, desktopHeight)
	if err != nil || pixels > maxRDPDesktopArea-*totalPixels {
		return data, ErrMCSConnection
	}
	if hasClipBounds && clipVisible {
		clipVisible = rdpBitmapSpansIntersectBounds(spans, clipBounds)
	}
	if clipVisible {
		if len(update.Rectangles) >= maxRDPBitmapRects {
			return data, ErrMCSConnection
		}
		update.Rectangles = append(update.Rectangles, RDPBitmapRectangle{
			X: bounds[0], Y: bounds[1], Width: bounds[2], Height: bounds[3], operation: rdpBitmapRectangleEllipse,
			ellipseROP2: ropField & 0x1f, patternPixels: patternPixels, patternOriginX: originX, patternOriginY: originY,
			clipBounds: clipBounds, hasClipBounds: hasClipBounds,
		})
	}
	*totalPixels += pixels
	state.ellipseCBCoords = coords
	state.ellipseCBUsed = true
	return data[12:], nil
}

func parseRDPOrdersUpdateData(data []byte, desktopWidth, desktopHeight uint16, state rdpPrimaryOrderState) (RDPBitmapUpdate, rdpPrimaryOrderState, error) {
	return parseRDPOrdersUpdateDataAt(data, desktopWidth, desktopHeight, 32, state)
}

func parseRDPOrdersUpdateDataAt(data []byte, desktopWidth, desktopHeight, sessionBPP uint16, state rdpPrimaryOrderState) (result RDPBitmapUpdate, nextState rdpPrimaryOrderState, err error) {
	initialState := state
	currentOrderIndex := -1
	currentOrderType := byte(0)
	defer func() {
		if err != nil {
			err = fmt.Errorf("primary order index=%d type=%#02x: %w", currentOrderIndex, currentOrderType, err)
		}
	}()
	if sessionBPP != 15 && sessionBPP != 16 && sessionBPP != 32 {
		return result, initialState, ErrMCSConnection
	}
	state = cloneRDPPrimaryOrderState(state)
	if len(data) < 6 || desktopWidth == 0 || desktopHeight == 0 ||
		uint64(desktopWidth)*uint64(desktopHeight) > maxRDPDesktopArea {
		return result, initialState, ErrMCSConnection
	}
	orderCount := int(binary.LittleEndian.Uint16(data[2:4]))
	if orderCount == 0 || orderCount > maxRDPPrimaryOrders {
		return result, initialState, ErrMCSConnection
	}
	data = data[6:] // Both padding fields are ignored by the protocol.
	result.Rectangles = make([]RDPBitmapRectangle, 0, orderCount)
	var totalPixels uint64
	for i := 0; i < orderCount; i++ {
		currentOrderIndex = i
		currentOrderType = state.orderType
		if len(data) < 1 {
			return RDPBitmapUpdate{}, initialState, ErrMCSConnection
		}
		control := data[0]
		data = data[1:]
		if control&rdpOrderStandard == 0 {
			return RDPBitmapUpdate{}, initialState, ErrMCSConnection
		}
		if control&rdpOrderSecondary != 0 {
			if control != rdpOrderStandard|rdpOrderSecondary {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			var parseErr error
			data, parseErr = parseRDPSecondaryOrder(data, &state, sessionBPP)
			if parseErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			continue
		}
		if control&rdpOrderTypeChange != 0 {
			if len(data) < 1 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			state.orderType = data[0]
			state.hasOrderType = true
			data = data[1:]
		} else if !state.hasOrderType {
			state.orderType = rdpOrderPatBlt // Initial primary order type per MS-RDPEGDI.
			state.hasOrderType = true
		}
		currentOrderType = state.orderType
		// DstBlt is color-depth independent. All other currently supported order parsers
		// use 32-bpp color/cache semantics and are therefore refused at 15/16 bpp.
		if sessionBPP != 32 && state.orderType != rdpOrderDstBlt {
			return RDPBitmapUpdate{}, initialState, ErrMCSConnection
		}
		if state.orderType == rdpOrderMemBlt {
			var parseErr error
			data, parseErr = parseRDPMemBltOrder(data, control, &state, &result, &totalPixels, desktopWidth, desktopHeight)
			if parseErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			continue
		}
		if state.orderType == rdpOrderMem3Blt {
			var parseErr error
			data, parseErr = parseRDPMem3BltOrder(data, control, &state, &result, &totalPixels, desktopWidth, desktopHeight)
			if parseErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			continue
		}
		if state.orderType == rdpOrderPolygonCB || state.orderType == rdpOrderEllipseCB {
			var parseErr error
			if state.orderType == rdpOrderPolygonCB {
				data, parseErr = parseRDPPolygonCBOrder(data, control, &state, &result, &totalPixels, desktopWidth, desktopHeight)
			} else {
				data, parseErr = parseRDPEllipseCBOrder(data, control, &state, &result, &totalPixels, desktopWidth, desktopHeight)
			}
			if parseErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			continue
		}
		if state.orderType == rdpOrderDstBlt {
			const dstBltControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds |
				rdpOrderDeltaCoordinates | rdpOrderZeroBoundsDeltas | rdpOrderZeroFieldByteMask
			if control&^dstBltControlFlags != 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			var parseErr error
			data, parseErr = parseRDPDstBltOrder(data, control, &state, &result, &totalPixels, desktopWidth, desktopHeight)
			if parseErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			continue
		}
		if state.orderType == rdpOrderScrBlt {
			const scrBltControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds |
				rdpOrderDeltaCoordinates | rdpOrderZeroBoundsDeltas | rdpOrderZeroFieldByteMask
			if control&^scrBltControlFlags != 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			var parseErr error
			data, parseErr = parseRDPScrBltOrder(data, control, &state, &result, &totalPixels, desktopWidth, desktopHeight)
			if parseErr != nil {
				return RDPBitmapUpdate{}, initialState, fmt.Errorf("ScrBlt: %w", parseErr)
			}
			continue
		}
		if state.orderType == rdpOrderPatBlt || state.orderType == rdpOrderOpaqueRect {
			const clippedOrderControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds | rdpOrderZeroBoundsDeltas
			if control&^clippedOrderControlFlags != 0 || (control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
				return RDPBitmapUpdate{}, initialState, fmt.Errorf("primary order control flags=%#02x type=%#02x: %w", control, state.orderType, ErrMCSConnection)
			}
		} else if state.orderType == rdpOrderMultiOpaqueRect {
			const multiOpaqueRectControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds | rdpOrderZeroBoundsDeltas
			if control&^multiOpaqueRectControlFlags != 0 ||
				(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
				return RDPBitmapUpdate{}, initialState, fmt.Errorf("MultiOpaqueRect control flags=%#02x: %w", control, ErrMCSConnection)
			}
		} else if state.orderType == rdpOrderMultiPatBlt {
			const multiPatBltControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds | rdpOrderZeroBoundsDeltas
			if control&^multiPatBltControlFlags != 0 || (control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
				return RDPBitmapUpdate{}, initialState, fmt.Errorf("MultiPatBlt control flags=%#02x: %w", control, ErrMCSConnection)
			}
		} else if state.orderType == rdpOrderMultiDstBlt {
			const multiDstBltControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds | rdpOrderZeroBoundsDeltas
			if control&^multiDstBltControlFlags != 0 || (control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
				return RDPBitmapUpdate{}, initialState, fmt.Errorf("MultiDstBlt control flags=%#02x: %w", control, ErrMCSConnection)
			}
		} else if state.orderType == rdpOrderMultiScrBlt {
			const multiScrBltControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds | rdpOrderZeroBoundsDeltas
			if control&^multiScrBltControlFlags != 0 || (control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
				return RDPBitmapUpdate{}, initialState, fmt.Errorf("MultiScrBlt control flags=%#02x: %w", control, ErrMCSConnection)
			}
		} else if state.orderType == rdpOrderPolygonSC || state.orderType == rdpOrderEllipseSC {
			// SC keeps absolute geometry and its fixed seven-field profile. Only
			// shared bounds flags are added; coordinate deltas remain forbidden.
			const scControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds | rdpOrderZeroBoundsDeltas
			if control&^scControlFlags != 0 || (control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
				return RDPBitmapUpdate{}, initialState, fmt.Errorf("SC control flags=%#02x: %w", control, ErrMCSConnection)
			}
		} else if state.orderType == rdpOrderLineTo || state.orderType == rdpOrderPolyline {
			const lineControlFlags = rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds |
				rdpOrderZeroBoundsDeltas | rdpOrderZeroFieldByteMask
			if control&^lineControlFlags != 0 ||
				(control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0) {
				return RDPBitmapUpdate{}, initialState, fmt.Errorf("line control flags=%#02x type=%#02x: %w", control, state.orderType, ErrMCSConnection)
			}
		} else if control&^(rdpOrderStandard|rdpOrderTypeChange) != 0 {
			return RDPBitmapUpdate{}, initialState, fmt.Errorf("primary order control flags=%#02x type=%#02x: %w", control, state.orderType, ErrMCSConnection)
		}
		var left, top, width, height int32
		var red, green, blue byte
		var sourceX, sourceY int32
		var patternBrush *rdpCachedBrush
		var brushOriginX, brushOriginY int32
		var invertBrush bool
		var brushBackColor [4]byte
		var multiRects [][4]int32
		var linePoints [][2]uint16
		var lineColor [4]byte
		lineROP2 := rdpROP2CopyPen
		operation := rdpBitmapRectangleReplace
		switch state.orderType {
		case rdpOrderOpaqueRect:
			if len(data) < 12 || data[0] != rdpOpaqueRectFieldMask {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = data[1:]
			if control&rdpOrderBounds != 0 {
				if control&rdpOrderZeroBoundsDeltas == 0 {
					state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
					if err != nil {
						return RDPBitmapUpdate{}, initialState, ErrMCSConnection
					}
				}
			}
			if len(data) < 11 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			left = int32(int16(binary.LittleEndian.Uint16(data[0:2])))
			top = int32(int16(binary.LittleEndian.Uint16(data[2:4])))
			width = int32(int16(binary.LittleEndian.Uint16(data[4:6])))
			height = int32(int16(binary.LittleEndian.Uint16(data[6:8])))
			red, green, blue = data[8], data[9], data[10]
			data = data[11:]
			if width <= 0 || height <= 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
		case rdpOrderPolyline:
			// Strict seven-field profile: absolute start point, supported ROP2,
			// uncached solid brush, RGB pen color and bounded delta points.
			fieldFlags, rest, flagsErr := readRDPPrimaryFieldFlags(data, 7, control)
			if flagsErr != nil || fieldFlags != 0x7f {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = rest
			if control&rdpOrderBounds != 0 && control&rdpOrderZeroBoundsDeltas == 0 {
				state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
				if err != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
			}
			clipBounds, hasClipBounds, clipVisible, clipErr := resolveRDPPrimaryOrderClip(control, &state, desktopWidth, desktopHeight)
			if clipErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			if len(data) < 12 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			startX := int32(int16(binary.LittleEndian.Uint16(data[0:2])))
			startY := int32(int16(binary.LittleEndian.Uint16(data[2:4])))
			if !isSupportedRDPROP2(data[4]) || binary.LittleEndian.Uint16(data[5:7]) != 0 ||
				startX < 0 || startY < 0 || startX >= int32(desktopWidth) || startY >= int32(desktopHeight) {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			lineROP2 = data[4]
			lineColor = [4]byte{data[7], data[8], data[9], 0xff}
			deltaEntries := int(data[10])
			encodedLength := int(data[11]) // cbData delimits this field; later orders may follow.
			if deltaEntries < 1 || deltaEntries > maxRDPPolylinePoints || encodedLength == 0 ||
				encodedLength > maxRDPPolylineBytes || encodedLength > len(data)-12 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			points, decodeErr := decodeRDPDeltaPoints(data[12:12+encodedLength], deltaEntries, startX, startY, desktopWidth, desktopHeight)
			if decodeErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = data[12+encodedLength:]
			previousX, previousY := startX, startY
			segmentsAdded := 0
			for _, point := range points {
				currentX, currentY := int32(point[0]), int32(point[1])
				if currentX == previousX && currentY == previousY {
					continue
				}
				segment, segmentErr := rasterizeRDPLine(previousX, previousY, currentX, currentY, desktopWidth, desktopHeight)
				if segmentErr != nil || uint64(len(segment)) > maxRDPDesktopArea-totalPixels {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
				// Charge every original segment before clipping. Invisible segments
				// still consume parser work and must not bypass the geometry budget.
				totalPixels += uint64(len(segment))
				segmentsAdded++
				if clipVisible {
					visibleSegment := segment
					if hasClipBounds {
						visibleSegment = clipRDPLinePoints(segment, clipBounds)
					}
					if len(visibleSegment) > 0 {
						if len(result.Rectangles) >= maxRDPBitmapRects {
							return RDPBitmapUpdate{}, initialState, ErrMCSConnection
						}
						first := visibleSegment[0]
						result.Rectangles = append(result.Rectangles, RDPBitmapRectangle{X: first[0], Y: first[1], Width: 1, Height: 1,
							operation: rdpBitmapRectangleLine, linePoints: visibleSegment, lineColor: lineColor, lineROP2: lineROP2})
					}
				}
				previousX, previousY = currentX, currentY
			}
			if segmentsAdded == 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			state.polylineUsed = true
			continue
		case rdpOrderPolygonSC:
			data, err = parseRDPPolygonSCOrder(data, control, &state, &result, &totalPixels, desktopWidth, desktopHeight)
			if err != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			continue
		case rdpOrderEllipseSC:
			data, err = parseRDPEllipseSCOrder(data, control, &state, &result, &totalPixels, desktopWidth, desktopHeight)
			if err != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			continue
		case rdpOrderLineTo:
			// Strict ten-field profile: transparent background, absolute
			// endpoints, R2_COPYPEN and a one-pixel solid pen. Bounds follow
			// the field flags, as required for clipped primary orders.
			fieldFlags, rest, flagsErr := readRDPPrimaryFieldFlags(data, 10, control)
			if flagsErr != nil || fieldFlags != 0x03ff {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = rest
			if control&rdpOrderBounds != 0 && control&rdpOrderZeroBoundsDeltas == 0 {
				state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
				if err != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
			}
			clipBounds, hasClipBounds, clipVisible, clipErr := resolveRDPPrimaryOrderClip(control, &state, desktopWidth, desktopHeight)
			if clipErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			if len(data) < 19 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			if binary.LittleEndian.Uint16(data[0:2]) != 1 || !isSupportedRDPROP2(data[13]) || data[14] != 0 || data[15] != 1 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			startX := int32(int16(binary.LittleEndian.Uint16(data[2:4])))
			startY := int32(int16(binary.LittleEndian.Uint16(data[4:6])))
			endX := int32(int16(binary.LittleEndian.Uint16(data[6:8])))
			endY := int32(int16(binary.LittleEndian.Uint16(data[8:10])))
			if !allZeroBytes(data[10:13]) {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			var lineErr error
			linePoints, lineErr = rasterizeRDPLine(startX, startY, endX, endY, desktopWidth, desktopHeight)
			if lineErr != nil || uint64(len(linePoints)) > maxRDPDesktopArea-totalPixels {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			// Charge the complete rasterized geometry before clipping so invisible
			// portions cannot reduce the CPU/pixel budget enforced by the parser.
			totalPixels += uint64(len(linePoints))
			if !clipVisible {
				linePoints = nil
			} else if hasClipBounds {
				linePoints = clipRDPLinePoints(linePoints, clipBounds)
			}
			lineROP2 = data[13]
			lineColor = [4]byte{data[16], data[17], data[18], 0xff}
			data = data[19:]
		case rdpOrderMultiScrBlt:
			// Strict full-field SRCCOPY profile. Bounds are decoded after the
			// field flags, exactly as for the other clipped primary orders.
			if control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			if len(data) < 2 || binary.LittleEndian.Uint16(data[:2]) != 0x01ff {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = data[2:]
			if control&rdpOrderBounds != 0 && control&rdpOrderZeroBoundsDeltas == 0 {
				state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
				if err != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
			}
			if len(data) < 16 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			left = int32(int16(binary.LittleEndian.Uint16(data[0:2])))
			top = int32(int16(binary.LittleEndian.Uint16(data[2:4])))
			width = int32(int16(binary.LittleEndian.Uint16(data[4:6])))
			height = int32(int16(binary.LittleEndian.Uint16(data[6:8])))
			if data[8] != rdpScrBltSrcCopy || width <= 0 || height <= 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			sourceX = int32(int16(binary.LittleEndian.Uint16(data[9:11])))
			sourceY = int32(int16(binary.LittleEndian.Uint16(data[11:13])))
			deltaEntries := int(data[13])
			encodedLength := int(binary.LittleEndian.Uint16(data[14:16]))
			if deltaEntries < 1 || deltaEntries > maxRDPMultiDstBltRects || encodedLength == 0 ||
				encodedLength > maxRDPMultiDstBltBytes || encodedLength > len(data)-16 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			decodedRects, decodeErr := decodeRDPMultiScrBltRectangles(data[16:16+encodedLength], deltaEntries)
			if decodeErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			multiRects = decodedRects
			operation = rdpBitmapRectangleScrCopy
			data = data[16+encodedLength:]
		case rdpOrderMultiPatBlt:
			// Strict full-field profile: four coordinates, ROP, colors, a
			// non-cached solid brush, count and bounded delta rectangles.
			if len(data) < 29 || binary.LittleEndian.Uint16(data[:2]) != 0x3fff {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = data[2:]
			if control&rdpOrderBounds != 0 && control&rdpOrderZeroBoundsDeltas == 0 {
				state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
				if err != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
			}
			// The initial size check includes the field flags but bounds are
			// variable length; re-check the complete fixed field block after them.
			if len(data) < 27 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			left = int32(int16(binary.LittleEndian.Uint16(data[0:2])))
			top = int32(int16(binary.LittleEndian.Uint16(data[2:4])))
			width = int32(int16(binary.LittleEndian.Uint16(data[4:6])))
			height = int32(int16(binary.LittleEndian.Uint16(data[6:8])))
			rop := data[8]
			// BackColor is retained for wire compatibility; the supported
			// solid-brush ROP subset consumes ForeColor only.
			red, green, blue = data[12], data[13], data[14]
			if data[15] != 0 || data[16] != 0 || data[17] != rdpPatBltSolidBrush || data[18] != 0 ||
				!allZeroBytes(data[19:26]) {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			switch rop {
			case rdpPatBltPatCopy:
				operation = rdpBitmapRectangleReplace
			case rdpPatBltPatInvert:
				operation = rdpBitmapRectanglePatInvert
			case rdpPatBltPatAnd:
				operation = rdpBitmapRectanglePatAnd
			case rdpPatBltPatOr:
				operation = rdpBitmapRectanglePatOr
			case rdpPatBltNotPatCopy:
				operation = rdpBitmapRectangleReplace
				red, green, blue = ^red, ^green, ^blue
			default:
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			deltaEntries := int(data[26])
			encodedLength := int(binary.LittleEndian.Uint16(data[27:29]))
			if deltaEntries < 1 || deltaEntries > maxRDPMultiDstBltRects || encodedLength == 0 ||
				encodedLength > maxRDPMultiDstBltBytes || encodedLength > len(data)-29 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			decodedRects, decodeErr := decodeRDPMultiDstBltRectangles(data[29:29+encodedLength], deltaEntries)
			if decodeErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			multiRects = decodedRects
			data = data[29+encodedLength:]
		case rdpOrderMultiOpaqueRect:
			// Strict full-field profile: four coordinates, RGB color, count,
			// and a bounded two-byte-length DELTA_RECTS_FIELD.
			if len(data) < 2 || binary.LittleEndian.Uint16(data[:2]) != 0x01ff {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = data[2:]
			if control&rdpOrderBounds != 0 && control&rdpOrderZeroBoundsDeltas == 0 {
				state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
				if err != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
			}
			if len(data) < 14 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			left = int32(int16(binary.LittleEndian.Uint16(data[0:2])))
			top = int32(int16(binary.LittleEndian.Uint16(data[2:4])))
			width = int32(int16(binary.LittleEndian.Uint16(data[4:6])))
			height = int32(int16(binary.LittleEndian.Uint16(data[6:8])))
			red, green, blue = data[8], data[9], data[10]
			deltaEntries := int(data[11])
			encodedLength := int(binary.LittleEndian.Uint16(data[12:14]))
			if deltaEntries < 1 || deltaEntries > maxRDPMultiDstBltRects || encodedLength == 0 ||
				encodedLength > maxRDPMultiDstBltBytes || encodedLength > len(data)-14 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			decodedRects, decodeErr := decodeRDPMultiDstBltRectangles(data[14:14+encodedLength], deltaEntries)
			if decodeErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			multiRects = decodedRects
			data = data[14+encodedLength:]
		case rdpOrderMultiDstBlt:
			// Strict full-field profile: base rectangle, destination-only ROP,
			// delta count, and a bounded VARIABLE2_FIELD containing DELTA_RECTS.
			// Bounds precede the fixed fields, as for the other clipped primary orders.
			if control&rdpOrderZeroBoundsDeltas != 0 && control&rdpOrderBounds == 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			if len(data) < 1 || data[0] != rdpMultiDstBltFieldMask {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = data[1:]
			if control&rdpOrderBounds != 0 && control&rdpOrderZeroBoundsDeltas == 0 {
				state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
				if err != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
			}
			if len(data) < 12 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			left = int32(int16(binary.LittleEndian.Uint16(data[0:2])))
			top = int32(int16(binary.LittleEndian.Uint16(data[2:4])))
			width = int32(int16(binary.LittleEndian.Uint16(data[4:6])))
			height = int32(int16(binary.LittleEndian.Uint16(data[6:8])))
			if width <= 0 || height <= 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			switch data[8] {
			case rdpDstBltBlackness:
				red, green, blue = 0, 0, 0
			case rdpDstBltWhiteness:
				red, green, blue = 0xff, 0xff, 0xff
			case rdpDstBltInvert:
				operation = rdpBitmapRectangleDstInvert
			default:
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			deltaEntries := int(data[9])
			encodedLength := int(binary.LittleEndian.Uint16(data[10:12]))
			if deltaEntries < 1 || deltaEntries > maxRDPMultiDstBltRects || encodedLength == 0 ||
				encodedLength > maxRDPMultiDstBltBytes || encodedLength > len(data)-12 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			decodedRects, decodeErr := decodeRDPMultiDstBltRectanglesForClipping(data[12:12+encodedLength], deltaEntries)
			if decodeErr != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			multiRects = decodedRects
			data = data[12+encodedLength:]
		case rdpOrderPatBlt:
			// The base profile carries coordinates, ROP, colors and BrushStyle. Optional
			// brush origins and BrushHatch are accepted only for a cached brush.
			if len(data) < 18 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			fieldMask := binary.LittleEndian.Uint16(data[:2])
			if fieldMask&rdpPatBltFieldMask != rdpPatBltFieldMask || fieldMask&^uint16(0x07ff) != 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = data[2:]
			if control&rdpOrderBounds != 0 && control&rdpOrderZeroBoundsDeltas == 0 {
				state.bounds, data, err = readRDPPrimaryBounds(data, state.bounds)
				if err != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
			}
			if len(data) < 16 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			left = int32(int16(binary.LittleEndian.Uint16(data[0:2])))
			top = int32(int16(binary.LittleEndian.Uint16(data[2:4])))
			width = int32(int16(binary.LittleEndian.Uint16(data[4:6])))
			height = int32(int16(binary.LittleEndian.Uint16(data[6:8])))
			rop := data[8]
			if width <= 0 || height <= 0 {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			backColor := [4]byte{data[9], data[10], data[11], 0xff}
			brushBackColor = backColor
			foreColor := [4]byte{data[12], data[13], data[14], 0xff}
			red, green, blue = foreColor[0], foreColor[1], foreColor[2]
			offset := 15
			if fieldMask&(1<<7) != 0 {
				if len(data) <= offset {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
				brushOriginX = int32(int8(data[offset]))
				offset++
			}
			if fieldMask&(1<<8) != 0 {
				if len(data) <= offset {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
				brushOriginY = int32(int8(data[offset]))
				offset++
			}
			if len(data) <= offset {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			brushStyle := data[offset]
			offset++
			if brushStyle == rdpPatBltSolidBrush {
				if fieldMask&(1<<10) != 0 {
					if len(data) <= offset || data[offset] != 0 {
						return RDPBitmapUpdate{}, initialState, ErrMCSConnection
					}
					offset++
				}
			} else if brushStyle&0x80 != 0 {
				if brushStyle&0x70 != 0 || fieldMask&(1<<10) == 0 || len(data) <= offset {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
				cached, brushErr := cachedRDPBrush(&state, brushStyle&0x0f, data[offset])
				if brushErr != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
				patternBrush = &cached
				offset++
			} else {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			switch rop {
			case rdpPatBltPatCopy:
				operation = rdpBitmapRectangleReplace
			case rdpPatBltPatInvert:
				operation = rdpBitmapRectanglePatInvert
			case rdpPatBltPatAnd:
				operation = rdpBitmapRectanglePatAnd
			case rdpPatBltPatOr:
				operation = rdpBitmapRectanglePatOr
			case rdpPatBltNotPatCopy:
				operation = rdpBitmapRectangleReplace
				if patternBrush == nil {
					red, green, blue = ^red, ^green, ^blue
				} else {
					invertBrush = true
				}
			default:
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			data = data[offset:]
		default:
			return RDPBitmapUpdate{}, initialState, ErrMCSConnection
		}
		rectangles := multiRects
		if state.orderType == rdpOrderLineTo {
			state.lineToUsed = true
			if len(linePoints) == 0 {
				// A valid line fully outside its clipping rectangle is a no-op;
				// its complete geometry was already charged above.
				continue
			}
			if len(result.Rectangles) >= maxRDPBitmapRects {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			first := linePoints[0]
			result.Rectangles = append(result.Rectangles, RDPBitmapRectangle{X: first[0], Y: first[1], Width: 1, Height: 1,
				operation: rdpBitmapRectangleLine, linePoints: linePoints, lineColor: lineColor, lineROP2: lineROP2})
			continue
		}
		if state.orderType != rdpOrderMultiDstBlt && state.orderType != rdpOrderMultiOpaqueRect && state.orderType != rdpOrderMultiPatBlt && state.orderType != rdpOrderMultiScrBlt {
			rectangles = [][4]int32{{left, top, width, height}}
		}
		for _, bounds := range rectangles {
			if state.orderType == rdpOrderMultiDstBlt || state.orderType == rdpOrderMultiOpaqueRect || state.orderType == rdpOrderMultiPatBlt {
				// DELTA_RECTS has already been fully decoded against the preceding
				// un-clipped rectangle. Intersect only now, preserving that delta base.
				var orderClip *[4]int32
				if control&rdpOrderBounds != 0 {
					orderClip = &state.bounds
				}
				clippedLeft, clippedTop, clippedWidth, clippedHeight, visible := clipRDPPrimaryRectangle(
					bounds[0], bounds[1], bounds[2], bounds[3], orderClip, desktopWidth, desktopHeight)
				if !visible {
					continue
				}
				bounds = [4]int32{clippedLeft, clippedTop, clippedWidth, clippedHeight}
			}
			if state.orderType == rdpOrderPatBlt || state.orderType == rdpOrderOpaqueRect {
				// ADR-0153 clips only valid in-desktop geometry. Off-desktop geometry remains
				// outside this strict profile and is rejected before any pixel allocation.
				if bounds[0] < 0 || bounds[1] < 0 || bounds[2] <= 0 || bounds[3] <= 0 ||
					bounds[0]+bounds[2] > int32(desktopWidth) || bounds[1]+bounds[3] > int32(desktopHeight) {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
				var orderClip *[4]int32
				if control&rdpOrderBounds != 0 {
					orderClip = &state.bounds
				}
				clippedLeft, clippedTop, clippedWidth, clippedHeight, visible := clipRDPPrimaryRectangle(
					bounds[0], bounds[1], bounds[2], bounds[3], orderClip, desktopWidth, desktopHeight)
				if !visible {
					continue
				}
				bounds = [4]int32{clippedLeft, clippedTop, clippedWidth, clippedHeight}
			}
			rectSourceX, rectSourceY := sourceX, sourceY
			if state.orderType == rdpOrderMultiScrBlt {
				var orderClip *[4]int32
				if control&rdpOrderBounds != 0 {
					orderClip = &state.bounds
				}
				clipped, visible := clipRDPMultiScrBltRectangle(bounds, left, top, sourceX, sourceY, orderClip, desktopWidth, desktopHeight)
				if !visible {
					continue
				}
				bounds = [4]int32{clipped[0], clipped[1], clipped[2], clipped[3]}
				rectSourceX, rectSourceY = clipped[4], clipped[5]
			}
			if err := appendRDPPrimaryRectangle(&result, &totalPixels, bounds[0], bounds[1], bounds[2], bounds[3],
				desktopWidth, desktopHeight, operation, red, green, blue, rectSourceX, rectSourceY); err != nil {
				return RDPBitmapUpdate{}, initialState, ErrMCSConnection
			}
			if patternBrush != nil {
				foreground := [4]byte{red, green, blue, 0xff}
				background := [4]byte{}
				// PatBlt BackColor is retained in the wire order; for monochrome brushes
				// it supplies the zero-bit color, while color brushes ignore both colors.
				if patternBrush.format == rdpBrushFormat1BPP {
					// BackColor is parsed from the PatBlt field block below and retained in this order's state.
					background = brushBackColor
				}
				pattern, patternErr := expandRDPBrushPattern(*patternBrush, foreground, background, bounds[0], bounds[1], bounds[2], bounds[3], brushOriginX, brushOriginY)
				if patternErr != nil {
					return RDPBitmapUpdate{}, initialState, ErrMCSConnection
				}
				if invertBrush {
					for i := 0; i < len(pattern); i += 4 {
						pattern[i], pattern[i+1], pattern[i+2] = ^pattern[i], ^pattern[i+1], ^pattern[i+2]
					}
				}
				last := &result.Rectangles[len(result.Rectangles)-1]
				clear(last.Pixels)
				last.Pixels = pattern
			}
		}
		switch state.orderType {
		case rdpOrderDstBlt:
			state.dstBltUsed = true
		case rdpOrderPatBlt, rdpOrderOpaqueRect:
			state.patBltOpaqueRectUsed = true
		case rdpOrderScrBlt:
			state.scrBltUsed = true
		case rdpOrderMultiDstBlt:
			state.multiDstBltUsed = true
		case rdpOrderMultiPatBlt:
			state.multiPatBltUsed = true
		case rdpOrderMultiScrBlt:
			state.multiScrBltUsed = true
		case rdpOrderLineTo:
			state.lineToUsed = true
		case rdpOrderMultiOpaqueRect:
			state.multiOpaqueRectUsed = true
		}
	}
	if len(data) != 0 {
		return RDPBitmapUpdate{}, initialState, ErrMCSConnection
	}
	return result, state, nil
}

// decodeRDPDeltaPoints decodes the zero-bits-prefixed DELTA_PTS_FIELD shared by
// Polyline and PolygonSC. The initial point is supplied separately; each decoded
// point accumulates signed X/Y deltas and must remain inside the desktop.
func decodeRDPDeltaPoints(encoded []byte, count int, startX, startY int32, desktopWidth, desktopHeight uint16) ([][2]uint16, error) {
	if count < 1 || count > maxRDPDeltaPoints || len(encoded) == 0 || len(encoded) > maxRDPDeltaBytes {
		return nil, ErrMCSConnection
	}
	zeroBytes := (count + 3) / 4
	if len(encoded) < zeroBytes {
		return nil, ErrMCSConnection
	}
	zeroBits := encoded[:zeroBytes]
	if count%4 != 0 {
		unusedBits := 8 - (count%4)*2
		if zeroBits[zeroBytes-1]&byte((1<<unusedBits)-1) != 0 {
			return nil, ErrMCSConnection
		}
	}
	data := encoded[zeroBytes:]
	points := make([][2]uint16, 0, count)
	x, y := startX, startY
	for i := 0; i < count; i++ {
		shift := uint(7 - (i%4)*2)
		maskX, maskY := byte(1<<shift), byte(1<<(shift-1))
		if zeroBits[i/4]&maskX == 0 {
			delta, remaining, err := readRDPPackedSignedDelta(data)
			if err != nil {
				return nil, ErrMCSConnection
			}
			x += delta
			data = remaining
		}
		if zeroBits[i/4]&maskY == 0 {
			delta, remaining, err := readRDPPackedSignedDelta(data)
			if err != nil {
				return nil, ErrMCSConnection
			}
			y += delta
			data = remaining
		}
		if x < 0 || y < 0 || x >= int32(desktopWidth) || y >= int32(desktopHeight) {
			return nil, ErrMCSConnection
		}
		points = append(points, [2]uint16{uint16(x), uint16(y)})
	}
	if len(data) != 0 {
		return nil, ErrMCSConnection
	}
	return points, nil
}

func rasterizeRDPLine(startX, startY, endX, endY int32, desktopWidth, desktopHeight uint16) ([][2]uint16, error) {
	if startX < 0 || startY < 0 || endX < 0 || endY < 0 || startX >= int32(desktopWidth) || endX >= int32(desktopWidth) ||
		startY >= int32(desktopHeight) || endY >= int32(desktopHeight) {
		return nil, ErrMCSConnection
	}
	dx, dy := absRDPInt32(endX-startX), absRDPInt32(endY-startY)
	if max(dx, dy)+1 > maxRDPLinePixels {
		return nil, ErrMCSConnection
	}
	sx, sy := int32(1), int32(1)
	if startX > endX {
		sx = -1
	}
	if startY > endY {
		sy = -1
	}
	errValue := dx - dy
	points := make([][2]uint16, 0, int(max(dx, dy))+1)
	for startX != endX || startY != endY {
		points = append(points, [2]uint16{uint16(startX), uint16(startY)})
		doubleError := 2 * errValue
		if doubleError > -dy {
			errValue -= dy
			startX += sx
		}
		if doubleError < dx {
			errValue += dx
			startY += sy
		}
	}
	if len(points) == 0 {
		return nil, ErrMCSConnection
	}
	return points, nil
}

type rdpBitmapSpan struct {
	X     uint16
	Y     uint16
	Width uint16
}

type rdpPolygonIntersection struct {
	x     float64 // Sort key; start retains exact integer pixel rounding.
	start int64   // ceil(x - 0.5), computed with integer arithmetic.
}

// rasterizeRDPPolygon converts an ALTERNATE-filled polygon into bounded
// horizontal pixel spans. Pixel centers are tested at (x+0.5, y+0.5), and
// horizontal edges are excluded so shared vertices are counted exactly once.
func rasterizeRDPPolygon(points [][2]uint16, fillMode byte, desktopWidth, desktopHeight uint16) ([]rdpBitmapSpan, [4]uint16, uint64, error) {
	var bounds [4]uint16
	if fillMode != 0x01 || len(points) < 3 || len(points) > maxRDPPolygonPoints+1 || desktopWidth == 0 || desktopHeight == 0 {
		return nil, bounds, 0, ErrMCSConnection
	}
	minX, minY := ^uint16(0), ^uint16(0)
	var maxX, maxY uint16
	for _, point := range points {
		if point[0] >= desktopWidth || point[1] >= desktopHeight {
			return nil, bounds, 0, ErrMCSConnection
		}
		minX, minY = min(minX, point[0]), min(minY, point[1])
		maxX, maxY = max(maxX, point[0]), max(maxY, point[1])
	}
	if minX == maxX || minY == maxY {
		return nil, bounds, 0, ErrMCSConnection
	}
	bounds = [4]uint16{minX, minY, maxX - minX + 1, maxY - minY + 1}
	spans := make([]rdpBitmapSpan, 0, min(int(maxY-minY)*(len(points)/2), maxRDPPolygonSpans))
	intersections := make([]rdpPolygonIntersection, 0, len(points))
	var totalPixels uint64
	for y := int64(minY); y < int64(maxY); y++ {
		scanYTwice := 2*y + 1
		intersections = intersections[:0]
		for i, first := range points {
			second := points[(i+1)%len(points)]
			y1, y2 := int64(first[1]), int64(second[1])
			dy := y2 - y1
			if dy == 0 || scanYTwice < min(2*y1, 2*y2) || scanYTwice >= max(2*y1, 2*y2) {
				continue
			}
			x1, x2 := int64(first[0]), int64(second[0])
			dx := x2 - x1
			numerator := 2*x1*dy + (scanYTwice-2*y1)*dx
			denominator := 2 * dy
			startNumerator := numerator - dy
			if denominator < 0 {
				numerator, denominator, startNumerator = -numerator, -denominator, -startNumerator
			}
			intersections = append(intersections, rdpPolygonIntersection{
				x: float64(numerator) / float64(denominator), start: ceilRDPDivision(startNumerator, denominator),
			})
		}
		if len(intersections)%2 != 0 {
			return nil, [4]uint16{}, 0, ErrMCSConnection
		}
		sort.Slice(intersections, func(i, j int) bool { return intersections[i].x < intersections[j].x })
		for i := 0; i < len(intersections); i += 2 {
			left, right := intersections[i].start, intersections[i+1].start
			if left < 0 || right > int64(desktopWidth) || right < left {
				return nil, [4]uint16{}, 0, ErrMCSConnection
			}
			if right == left {
				continue
			}
			if len(spans) >= maxRDPPolygonSpans || uint64(right-left) > maxRDPDesktopArea-totalPixels {
				return nil, [4]uint16{}, 0, ErrMCSConnection
			}
			spans = append(spans, rdpBitmapSpan{X: uint16(left), Y: uint16(y), Width: uint16(right - left)})
			totalPixels += uint64(right - left)
		}
	}
	if len(spans) == 0 || totalPixels == 0 {
		return nil, [4]uint16{}, 0, ErrMCSConnection
	}
	return spans, bounds, totalPixels, nil
}

func ceilRDPDivision(numerator, denominator int64) int64 {
	if numerator >= 0 {
		return (numerator + denominator - 1) / denominator
	}
	return numerator / denominator // Go truncates toward zero, which is ceil for negative values.
}

// rasterizeRDPEllipse rasterizes an inclusive bounding rectangle using pixel
// centers. The returned spans are bounded to the desktop and contain only the
// pixels inside the filled ellipse.
func rasterizeRDPEllipse(left, top, width, height, desktopWidth, desktopHeight uint16) ([]rdpBitmapSpan, [4]uint16, uint64, error) {
	var bounds [4]uint16
	if width == 0 || height == 0 || uint32(left)+uint32(width) > uint32(desktopWidth) ||
		uint32(top)+uint32(height) > uint32(desktopHeight) {
		return nil, bounds, 0, ErrMCSConnection
	}
	bounds = [4]uint16{left, top, width, height}
	widthSquared, heightSquared := uint64(width)*uint64(width), uint64(height)*uint64(height)
	centerXTwice := 2*int64(left) + int64(width)
	centerYTwice := 2*int64(top) + int64(height)
	spans := make([]rdpBitmapSpan, 0, int(height))
	var totalPixels uint64
	for y := int64(top); y < int64(top)+int64(height); y++ {
		deltaYTwice := 2*y + 1 - centerYTwice
		absoluteY := deltaYTwice
		if absoluteY < 0 {
			absoluteY = -absoluteY
		}
		if absoluteY >= int64(height) {
			continue
		}
		remaining := heightSquared - uint64(absoluteY)*uint64(absoluteY)
		radiusNumerator := widthSquared * remaining
		maxDeltaXTwice := sqrtRDPUint64(radiusNumerator / heightSquared)
		leftNumerator := centerXTwice - int64(maxDeltaXTwice) - 1
		rightNumerator := centerXTwice + int64(maxDeltaXTwice) - 1
		xStart := ceilRDPDivision(leftNumerator, 2)
		xEnd := rightNumerator/2 + 1
		if xStart < int64(left) || xEnd > int64(left)+int64(width) || xEnd < xStart {
			return nil, [4]uint16{}, 0, ErrMCSConnection
		}
		if xEnd == xStart {
			continue
		}
		if uint64(xEnd-xStart) > maxRDPDesktopArea-totalPixels {
			return nil, [4]uint16{}, 0, ErrMCSConnection
		}
		spans = append(spans, rdpBitmapSpan{X: uint16(xStart), Y: uint16(y), Width: uint16(xEnd - xStart)})
		totalPixels += uint64(xEnd - xStart)
	}
	if len(spans) == 0 || totalPixels == 0 {
		return nil, [4]uint16{}, 0, ErrMCSConnection
	}
	return spans, bounds, totalPixels, nil
}

func sqrtRDPUint64(value uint64) uint64 {
	root := uint64(math.Sqrt(float64(value)))
	for (root+1)*(root+1) <= value {
		root++
	}
	for root*root > value {
		root--
	}
	return root
}

func absRDPInt32(value int32) int32 {
	if value < 0 {
		return -value
	}
	return value
}

func allZeroBytes(data []byte) bool {
	for _, value := range data {
		if value != 0 {
			return false
		}
	}
	return true
}

func decodeRDPMultiDstBltRectangles(encoded []byte, count int) ([][4]int32, error) {
	return decodeRDPMultiDeltaRectangles(encoded, count, false)
}

// decodeRDPMultiDstBltRectanglesForClipping preserves signed off-desktop
// coordinates until the complete delta list has been reconstructed. It is
// deliberately separate from the strict decoder shared by MultiOpaqueRect
// and MultiPatBlt so their accepted wire profiles do not change.
func decodeRDPMultiDstBltRectanglesForClipping(encoded []byte, count int) ([][4]int32, error) {
	return decodeRDPMultiDeltaRectangles(encoded, count, true)
}

func decodeRDPMultiScrBltRectangles(encoded []byte, count int) ([][4]int32, error) {
	return decodeRDPMultiDeltaRectangles(encoded, count, true)
}

func decodeRDPMultiDeltaRectangles(encoded []byte, count int, allowOffDesktop bool) ([][4]int32, error) {
	if count < 1 || count > maxRDPMultiDstBltRects {
		return nil, ErrMCSConnection
	}
	zeroBytes := (count + 1) / 2
	if len(encoded) < zeroBytes {
		return nil, ErrMCSConnection
	}
	zeroBits := encoded[:zeroBytes]
	encoded = encoded[zeroBytes:]
	if count%2 != 0 && zeroBits[zeroBytes-1]&0x0f != 0 {
		return nil, ErrMCSConnection
	}
	rectangles := make([][4]int32, 0, count)
	var previous [4]int32
	for i := 0; i < count; i++ {
		var current [4]int32
		for component := 0; component < 4; component++ {
			bit := uint(7 - (i%2)*4 - component)
			var delta int32
			if zeroBits[i/2]&(1<<bit) == 0 {
				var err error
				delta, encoded, err = readRDPPackedSignedDelta(encoded)
				if err != nil {
					return nil, ErrMCSConnection
				}
			}
			if component < 2 {
				// Left and top are deltas from the preceding rectangle.
				current[component] = previous[component] + delta
			} else if zeroBits[i/2]&(1<<bit) != 0 {
				// An omitted width or height repeats the previous dimension.
				current[component] = previous[component]
			} else {
				// Width and height are values, not deltas.
				current[component] = delta
			}
		}
		if (!allowOffDesktop && (current[0] < 0 || current[1] < 0)) || current[2] <= 0 || current[3] <= 0 {
			return nil, ErrMCSConnection
		}
		rectangles = append(rectangles, current)
		previous = current
	}
	if len(encoded) != 0 {
		return nil, ErrMCSConnection
	}
	return rectangles, nil
}

// clipRDPMultiScrBltRectangle clips a MultiScrBlt destination against the order bounds
// and desktop, then clips the corresponding source window. All geometry is calculated
// in signed 64-bit coordinates so off-desktop deltas cannot wrap before intersection.
// The returned tuple is destination left, top, width, height, source X and source Y.
func clipRDPMultiScrBltRectangle(destination [4]int32, anchorX, anchorY, sourceX, sourceY int32,
	orderBounds *[4]int32, desktopWidth, desktopHeight uint16) ([6]int32, bool) {
	var clipped [6]int32
	left, top := int64(destination[0]), int64(destination[1])
	width, height := int64(destination[2]), int64(destination[3])
	if width <= 0 || height <= 0 || desktopWidth == 0 || desktopHeight == 0 {
		return clipped, false
	}
	right, bottom := left+width, top+height
	left, top = max(left, int64(0)), max(top, int64(0))
	right, bottom = min(right, int64(desktopWidth)), min(bottom, int64(desktopHeight))
	if orderBounds != nil {
		left, top = max(left, int64(orderBounds[0])), max(top, int64(orderBounds[1]))
		right, bottom = min(right, int64(orderBounds[2])+1), min(bottom, int64(orderBounds[3])+1)
	}
	if left >= right || top >= bottom {
		return clipped, false
	}
	srcLeft := int64(sourceX) + (left - int64(anchorX))
	srcTop := int64(sourceY) + (top - int64(anchorY))
	// Source clipping at the left/top shifts both windows by the same amount.
	if srcLeft < 0 {
		shift := -srcLeft
		left += shift
		srcLeft = 0
	}
	if srcTop < 0 {
		shift := -srcTop
		top += shift
		srcTop = 0
	}
	if left >= right || top >= bottom || srcLeft >= int64(desktopWidth) || srcTop >= int64(desktopHeight) {
		return clipped, false
	}
	right = min(right, left+int64(desktopWidth)-srcLeft)
	bottom = min(bottom, top+int64(desktopHeight)-srcTop)
	if left >= right || top >= bottom {
		return clipped, false
	}
	values := [6]int64{left, top, right - left, bottom - top, srcLeft, srcTop}
	for i, value := range values {
		if value < 0 || value > math.MaxInt32 {
			return clipped, false
		}
		clipped[i] = int32(value)
	}
	return clipped, true
}

// readRDPPackedSignedDelta decodes the signed 7-bit or 15-bit integer used by
// DELTA_RECTS_FIELD. The high bit selects the two-byte representation.
func readRDPPackedSignedDelta(data []byte) (int32, []byte, error) {
	if len(data) == 0 {
		return 0, data, ErrMCSConnection
	}
	first := data[0]
	if first&0x80 == 0 {
		value := int32(first & 0x7f)
		if value&0x40 != 0 {
			value -= 0x80
		}
		return value, data[1:], nil
	}
	if len(data) < 2 {
		return 0, data, ErrMCSConnection
	}
	value := int32(first&0x7f)<<8 | int32(data[1])
	if value&0x4000 != 0 {
		value -= 0x8000
	}
	return value, data[2:], nil
}

func appendRDPPrimaryRectangle(result *RDPBitmapUpdate, totalPixels *uint64, left, top, width, height int32,
	desktopWidth, desktopHeight uint16, operation rdpBitmapRectangleOperation, red, green, blue byte,
	sourceX, sourceY int32) error {
	if result == nil || totalPixels == nil || left < 0 || top < 0 || width <= 0 || height <= 0 ||
		left+width > int32(desktopWidth) || top+height > int32(desktopHeight) ||
		operation == rdpBitmapRectangleScrCopy && (sourceX < 0 || sourceY < 0 ||
			sourceX+width > int32(desktopWidth) || sourceY+height > int32(desktopHeight)) ||
		len(result.Rectangles) >= maxRDPBitmapRects {
		return ErrMCSConnection
	}
	pixels := uint64(width) * uint64(height)
	if pixels > maxRDPDesktopArea || *totalPixels > maxRDPDesktopArea-pixels || pixels > uint64(int(^uint(0)>>1))/4 {
		return ErrMCSConnection
	}
	*totalPixels += pixels
	var rgba []byte
	if operation == rdpBitmapRectangleReplace || operation == rdpBitmapRectanglePatInvert ||
		operation == rdpBitmapRectanglePatAnd || operation == rdpBitmapRectanglePatOr {
		rgba = make([]byte, int(pixels)*4)
		for offset := 0; offset < len(rgba); offset += 4 {
			rgba[offset], rgba[offset+1], rgba[offset+2], rgba[offset+3] = red, green, blue, 0xff
		}
	}
	result.Rectangles = append(result.Rectangles, RDPBitmapRectangle{
		X: uint16(left), Y: uint16(top), Width: uint16(width), Height: uint16(height), Pixels: rgba,
		operation: operation, sourceX: uint16(sourceX), sourceY: uint16(sourceY),
	})
	return nil
}

// parseRDPBitmapUpdateData decodes the shared bitmap-update body used by both
// slow-path TS_UPDATE and fast-path TS_FP_UPDATE_BITMAP.
func parseRDPBitmapUpdateData(payload []byte, desktopWidth, desktopHeight uint16) (RDPBitmapUpdate, error) {
	return parseRDPBitmapUpdateDataAt(payload, desktopWidth, desktopHeight, 32)
}

// parseRDPBitmapUpdateDataAt decodes TS_UPDATE_BITMAP_DATA for a session of sessionBPP (15, 16 or
// 32, ADR-0086): every rectangle carries that depth. A bitmap may be wider or taller than its
// destination (Windows pads widths to four pixels): only the destination, its top-left part, is kept.
func parseRDPBitmapUpdateDataAt(payload []byte, desktopWidth, desktopHeight, sessionBPP uint16) (RDPBitmapUpdate, error) {
	var result RDPBitmapUpdate
	if sessionBPP != 15 && sessionBPP != 16 && sessionBPP != 32 {
		return result, ErrMCSConnection
	}
	if len(payload) < 2 || desktopWidth == 0 || desktopHeight == 0 ||
		uint64(desktopWidth)*uint64(desktopHeight) > maxRDPDesktopArea {
		return result, ErrMCSConnection
	}
	count := int(binary.LittleEndian.Uint16(payload[:2]))
	// A rectangle takes 18 header bytes and at least one of data: no more fit than the payload holds.
	if count == 0 || count > maxRDPBitmapUpdateRects || count > (len(payload)-2)/19 {
		return RDPBitmapUpdate{}, ErrMCSConnection
	}
	payload = payload[2:]
	result.Rectangles = make([]RDPBitmapRectangle, 0, count)
	var totalPixels uint64
	for i := 0; i < count; i++ {
		if len(payload) < 18 {
			return RDPBitmapUpdate{}, ErrMCSConnection
		}
		left := binary.LittleEndian.Uint16(payload[0:2])
		top := binary.LittleEndian.Uint16(payload[2:4])
		right := binary.LittleEndian.Uint16(payload[4:6])
		bottom := binary.LittleEndian.Uint16(payload[6:8])
		width := binary.LittleEndian.Uint16(payload[8:10])
		height := binary.LittleEndian.Uint16(payload[10:12])
		bpp := binary.LittleEndian.Uint16(payload[12:14])
		flags := binary.LittleEndian.Uint16(payload[14:16])
		bitmapLength := int(binary.LittleEndian.Uint16(payload[16:18]))
		payload = payload[18:]
		// Each refusal names its rectangle and its rule (CI of PR #157, Windows Server 2019: an update
		// of 428 rectangles refused after a resize, and which one, and why, was not said).
		refuse := func(rule string) (RDPBitmapUpdate, error) {
			return RDPBitmapUpdate{}, fmt.Errorf("%w: rectangle %d of %d (dest %d,%d-%d,%d, bitmap %dx%d, %d bpp, flags 0x%04x, %d bytes): %s",
				ErrMCSConnection, i, count, left, top, right, bottom, width, height, bpp, flags, bitmapLength, rule)
		}
		if width == 0 || height == 0 || bpp != sessionBPP || (flags != 0 && flags != rdpBitmapCompressed && flags != rdpBitmapCompressed|rdpBitmapNoCompHdr) || bitmapLength == 0 || bitmapLength > len(payload) ||
			right < left || bottom < top {
			return refuse("its header")
		}
		destWidth, destHeight := right-left+1, bottom-top+1
		// The bitmap may be wider than its destination by the padding to four pixels, and no more;
		// it is exactly as tall. A larger one would make the client decode what it never shows.
		if destWidth > width || uint32(width) > (uint32(destWidth)+3)&^3 || destHeight != height {
			return refuse("a bitmap of another size than its destination")
		}
		// A tile wholly off the desktop shows nothing: it is passed over, its header checked, its
		// pixels neither decoded nor drawn (CI of PR #157: Windows Server 2019, shrunk from 1102 to 970
		// wide, still sent tiles of the old width, at 1024 and beyond).
		if left >= desktopWidth || top >= desktopHeight {
			payload = payload[bitmapLength:]
			continue
		}
		// A tile starts on the desktop; it may go past its right or bottom edge by less than a tile,
		// and only what is on the desktop is kept, as a client clips (CI of PR #157: Windows Server
		// 2019 sends whole 64 x 64 tiles at the edges of a desktop that is not a multiple of 64).
		if uint32(left)+uint32(destWidth) >= uint32(desktopWidth)+rdpBitmapEdgeOverhang ||
			uint32(top)+uint32(destHeight) >= uint32(desktopHeight)+rdpBitmapEdgeOverhang {
			return refuse(fmt.Sprintf("a destination outside the %dx%d desktop", desktopWidth, desktopHeight))
		}
		visibleWidth, visibleHeight := min(destWidth, desktopWidth-left), min(destHeight, desktopHeight-top)
		pixels := uint64(width) * uint64(height)
		if pixels > maxRDPDesktopArea || totalPixels > maxRDPDesktopArea-pixels {
			return RDPBitmapUpdate{}, ErrMCSConnection
		}
		totalPixels += pixels
		var decoded []byte
		switch {
		case sessionBPP != 32:
			var decodeErr error
			if flags == 0 {
				decoded, decodeErr = decodeRDPBitmapRaw16(payload[:bitmapLength], int(width), int(height), sessionBPP)
			} else {
				decoded, decodeErr = decodeRDPBitmapRLE16(payload[:bitmapLength], int(width), int(height), sessionBPP, flags&rdpBitmapNoCompHdr == 0)
			}
			if decodeErr != nil {
				return RDPBitmapUpdate{}, ErrMCSConnection
			}
		case flags == 0:
			if pixels*4 != uint64(bitmapLength) {
				return RDPBitmapUpdate{}, ErrMCSConnection
			}
			decoded = decodeRDPBitmapRaw(payload, int(width), int(height))
		default:
			var decodeErr error
			if flags&rdpBitmapNoCompHdr != 0 {
				decoded, decodeErr = decodeRDP6Bitmap(payload[:bitmapLength], int(width), int(height))
			} else {
				decoded, decodeErr = decodeRDP6BitmapWithHeader(payload[:bitmapLength], int(width), int(height))
			}
			if decodeErr != nil {
				return RDPBitmapUpdate{}, ErrMCSConnection
			}
		}
		decoded = cropRDPBitmap(decoded, int(width), int(visibleWidth), int(visibleHeight))
		result.Rectangles = append(result.Rectangles, RDPBitmapRectangle{X: left, Y: top, Width: visibleWidth, Height: visibleHeight, Pixels: decoded})
		payload = payload[bitmapLength:]
	}
	if len(payload) != 0 {
		return RDPBitmapUpdate{}, ErrMCSConnection
	}
	return result, nil
}

// shareDataType is the pduType2 of a Share Data PDU, 0 when it is too short to say.
func shareDataType(data []byte) byte {
	if len(data) < 15 {
		return 0
	}
	return data[14]
}

// cropRDPBitmap keeps the top-left destWidth x destHeight pixels of a top-down RGBA bitmap.
func cropRDPBitmap(rgba []byte, width, destWidth, destHeight int) []byte {
	if destWidth == width && len(rgba) == width*destHeight*4 {
		return rgba
	}
	out := make([]byte, destWidth*destHeight*4)
	for y := 0; y < destHeight; y++ {
		copy(out[y*destWidth*4:(y+1)*destWidth*4], rgba[y*width*4:y*width*4+destWidth*4])
	}
	clear(rgba)
	return out
}

// parseRDPFastPathOrdersUpdateAt adapts the Fast-Path TS_FP_UPDATE_ORDERS body (numberOrders,
// orderData) to the shared primary/secondary order decoder. Unlike slow-path TS_UPDATE_ORDERS,
// Fast-Path has no two padding fields; the drawing-order grammar and per-share state are identical.
func parseRDPFastPathOrdersUpdateAt(data []byte, desktopWidth, desktopHeight, sessionBPP uint16, state rdpPrimaryOrderState) (RDPBitmapUpdate, rdpPrimaryOrderState, error) {
	if len(data) < 2 {
		return RDPBitmapUpdate{}, state, ErrMCSConnection
	}
	orderCount := binary.LittleEndian.Uint16(data[:2])
	if orderCount == 0 || orderCount > maxRDPPrimaryOrders {
		return RDPBitmapUpdate{}, state, ErrMCSConnection
	}
	slowPathData := make([]byte, 6+len(data)-2)
	binary.LittleEndian.PutUint16(slowPathData[2:4], orderCount)
	copy(slowPathData[6:], data[2:])
	update, nextState, err := parseRDPOrdersUpdateDataAt(slowPathData, desktopWidth, desktopHeight, sessionBPP, state)
	clear(slowPathData)
	return update, nextState, err
}

const (
	rdpFastPathUpdateOrders = byte(0)
	rdpFastPathUpdateBitmap = byte(1)
	maxRDPFastPathPacket    = 0x7fff
)

// parseRDPFastPathBitmapUpdate accepts one unencrypted, unfragmented bitmap
// update. TLS is the security layer; fast-path RDP encryption and compression
// remain deliberately unsupported.
func parseRDPFastPathBitmapUpdate(packet []byte, desktopWidth, desktopHeight uint16) (RDPBitmapUpdate, error) {
	return parseRDPFastPathBitmapUpdateAt(packet, desktopWidth, desktopHeight, 32)
}

func parseRDPFastPathBitmapUpdateAt(packet []byte, desktopWidth, desktopHeight, sessionBPP uint16) (RDPBitmapUpdate, error) {
	var empty RDPBitmapUpdate
	if len(packet) < 4 || len(packet) > maxRDPFastPathPacket || packet[0] != 0 {
		return empty, ErrMCSConnection
	}
	offset := 2
	packetLength := int(packet[1])
	if packet[1]&0x80 != 0 {
		if len(packet) < 3 {
			return empty, ErrMCSConnection
		}
		packetLength = int(packet[1]&0x7f)<<8 | int(packet[2])
		offset++
	}
	if packetLength != len(packet) || packetLength < offset+4 {
		return empty, ErrMCSConnection
	}

	// This profile accepts exactly one bitmap update per Fast-Path PDU.
	// Other update types, compression and fragment sequences are not negotiated.
	updateHeader := packet[offset]
	if updateHeader&0x0f != rdpFastPathUpdateBitmap ||
		(updateHeader>>4)&0x03 != 0 || updateHeader>>6 != 0 {
		return empty, ErrMCSConnection
	}
	size := int(binary.LittleEndian.Uint16(packet[offset+1 : offset+3]))
	data := packet[offset+3:]
	// TS_UPDATE_BITMAP_DATA starts with its updateType, as in the slow path.
	if size < 2 || size != len(data) || binary.LittleEndian.Uint16(data[:2]) != rdpUpdateBitmap {
		return empty, ErrMCSConnection
	}
	return parseRDPBitmapUpdateDataAt(data[2:], desktopWidth, desktopHeight, sessionBPP)
}

// rdpFastPathUpdateIsIgnored recognizes the updates that show nothing in the screen stream: the
// pointer, which the operator's browser draws itself, and the frame synchronization. The list is
// closed: any other code goes on to be refused, and a fragment is not judged by its first piece.
func rdpFastPathUpdateIsIgnored(packet []byte) bool {
	offset := 2
	if len(packet) > 1 && packet[1]&0x80 != 0 {
		offset = 3
	}
	if len(packet) < offset+3 || packet[offset]>>4 != 0 {
		return false
	}
	if int(binary.LittleEndian.Uint16(packet[offset+1:offset+3])) != len(packet)-offset-3 {
		return false
	}
	switch packet[offset] & 0x0f {
	case 0x3, // synchronize
		0x5, // pointer hidden
		0x6, // pointer default
		0x8, // pointer position
		0x9, // pointer color
		0xa, // pointer cached
		0xb: // pointer new
		return true
	}
	return false
}

// rdpShareDataIsIgnored does the same for a Share Data PDU of this share that carries no graphics:
// the pointer, keyboard indicators, session information, and the reason a server gives before it
// disconnects, which closes the stream by itself.
func rdpShareDataIsIgnored(data []byte, shareID uint32) bool {
	if len(data) < 18 || int(binary.LittleEndian.Uint16(data[0:2])) != len(data) ||
		binary.LittleEndian.Uint16(data[2:4]) != rdpShareDataPDU ||
		binary.LittleEndian.Uint32(data[6:10]) != shareID || data[15] != 0 {
		return false
	}
	switch data[14] {
	case 0x1b, // pointer
		0x26, // save session info
		0x29, // set keyboard indicators
		0x2a, // set keyboard IME status
		0x2f: // set error info
		return true
	}
	return false
}

// rdpShareDataIsLogonNotification recognizes, in a Share Data PDU already found to be of this
// share, a Save Session Info that says the user logged on: INFOTYPE_LOGON (0), INFOTYPE_LOGON_LONG
// (1) or INFOTYPE_LOGON_PLAINNOTIFY (2). Extended logon information (3) is not a logon.
func rdpShareDataIsLogonNotification(data []byte) bool {
	if len(data) < 22 || data[14] != 0x26 {
		return false
	}
	return binary.LittleEndian.Uint32(data[18:22]) <= 2
}

// rdpShareDataErrorInfo reads, in a Share Data PDU already found to be of this share, the code of a
// Set Error Info PDU (MS-RDPBCGR 2.2.5.1.1): why the server is about to end the connection, for
// example ERRINFO_CLOSE_STACK_ON_DRIVER_NOT_READY (0xF). A PDU too short to hold it says nothing.
func rdpShareDataErrorInfo(data []byte) (uint32, bool) {
	if len(data) < 22 || data[14] != 0x2f {
		return 0, false
	}
	return binary.LittleEndian.Uint32(data[18:22]), true
}

// decodeRDPBitmapRaw converts bottom-up BGRX wire pixels to top-down RGBA.
func decodeRDPBitmapRaw(src []byte, width, height int) []byte {
	rowBytes := width * 4 // 32-bpp rows are already DWORD aligned.
	dst := make([]byte, width*height*4)
	for y := 0; y < height; y++ {
		srcRow := (height - 1 - y) * rowBytes
		dstRow := y * rowBytes
		for x := 0; x < width; x++ {
			s, d := srcRow+x*4, dstRow+x*4
			dst[d], dst[d+1], dst[d+2], dst[d+3] = src[s+2], src[s+1], src[s], 0xff
		}
	}
	return dst
}

// decodeRDP6BitmapWithHeader validates TS_CD_HEADER and decodes bounded RDP 6.0
// ARGB and AYCoCg profiles. AYCoCg chroma planes may be half-resolution in both
// dimensions. Planes may be raw or independently scan-line RLE encoded. Plane
// bytes are ordered A (optional), R/Y, G/Co, B/Cg in bottom-up row order;
// output is top-down RGBA.
const (
	// formatHeader, low bits first (MS-RDPEGDI 2.2.2.5.1): CLL in bits 0-2, then CS, RLE, NA.
	rdp6FormatColorLossMask     = byte(0x07)
	rdp6FormatChromaSubsampling = byte(0x08)
	rdp6FormatRLE               = byte(0x10)
	rdp6FormatNoAlpha           = byte(0x20)
	rdp6FormatReservedMask      = byte(0xc0)
)

func decodeRDP6BitmapWithHeader(data []byte, width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 || width%4 != 0 || len(data) < 9 {
		return nil, ErrMCSConnection
	}
	pixels := uint64(width) * uint64(height)
	decodedBytes := pixels * 4
	if pixels > maxRDPDesktopArea || decodedBytes > uint64(^uint16(0)) ||
		binary.LittleEndian.Uint16(data[0:2]) != 0 ||
		int(binary.LittleEndian.Uint16(data[2:4])) != len(data)-8 ||
		(int(binary.LittleEndian.Uint16(data[4:6])) != width && int(binary.LittleEndian.Uint16(data[4:6])) != width*4) ||
		uint64(binary.LittleEndian.Uint16(data[6:8])) != decodedBytes {
		return nil, ErrMCSConnection
	}
	return decodeRDP6Bitmap(data[8:], width, height)
}

// decodeRDP6Bitmap decodes the planes alone: announcing NO_BITMAP_COMPRESSION_HDR, this client does
// not depend on what bitmapLength counts when a header is present, where FreeRDP and the
// specification differ.
func decodeRDP6Bitmap(stream []byte, width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 || len(stream) == 0 {
		return nil, ErrMCSConnection
	}
	pixels := uint64(width) * uint64(height)
	decodedBytes := pixels * 4
	if pixels > maxRDPDesktopArea || decodedBytes > uint64(^uint16(0)) {
		return nil, ErrMCSConnection
	}
	format := stream[0]
	// CLL selects ARGB (zero) or AYCoCg (1..7). Chroma subsampling is
	// defined only for AYCoCg; reserved bits must always be zero.
	colorLossLevel := int(format & rdp6FormatColorLossMask)
	chromaSubsampling := format&rdp6FormatChromaSubsampling != 0
	if format&rdp6FormatReservedMask != 0 || (chromaSubsampling && colorLossLevel == 0) {
		return nil, ErrMCSConnection
	}
	noAlpha := format&rdp6FormatNoAlpha != 0
	rle := format&rdp6FormatRLE != 0
	planeCount := 4
	if noAlpha {
		planeCount = 3
	}
	fullPlaneBytes := int(pixels)
	chromaWidth, chromaHeight := (width+1)/2, (height+1)/2
	plans := make([][]byte, planeCount)
	offset := 1
	for i := range plans {
		planeWidth, planeHeight := width, height
		if chromaSubsampling && i >= planeCount-2 {
			planeWidth, planeHeight = chromaWidth, chromaHeight
		}
		planeBytes := planeWidth * planeHeight
		if rle {
			decoded, consumed, err := decodeRDP6RLEPlane(stream[offset:], planeWidth, planeHeight)
			if err != nil || consumed <= 0 || consumed > len(stream)-offset {
				return nil, ErrMCSConnection
			}
			plans[i] = decoded
			offset += consumed
			continue
		}
		if planeBytes > len(stream)-offset {
			return nil, ErrMCSConnection
		}
		plans[i] = stream[offset : offset+planeBytes]
		offset += planeBytes
	}
	// The uncompressed stream optionally carries one ignored alignment byte.
	// RLE streams end exactly after the final plane; arbitrary trailing bytes
	// would make the plane boundaries ambiguous.
	if (!rle && len(stream)-offset > 1) || (rle && offset != len(stream)) {
		return nil, ErrMCSConnection
	}
	decoded := make([]byte, int(decodedBytes))
	for i := 0; i < fullPlaneBytes; i++ {
		wireY := i / width
		dst := ((height-1-wireY)*width + i%width) * 4
		// The alpha plane, when sent, is read and bounded like the others, and not shown: a remote
		// desktop is opaque, and Windows sends its 32-bpp screen with an alpha plane of zeros
		// (ADR-0071, CI run #46: drawn as sent, the screen was transparent, and white).
		plane := 0
		if !noAlpha {
			plane = 1
		}
		decoded[dst+3] = 0xff
		chromaIndex := i
		if chromaSubsampling {
			chromaIndex = (wireY/2)*chromaWidth + (i%width)/2
		}
		first, second, third := plans[plane][i], plans[plane+1][chromaIndex], plans[plane+2][chromaIndex]
		if colorLossLevel == 0 {
			decoded[dst], decoded[dst+1], decoded[dst+2] = first, second, third
			continue
		}
		red, green, blue := decodeRDP6AYCoCg(first, second, third, colorLossLevel)
		decoded[dst], decoded[dst+1], decoded[dst+2] = red, green, blue
	}
	return decoded, nil
}

// decodeRDP6AYCoCg converts one AYCoCg sample to RGB (MS-RDPEGDI 3.1.9.1.2). A
// chroma byte holds a signed value of 8 - ColorLossLevel + 1 bits: it is shifted
// left by ColorLossLevel - 1 and only then read as a signed byte, which restores
// both its sign and half its scale; then R = Y + Co - Cg, G = Y + Cg,
// B = Y - Co - Cg, each clamped to 8 bits. FreeRDP's YCoCg conversion does the
// same, and so does NSCodec's (graphics_nscodec.go), proven against Windows.
// Read as signed before the shift, a value with its top bit set lost its sign
// from ColorLossLevel 2 on: the blue wallpaper of the CI's Windows came out
// yellow-green.
func decodeRDP6AYCoCg(y, co, cg byte, colorLossLevel int) (byte, byte, byte) {
	orange := int(int8(co << (colorLossLevel - 1)))
	greenChroma := int(int8(cg << (colorLossLevel - 1)))
	luma := int(y)
	red := luma + orange - greenChroma
	green := luma + greenChroma
	blue := luma - orange - greenChroma
	return clampRDP6Channel(red), clampRDP6Channel(green), clampRDP6Channel(blue)
}

func clampRDP6Channel(value int) byte {
	if value < 0 {
		return 0
	}
	if value > 255 {
		return 255
	}
	return byte(value)
}

// decodeRDP6RLEPlane decodes one independently encoded RDP6 color plane.
// Each scanline is a sequence of RAW/RUN segments. Rows after the first contain
// zig-zag encoded deltas from the preceding decoded row, with byte arithmetic.
// The returned consumed count lets the caller locate the next plane safely.
func decodeRDP6RLEPlane(src []byte, width, height int) ([]byte, int, error) {
	if width <= 0 || height <= 0 || uint64(width) > maxRDPDesktopArea/uint64(height) {
		return nil, 0, ErrMCSConnection
	}
	plane := make([]byte, width*height)
	offset := 0
	for y := 0; y < height; y++ {
		rowStart := y * width
		column := 0
		// A run repeats the last raw value of this line, whichever segment gave it; 0 before any.
		var value byte
		for column < width {
			if offset >= len(src) {
				return nil, 0, ErrMCSConnection
			}
			control := src[offset]
			offset++
			if control == 0 {
				return nil, 0, ErrMCSConnection
			}
			rawCount, runNibble := int(control>>4), int(control&0x0f)
			runCount := runNibble
			switch runNibble {
			case 1:
				runCount, rawCount = 16+rawCount, 0
			case 2:
				runCount, rawCount = 32+rawCount, 0
			}
			if rawCount > width-column || rawCount > len(src)-offset {
				return nil, 0, ErrMCSConnection
			}
			if rawCount > 0 {
				copy(plane[rowStart+column:rowStart+column+rawCount], src[offset:offset+rawCount])
				offset += rawCount
				column += rawCount
				value = plane[rowStart+column-1]
			}
			if runCount > width-column {
				return nil, 0, ErrMCSConnection
			}
			if runCount > 0 {
				for n := 0; n < runCount; n++ {
					plane[rowStart+column+n] = value
				}
				column += runCount
			}
			if rawCount == 0 && runCount == 0 {
				return nil, 0, ErrMCSConnection
			}
		}
		if y == 0 {
			continue
		}
		previous := plane[rowStart-width : rowStart]
		current := plane[rowStart : rowStart+width]
		for x, encoded := range current {
			var delta int
			if encoded&1 != 0 {
				delta = -(int(encoded) + 1) / 2
			} else {
				delta = int(encoded) / 2
			}
			current[x] = byte(int(previous[x]) + delta)
		}
	}
	return plane, offset, nil
}

// parseRDPBitmapUpdate validates and decodes one unsegmented MCS graphics PDU.
// The 32-bpp compressed path supports bounded RDP 6.0 ARGB and AYCoCg planes
// in raw or scan-line RLE form, including AYCoCg chroma subsampling.
// Network callers use the reassembling ReadBitmapUpdate path below.
func parseRDPBitmapUpdate(packet []byte, expectedChannelID uint16, shareID uint32, desktopWidth, desktopHeight uint16) (RDPBitmapUpdate, error) {
	userData, segmentation, err := parseRDPBitmapMCSFragment(packet, expectedChannelID)
	if err != nil || segmentation != 3 {
		return RDPBitmapUpdate{}, ErrMCSConnection
	}
	return parseRDPBitmapShareData(userData, shareID, desktopWidth, desktopHeight)
}

// countingReader counts the bytes read through it.
type countingReader struct {
	reader io.Reader
	count  *atomic.Uint64
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.count.Add(uint64(n))
	return n, err
}

// ServerBytes is the number of bytes of updates the target has sent since the connection was
// finalized, as read from TLS (record payloads, not their framing): the throughput ADR-0090 (lot A)
// measures. A reactivation's exchange is not counted.
func (s *CredSSPClientSession) ServerBytes() uint64 {
	if s == nil {
		return 0
	}
	return s.serverBytes.Load()
}

// ReadBitmapUpdate reads and decodes one complete server graphics update after
// connection finalization. It accepts bitmap updates and strict primary-order
// subsets. The packet is bounded to a larger TPKT than the handshake path.
// Any malformed or unexpected packet makes the stream terminal.
func (s *CredSSPClientSession) ReadBitmapUpdate(ctx context.Context, timeout time.Duration) (update RDPBitmapUpdate, err error) {
	if s == nil || ctx == nil || ctx.Err() != nil || timeout < 0 {
		return update, ErrMCSConnection
	}
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.mu.Lock()
	if ctx.Err() != nil || s.transport == nil || s.transport.Conn == nil || !s.connectionFinalized ||
		!s.capabilitiesExchanged || s.serverCapabilities.ShareID == 0 ||
		!s.transport.Conn.ConnectionState().HandshakeComplete {
		s.mu.Unlock()
		return update, ErrMCSConnection
	}
	transport := s.transport
	conn := transport.Conn
	// What the target sends, counted for the measurements of ADR-0090 (lot A).
	counted := countingReader{reader: conn, count: &s.serverBytes}
	ioChannelID := s.mcsResponse.IOChannelID
	var shareID uint32
	var desktopWidth, desktopHeight, sessionBPP uint16
	var orderState rdpPrimaryOrderState
	// What a reactivation changes, read again after one; s.mu is held.
	loadShare := func() {
		shareID = s.serverCapabilities.ShareID
		desktopWidth, desktopHeight = s.serverCapabilities.DesktopWidth, s.serverCapabilities.DesktopHeight
		sessionBPP = s.serverCapabilities.PreferredBitsPerPixel
		if sessionBPP == 0 {
			// Only a session built by hand has none: ExchangeCapabilities always sets a validated 15, 16
			// or 32. Without it, the depth this client asks for.
			sessionBPP = 32
		}
		orderState = s.primaryOrderState
	}
	loadShare()
	pointerShapes := s.mcsSettings.PointerShapes
	// The static channels joined (ADR-0095): their data goes to its channel, not to the screen.
	staticChannels := s.mcsResponse.StaticChannelIDs
	reactivated := false
	primaryOrdersEnabled := s.primaryOrdersEnabled
	patBltOpaqueRectEnabled := s.patBltOpaqueRectEnabled
	dstBltEnabled := s.dstBltEnabled
	memBltEnabled := s.memBltEnabled
	mem3BltEnabled := s.mem3BltEnabled
	scrBltEnabled := s.scrBltEnabled
	multiDstBltEnabled := s.multiDstBltEnabled
	multiPatBltEnabled := s.multiPatBltEnabled
	multiScrBltEnabled := s.multiScrBltEnabled
	lineToEnabled := s.lineToEnabled
	polylineEnabled := s.polylineEnabled
	polygonSCEnabled := s.polygonSCEnabled
	ellipseSCEnabled := s.ellipseSCEnabled
	polygonCBEnabled := s.polygonCBEnabled
	ellipseCBEnabled := s.ellipseCBEnabled
	multiOpaqueRectEnabled := s.multiOpaqueRectEnabled
	s.mu.Unlock()
	if timeout == 0 {
		timeout = defaultCredSSPTimeout
	}
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		s.mu.Lock()
		s.closeTransportLocked()
		s.mu.Unlock()
		return update, ErrMCSConnection
	}
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Now()) })
	defer func() {
		cancelStopped := stopCancel()
		if err != nil || ctx.Err() != nil || !cancelStopped {
			s.mu.Lock()
			s.closeTransportLocked()
			s.mu.Unlock()
			clearRDPBitmapCacheState(&orderState)
			if !errors.Is(err, ErrMCSConnection) && !errors.Is(err, ErrSessionEnded) {
				err = ErrMCSConnection // a described refusal keeps its description, an end says it is one
			}
			update = RDPBitmapUpdate{}
			return
		}
		if setErr := conn.SetReadDeadline(time.Time{}); setErr != nil || ctx.Err() != nil {
			s.mu.Lock()
			s.closeTransportLocked()
			s.mu.Unlock()
			clearRDPBitmapCacheState(&orderState)
			err = ErrMCSConnection
			update = RDPBitmapUpdate{}
			return
		}
		update.DesktopWidth, update.DesktopHeight = desktopWidth, desktopHeight
		update.Reactivated = reactivated
	}()

readUpdate:
	// What the channels sent during a finalization, first, in the order it came.
	if pending := s.takePendingChannelPacket(); pending != nil {
		_, channelErr := s.readChannelPacket(pending, staticChannels)
		clear(pending)
		if channelErr != nil {
			return RDPBitmapUpdate{}, fmt.Errorf("%w: %w", ErrMCSConnection, channelErr)
		}
		goto readUpdate
	}
	var assembled []byte
	for fragmentCount := 0; ; fragmentCount++ {
		if fragmentCount >= maxRDPBitmapFragments || ctx.Err() != nil {
			clear(assembled)
			return RDPBitmapUpdate{}, ErrMCSConnection
		}
		var packet []byte
		var readErr error
		if fragmentCount == 0 {
			var fastPath bool
			// A Fast-Path PDU is up to 0x7fff bytes (a 15-bit length): Windows fills it past
			// 16 383 (CI run #46). A TPKT stays bounded by parseRDPBitmapMCSFragment.
			packet, fastPath, readErr = readRDPServerUpdatePacket(counted, maxRDPFastPathPacket)
			if readErr == nil && fastPath {
				// One update per PDU, whole or in fragments (FIRST, NEXT..., LAST of one code),
				// reassembled to the size this client announced, then shown or ignored.
				var assembler rdpFastPathAssembler
				var code byte
				var data []byte
				for complete := false; !complete; {
					var fragmentation byte
					var piece []byte
					code, fragmentation, piece, err = splitRDPFastPathUpdate(packet)
					if err == nil {
						data, complete, err = assembler.add(code, fragmentation, piece)
					}
					if err != nil {
						described := fmt.Errorf("%w: update refused: %s: %v", ErrMCSConnection, describeRDPServerPacket(packet), err)
						clear(packet)
						return RDPBitmapUpdate{}, described
					}
					if !complete {
						clear(packet)
						var nextFastPath bool
						packet, nextFastPath, readErr = readRDPServerUpdatePacket(counted, maxRDPFastPathPacket)
						if readErr != nil || !nextFastPath || ctx.Err() != nil {
							clear(packet)
							if errors.Is(readErr, ErrMCSConnection) {
								return RDPBitmapUpdate{}, readErr
							}
							return RDPBitmapUpdate{}, fmt.Errorf("%w: a Fast-Path update interrupted mid-fragments", ErrMCSConnection)
						}
					}
				}
				if pointerShapes && rdpFastPathCodeIsPointer(code) {
					pointer, pointerErr := parseRDPFastPathPointer(code, data)
					if pointerErr != nil {
						described := fmt.Errorf("%w: pointer update refused: %s, %s", ErrRDPPointer, describeRDPServerPacket(packet), describeRDPPointerHeader(code, data))
						clear(packet)
						return RDPBitmapUpdate{}, described
					}
					clear(packet)
					return RDPBitmapUpdate{Pointer: &pointer}, nil
				}
				if rdpFastPathCodeIsIgnored(code) {
					clear(packet)
					goto readUpdate
				}
				if code == rdpFastPathUpdateOrders {
					if !primaryOrdersEnabled {
						clear(packet)
						clear(data)
						return RDPBitmapUpdate{}, ErrMCSConnection
					}
					var nextOrderState rdpPrimaryOrderState
					update, nextOrderState, err = parseRDPFastPathOrdersUpdateAt(data, desktopWidth, desktopHeight, sessionBPP, orderState)
					clear(packet)
					clear(data)
					if err != nil {
						return RDPBitmapUpdate{}, fmt.Errorf("%w: update refused: Fast-Path orders: %v", ErrMCSConnection, err)
					}
					if ctx.Err() != nil {
						clearRDPBitmapCacheState(&nextOrderState)
						return RDPBitmapUpdate{}, ErrMCSConnection
					}
					if nextOrderState.dstBltUsed && !dstBltEnabled ||
						nextOrderState.memBltUsed && !memBltEnabled ||
						nextOrderState.mem3BltUsed && !mem3BltEnabled ||
						nextOrderState.patBltOpaqueRectUsed && !patBltOpaqueRectEnabled ||
						nextOrderState.scrBltUsed && !scrBltEnabled ||
						nextOrderState.multiDstBltUsed && !multiDstBltEnabled ||
						nextOrderState.multiPatBltUsed && !multiPatBltEnabled ||
						nextOrderState.multiScrBltUsed && !multiScrBltEnabled ||
						nextOrderState.lineToUsed && !lineToEnabled ||
						nextOrderState.polylineUsed && !polylineEnabled ||
						nextOrderState.polygonSCUsed && !polygonSCEnabled ||
						nextOrderState.ellipseSCUsed && !ellipseSCEnabled ||
						nextOrderState.polygonCBUsed && !polygonCBEnabled ||
						nextOrderState.ellipseCBUsed && !ellipseCBEnabled ||
						nextOrderState.multiOpaqueRectUsed && !multiOpaqueRectEnabled {
						clearRDPBitmapCacheState(&nextOrderState)
						return RDPBitmapUpdate{}, fmt.Errorf("%w: Fast-Path order outside negotiated profile (dst=%t mem=%t mem3=%t pat=%t scr=%t multiDst=%t multiPat=%t multiScr=%t line=%t polyline=%t polygon=%t ellipse=%t polygonCB=%t ellipseCB=%t multiOpaque=%t)", ErrMCSConnection,
							nextOrderState.dstBltUsed, nextOrderState.memBltUsed, nextOrderState.mem3BltUsed,
							nextOrderState.patBltOpaqueRectUsed, nextOrderState.scrBltUsed, nextOrderState.multiDstBltUsed,
							nextOrderState.multiPatBltUsed, nextOrderState.multiScrBltUsed, nextOrderState.lineToUsed,
							nextOrderState.polylineUsed, nextOrderState.polygonSCUsed, nextOrderState.ellipseSCUsed,
							nextOrderState.polygonCBUsed, nextOrderState.ellipseCBUsed, nextOrderState.multiOpaqueRectUsed)
					}
					s.mu.Lock()
					if s.transport != transport {
						s.mu.Unlock()
						clearRDPBitmapCacheState(&nextOrderState)
						return RDPBitmapUpdate{}, ErrMCSConnection
					}
					s.primaryOrderState = nextOrderState
					orderState = nextOrderState
					s.mu.Unlock()
					if len(update.Rectangles) == 0 {
						goto readUpdate
					}
					return update, nil
				}
				// TS_UPDATE_BITMAP_DATA starts with its updateType, as in the slow path.
				if code != rdpFastPathUpdateBitmap || len(data) < 2 || binary.LittleEndian.Uint16(data[:2]) != rdpUpdateBitmap {
					described := fmt.Errorf("%w: update refused: %s", ErrMCSConnection, describeRDPServerPacket(packet))
					clear(packet)
					return RDPBitmapUpdate{}, described
				}
				update, err = parseRDPBitmapUpdateDataAt(data[2:], desktopWidth, desktopHeight, sessionBPP)
				if err == nil && len(update.Rectangles) == 0 {
					clear(packet) // nothing of it on the desktop
					goto readUpdate
				}
				if err != nil {
					// Which rectangle, against which desktop (CI of PR #157, Windows Server 2019: a
					// bitmap update refused after a resize, and the message did not say why).
					described := fmt.Errorf("%w: update refused: %s: %v; on a %dx%d desktop at %d bpp: %s", ErrMCSConnection,
						describeRDPServerPacket(packet), err, desktopWidth, desktopHeight, sessionBPP, describeRDPBitmapRectangles(data[2:]))
					clear(packet)
					return RDPBitmapUpdate{}, described
				}
				clear(packet)
				if ctx.Err() != nil {
					return RDPBitmapUpdate{}, ErrMCSConnection
				}
				return update, nil
			}
		} else {
			packet, readErr = readTPKTPacket(counted, maxRDPBitmapTPKTPacket)
		}
		if readErr != nil {
			clear(assembled)
			// What the read refused, or how it ended (rdpReadError), said.
			return RDPBitmapUpdate{}, rdpReadError("", readErr)
		}
		if fragmentCount == 0 && rdpIsDisconnectUltimatum(packet) {
			clear(packet)
			return RDPBitmapUpdate{}, ErrSessionEnded
		}
		if onChannel, channelErr := s.readChannelPacket(packet, staticChannels); channelErr != nil || onChannel {
			clear(packet)
			if channelErr != nil {
				clear(assembled)
				return RDPBitmapUpdate{}, fmt.Errorf("%w: %w", ErrMCSConnection, channelErr)
			}
			if fragmentCount == 0 {
				goto readUpdate
			}
			continue
		}
		fragment, segmentation, fragmentErr := parseRDPBitmapMCSFragment(packet, ioChannelID)
		if fragmentErr != nil {
			// Said, not bare: a reconnection to Windows ended here with nothing to go on (ADR-0071).
			described := fmt.Errorf("%w: update refused: %s", ErrMCSConnection, describeRDPServerPacket(packet))
			clear(packet)
			clear(assembled)
			return RDPBitmapUpdate{}, described
		}
		if fragmentCount == 0 && segmentation == 3 {
			assembled = append(assembled, fragment...)
			clear(packet)
			break
		}
		if fragmentCount == 0 && segmentation != 2 || fragmentCount > 0 && segmentation == 2 ||
			fragmentCount > 0 && segmentation == 3 || fragmentCount > 0 && segmentation != 0 && segmentation != 1 {
			clear(packet)
			clear(assembled)
			return RDPBitmapUpdate{}, ErrMCSConnection
		}
		if len(fragment) > maxRDPBitmapReassemblyBytes-len(assembled) {
			clear(packet)
			clear(assembled)
			return RDPBitmapUpdate{}, ErrMCSConnection
		}
		assembled = append(assembled, fragment...)
		clear(packet)
		if segmentation == 1 {
			break
		}
	}
	if rdpIsDeactivateAll(assembled) {
		err = s.reactivate(ctx, conn, assembled, deadline)
		clear(assembled)
		if err != nil {
			return RDPBitmapUpdate{}, err
		}
		s.mu.Lock()
		loadShare()
		s.mu.Unlock()
		reactivated = true
		goto readUpdate
	}
	if pointerShapes && rdpShareDataIsIgnored(assembled, shareID) && assembled[14] == rdpPDU2Pointer {
		pointer, pointerErr := parseRDPPointerPDU(assembled[18:])
		clear(assembled)
		if pointerErr != nil {
			return RDPBitmapUpdate{}, fmt.Errorf("%w: slow-path pointer update refused", ErrRDPPointer)
		}
		return RDPBitmapUpdate{Pointer: &pointer}, nil
	}
	if rdpShareDataIsIgnored(assembled, shareID) {
		if rdpShareDataIsLogonNotification(assembled) {
			s.mu.Lock()
			s.logonNotified = true
			s.mu.Unlock()
		}
		if code, ok := rdpShareDataErrorInfo(assembled); ok {
			s.mu.Lock()
			s.errorInfo, s.errorInfoReceived = code, true
			s.mu.Unlock()
		}
		clear(assembled)
		goto readUpdate
	}
	defer clear(assembled)
	if len(assembled) >= 20 && binary.LittleEndian.Uint16(assembled[18:20]) == rdpUpdateOrders && !primaryOrdersEnabled {
		return RDPBitmapUpdate{}, ErrMCSConnection
	}
	var nextOrderState rdpPrimaryOrderState
	update, nextOrderState, err = parseRDPBitmapShareDataAt(assembled, shareID, desktopWidth, desktopHeight, sessionBPP, orderState)
	if err != nil {
		return RDPBitmapUpdate{}, fmt.Errorf("%w: update refused: share data of %d bytes, pduType2 0x%02x: %v", ErrMCSConnection, len(assembled), shareDataType(assembled), err)
	}
	if len(update.Rectangles) == 0 && binary.LittleEndian.Uint16(assembled[18:20]) == rdpUpdateBitmap {
		goto readUpdate // a bitmap update with nothing of it on the desktop
	}
	if ctx.Err() != nil ||
		nextOrderState.dstBltUsed && !dstBltEnabled ||
		nextOrderState.memBltUsed && !memBltEnabled ||
		nextOrderState.mem3BltUsed && !mem3BltEnabled ||
		nextOrderState.patBltOpaqueRectUsed && !patBltOpaqueRectEnabled ||
		nextOrderState.scrBltUsed && !scrBltEnabled ||
		nextOrderState.multiDstBltUsed && !multiDstBltEnabled ||
		nextOrderState.multiPatBltUsed && !multiPatBltEnabled ||
		nextOrderState.multiScrBltUsed && !multiScrBltEnabled ||
		nextOrderState.lineToUsed && !lineToEnabled ||
		nextOrderState.polylineUsed && !polylineEnabled ||
		nextOrderState.polygonSCUsed && !polygonSCEnabled ||
		nextOrderState.ellipseSCUsed && !ellipseSCEnabled ||
		nextOrderState.polygonCBUsed && !polygonCBEnabled ||
		nextOrderState.ellipseCBUsed && !ellipseCBEnabled ||
		nextOrderState.multiOpaqueRectUsed && !multiOpaqueRectEnabled {
		return RDPBitmapUpdate{}, ErrMCSConnection
	}
	s.mu.Lock()
	if s.transport != transport {
		s.mu.Unlock()
		clearRDPBitmapCacheState(&nextOrderState)
		return RDPBitmapUpdate{}, ErrMCSConnection
	}
	s.primaryOrderState = nextOrderState
	orderState = nextOrderState
	s.mu.Unlock()
	if len(update.Rectangles) == 0 && binary.LittleEndian.Uint16(assembled[18:20]) == rdpUpdateOrders {
		// A fully clipped order or DSTCOPY changes protocol state but not the framebuffer.
		// Carry that state into the next PDU and consume it without emitting an unchanged frame.
		orderState = nextOrderState
		clear(assembled)
		goto readUpdate
	}
	return update, nil
}

// rdpIsDisconnectUltimatum recognizes an MCS Disconnect Provider Ultimatum (T.125 choice 8, its
// reason in the low bits): how a server ends a session (ADR-0071 §3, "Fin"). The whole TPKT is
// that PDU and nothing else.
func rdpIsDisconnectUltimatum(packet []byte) bool {
	// Disconnect Provider Ultimatum is the complete X.224 data TPDU followed
	// by the two-octet MCS choice/reason encoding. There is no padded payload.
	return len(packet) == 9 && packet[0] == 3 && packet[1] == 0 &&
		int(binary.BigEndian.Uint16(packet[2:4])) == len(packet) &&
		equalBytes(packet[4:7], []byte{2, 0xf0, 0x80}) &&
		packet[7]&0xfc == 0x20 && packet[8]&0x7f == 0
}

// describeRDPBitmapRectangles names the first rectangles of a TS_UPDATE_BITMAP_DATA, without their
// pixels: where each goes, its size, depth, flags and length. For a refusal's message.
func describeRDPBitmapRectangles(data []byte) string {
	if len(data) < 2 {
		return "no rectangle count"
	}
	count := int(binary.LittleEndian.Uint16(data[:2]))
	out := fmt.Sprintf("%d rectangle(s)", count)
	rest := data[2:]
	for i := 0; i < count && i < 3; i++ {
		if len(rest) < 18 {
			return out + ", cut short"
		}
		left, top := binary.LittleEndian.Uint16(rest[0:2]), binary.LittleEndian.Uint16(rest[2:4])
		right, bottom := binary.LittleEndian.Uint16(rest[4:6]), binary.LittleEndian.Uint16(rest[6:8])
		width, height := binary.LittleEndian.Uint16(rest[8:10]), binary.LittleEndian.Uint16(rest[10:12])
		bpp, flags := binary.LittleEndian.Uint16(rest[12:14]), binary.LittleEndian.Uint16(rest[14:16])
		length := int(binary.LittleEndian.Uint16(rest[16:18]))
		out += fmt.Sprintf("; [%d] dest %d,%d-%d,%d size %dx%d %d bpp flags 0x%04x length %d", i, left, top, right, bottom, width, height, bpp, flags, length)
		if len(rest) < 18+length {
			return out + ", cut short"
		}
		rest = rest[18+length:]
	}
	return out
}
