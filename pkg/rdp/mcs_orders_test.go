package rdp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"net"
	"testing"
	"time"
)

func TestParseRDPOrdersUpdateDecodesScrBltSourceCopy(t *testing.T) {
	order := mcsTestScrBltOrder(0x09, true, 3, 2, 2, 2, 0xcc, 0, 0)
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || !state.scrBltUsed {
		t.Fatalf("ScrBlt update = %+v, state=%+v", got, state)
	}
	rect := got.Rectangles[0]
	if rect.X != 3 || rect.Y != 2 || rect.Width != 2 || rect.Height != 2 ||
		rect.sourceX != 0 || rect.sourceY != 0 || len(rect.Pixels) != 0 || rect.operation != rdpBitmapRectangleScrCopy {
		t.Fatalf("ScrBlt rectangle = %+v", rect)
	}
}

func mcsTestScrBltOrder(controlFlags byte, typeChange bool, left, top, width, height int16, rop byte, sourceX, sourceY int16) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, 0x02) // TS_ENC_SCRBLT_ORDER.
	}
	out = append(out, 0x7f) // Four destination coordinates, ROP, and two source coordinates.
	for _, value := range []int16{left, top, width, height} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, rop)
	for _, value := range []int16{sourceX, sourceY} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	return out
}

func TestRasterizeRDPLineBoundedBresenham(t *testing.T) {
	cases := []struct {
		name                       string
		startX, startY, endX, endY int32
		want                       [][2]uint16
	}{
		{name: "horizontal", startX: 1, startY: 2, endX: 4, endY: 2, want: [][2]uint16{{1, 2}, {2, 2}, {3, 2}}},
		{name: "vertical", startX: 2, startY: 1, endX: 2, endY: 4, want: [][2]uint16{{2, 1}, {2, 2}, {2, 3}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := rasterizeRDPLine(test.startX, test.startY, test.endX, test.endY, 8, 8)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(test.want) {
				t.Fatalf("points = %v, want %v", got, test.want)
			}
			for i := range got {
				if got[i] != test.want[i] {
					t.Fatalf("point %d = %v, want %v", i, got[i], test.want[i])
				}
			}
		})
	}
	if _, err := rasterizeRDPLine(3, 3, 3, 3, 8, 8); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("zero-length line error = %v", err)
	}
	if _, err := rasterizeRDPLine(-1, 0, 1, 1, 8, 8); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("negative endpoint error = %v", err)
	}
	if _, err := rasterizeRDPLine(0, 0, 8, 1, 8, 8); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("outside endpoint error = %v", err)
	}
	long, err := rasterizeRDPLine(0, 0, maxRDPLinePixels-1, 0, maxRDPLinePixels, 1)
	if err != nil || len(long) != maxRDPLinePixels-1 {
		t.Fatalf("maximum line length = %d, err=%v", len(long), err)
	}
	diagonal, err := rasterizeRDPLine(0, 0, maxRDPLinePixels-1, maxRDPLinePixels-1, maxRDPLinePixels, maxRDPLinePixels)
	if err != nil || len(diagonal) != maxRDPLinePixels-1 {
		t.Fatalf("maximum diagonal length = %d, err=%v", len(diagonal), err)
	}
}

func TestDecodeRDPDeltaPoints(t *testing.T) {
	got, err := decodeRDPDeltaPoints([]byte{0x00, 2, 1, 2, 1}, 2, 1, 1, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]uint16{{3, 2}, {5, 3}}
	if len(got) != len(want) {
		t.Fatalf("points = %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("point %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestDecodeRDPDeltaPointsZeroDeltaBits(t *testing.T) {
	got, err := decodeRDPDeltaPoints([]byte{0xd0, 1}, 2, 1, 1, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]uint16{{1, 1}, {2, 1}}
	if len(got) != len(want) {
		t.Fatalf("points = %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("point %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestParseRDPOrdersUpdateDecodesPolyline(t *testing.T) {
	order := mcsTestPolylineOrder(0x09, true, 1, 1, 0x0d, 0, [3]byte{0x12, 0x34, 0x56}, 2, []byte{0x00, 2, 1, 2, 1})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.polylineUsed || state.orderType != rdpOrderPolyline || len(got.Rectangles) != 2 {
		t.Fatalf("Polyline update = %+v, state=%+v", got, state)
	}
	want := [][][2]uint16{{{1, 1}, {2, 1}}, {{3, 2}, {4, 2}}}
	for i, segment := range got.Rectangles {
		if segment.operation != rdpBitmapRectangleLine || segment.lineColor != [4]byte{0x12, 0x34, 0x56, 0xff} || len(segment.linePoints) != len(want[i]) {
			t.Fatalf("segment %d = %+v", i, segment)
		}
		for j, point := range segment.linePoints {
			if point != want[i][j] {
				t.Fatalf("segment %d point %d = %v, want %v", i, j, point, want[i][j])
			}
		}
	}
}

func TestParseRDPOrdersUpdatePolylineAppliesBoundsAfterRasterization(t *testing.T) {
	base := mcsTestPolylineOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, rdpROP2CopyPen, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 3, 0, 2, 0})
	order := mcsTestPolylineOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 3, 0, 2, 0, 4, 0, 2, 0})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || !state.polylineUsed || len(update.Rectangles) != 2 {
		t.Fatalf("clipped Polyline update=%+v state=%+v err=%v", update, state, err)
	}
	want := [][][2]uint16{{{3, 2}}, {{4, 2}}}
	for i, rectangle := range update.Rectangles {
		if len(rectangle.linePoints) != len(want[i]) || rectangle.linePoints[0] != want[i][0] {
			t.Fatalf("segment %d clipped pixels=%v want=%v", i, rectangle.linePoints, want[i])
		}
	}
}

func TestParseRDPOrdersUpdatePolylineFullyClippedIsNoOp(t *testing.T) {
	base := mcsTestPolylineOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, rdpROP2CopyPen, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 3, 0, 2, 0})
	order := mcsTestPolylineOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 0, 5, 7, 5, 7, 5, 7, 5})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || len(update.Rectangles) != 0 || !state.polylineUsed {
		t.Fatalf("fully clipped Polyline update=%+v state=%+v err=%v", update, state, err)
	}
}

func TestParseRDPOrdersUpdatePolylineDeltaAndZeroBoundsDoNotLeak(t *testing.T) {
	first := mcsTestPolylineOrderWithBounds(
		mcsTestPolylineOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, rdpROP2CopyPen, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 3, 0, 2, 0}),
		rdpOrderBounds, []byte{0x0f, 1, 0, 2, 0, 6, 0, 2, 0})
	second := mcsTestPolylineOrderWithBounds(
		mcsTestPolylineOrder(rdpOrderStandard|rdpOrderBounds, false, 1, 2, rdpROP2CopyPen, 0, [3]byte{4, 5, 6}, 2, []byte{0x00, 3, 0, 2, 0}),
		0, []byte{0x50, 1, 0xff}) // Move left +1 and right -1.
	third := mcsTestPolylineOrder(rdpOrderStandard|rdpOrderBounds|rdpOrderZeroBoundsDeltas, false, 1, 2, rdpROP2CopyPen, 0, [3]byte{7, 8, 9}, 2, []byte{0x00, 3, 0, 2, 0})
	fourth := mcsTestPolylineOrder(rdpOrderStandard, false, 1, 3, rdpROP2CopyPen, 0, [3]byte{10, 11, 12}, 2, []byte{0x00, 3, 0, 2, 0})
	orders := append(append(append(append([]byte{}, first...), second...), third...), fourth...)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(4, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || !state.polylineUsed || len(update.Rectangles) != 8 {
		t.Fatalf("Polyline bounds sequence update=%+v state=%+v err=%v", update, state, err)
	}
	if state.bounds != [4]int32{2, 2, 5, 2} {
		t.Fatalf("resolved delta bounds=%v", state.bounds)
	}
	last := update.Rectangles[len(update.Rectangles)-1].linePoints
	if len(last) != 2 || last[0] != [2]uint16{4, 3} || last[1] != [2]uint16{5, 3} {
		t.Fatalf("bounds leaked to following Polyline: %v", last)
	}
}

func TestParseRDPOrdersUpdatePolylineChargesGeometryBeforeClipping(t *testing.T) {
	const orderCount = 61
	const pointsPerOrder = 34
	zeroBits := []byte{0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x55, 0x50}
	codedPoints := append([]byte(nil), zeroBits...)
	for i := 0; i < pointsPerOrder; i++ {
		if i%2 == 0 { // +8191, encoded as a signed 15-bit delta.
			codedPoints = append(codedPoints, 0x9f, 0xff)
		} else { // -8191.
			codedPoints = append(codedPoints, 0xe0, 0x01)
		}
	}
	orders := make([]byte, 0, orderCount*100)
	for i := 0; i < orderCount; i++ {
		control := rdpOrderStandard | rdpOrderBounds
		typeChange := false
		if i == 0 {
			control |= rdpOrderTypeChange
			typeChange = true
		} else {
			control |= rdpOrderZeroBoundsDeltas
		}
		order := mcsTestPolylineOrder(control, typeChange, 0, 0, rdpROP2CopyPen, 0, [3]byte{1, 2, 3}, pointsPerOrder, codedPoints)
		if i == 0 {
			order = mcsTestPolylineOrderWithBounds(order, 0, []byte{0x0f, 0, 0, 1, 0, 0xff, 0x1f, 1, 0})
		}
		orders = append(orders, order...)
	}
	// Every source segment is 8,191 pixels but the y=0 geometry is fully
	// clipped by bounds y=1. The original geometry still exceeds the budget.
	if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(orderCount, orders, 0, 0), 8192, 2048, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("fully clipped over-budget Polyline update error=%v, want ErrMCSConnection", err)
	}
}

func TestParseRDPOrdersUpdatePolylineRejectsInvalidBoundsAndRollsBack(t *testing.T) {
	base := mcsTestPolylineOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, rdpROP2CopyPen, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 3, 0, 2, 0})
	initial := rdpPrimaryOrderState{bounds: [4]int32{1, 1, 6, 6}}
	missingFields := append([]byte(nil), base...)
	missingFields[0] |= rdpOrderZeroFieldByteBit0
	missingFields = append(missingFields[:2], missingFields[3:]...)
	cases := map[string][]byte{
		"zero bounds without bounds":   mcsTestPolylineOrder(rdpOrderStandard|rdpOrderZeroBoundsDeltas|rdpOrderTypeChange, true, 1, 2, rdpROP2CopyPen, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 3, 0, 2, 0}),
		"unknown control bit":          mcsTestPolylineOrder(0x29, true, 1, 2, rdpROP2CopyPen, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 3, 0, 2, 0}),
		"omitted required field flags": missingFields,
		"truncated bounds":             mcsTestPolylineOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 1, 0}),
		"inverted bounds":              mcsTestPolylineOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 5, 0, 1, 0, 4, 0, 3, 0}),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			_, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial)
			if !errors.Is(err, ErrMCSConnection) || state != initial {
				t.Fatalf("state=%+v err=%v; want initial state and ErrMCSConnection", state, err)
			}
		})
	}
}

func mcsTestPolylineOrderWithBounds(order []byte, controlFlags byte, encodedBounds []byte) []byte {
	out := append([]byte(nil), order...)
	prefixLength := 3 // Control byte, optional type-change byte, and field flags.
	if len(out) == 0 {
		return out
	}
	if out[0]&rdpOrderTypeChange == 0 {
		prefixLength--
	}
	if len(out) < prefixLength {
		return out
	}
	withBounds := append([]byte(nil), out[:prefixLength]...)
	withBounds[0] |= controlFlags
	withBounds = append(withBounds, encodedBounds...)
	return append(withBounds, out[prefixLength:]...)
}

func mcsTestPolylineOrder(controlFlags byte, typeChange bool, startX, startY int16, rop2 byte, brushCache uint16, penColor [3]byte, count byte, codedPoints []byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, rdpOrderPolyline)
	}
	out = append(out, 0x7f) // All seven fields present in one field-flag byte.
	for _, value := range []int16{startX, startY} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, rop2)
	var cache [2]byte
	binary.LittleEndian.PutUint16(cache[:], brushCache)
	out = append(out, cache[:]...)
	out = append(out, penColor[:]...)
	out = append(out, count, byte(len(codedPoints)))
	return append(out, codedPoints...)
}

func mcsTestDeltaPoints(count int, deltaX, deltaY byte) []byte {
	zeroBytes := (count + 3) / 4
	out := make([]byte, zeroBytes)
	for i := 0; i < count; i++ {
		out = append(out, deltaX, deltaY)
	}
	return out
}

func TestParseRDPOrdersUpdateRejectsMalformedPolyline(t *testing.T) {
	valid := mcsTestPolylineOrder(0x09, true, 1, 1, 0x0d, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 1, 1, 1, 1})
	cases := map[string][]byte{
		"wrong field mask":      func() []byte { out := append([]byte(nil), valid...); out[2] = 0x3f; return out }(),
		"unsupported ROP2":      func() []byte { out := append([]byte(nil), valid...); out[3+4] = 0x00; return out }(),
		"nonzero brush cache":   func() []byte { out := append([]byte(nil), valid...); out[4+5] = 1; return out }(),
		"zero entries":          mcsTestPolylineOrder(0x09, true, 1, 1, 0x0d, 0, [3]byte{1, 2, 3}, 0, nil),
		"too many entries":      mcsTestPolylineOrder(0x09, true, 0, 0, 0x0d, 0, [3]byte{1, 2, 3}, 35, mcsTestDeltaPoints(35, 1, 0)),
		"truncated points":      valid[:len(valid)-1],
		"trailing bytes":        append(append([]byte(nil), valid...), 0),
		"unused zero bits":      mcsTestPolylineOrder(0x09, true, 1, 1, 0x0d, 0, [3]byte{1, 2, 3}, 1, []byte{0x01}),
		"negative point":        mcsTestPolylineOrder(0x09, true, 0, 1, 0x0d, 0, [3]byte{1, 2, 3}, 1, []byte{0x00, 0x7f, 0}),
		"point outside desktop": mcsTestPolylineOrder(0x09, true, 63, 1, 0x0d, 0, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 0}),
		"delta coordinates":     mcsTestPolylineOrder(0x19, true, 1, 1, 0x0d, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 1, 1, 1, 1}),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 64, 64, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func TestParseRDPOrdersUpdateDecodesLineTo(t *testing.T) {
	order := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x12, 0x34, 0x56)
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.lineToUsed || state.orderType != rdpOrderLineTo || len(got.Rectangles) != 1 {
		t.Fatalf("LineTo update = %+v, state=%+v", got, state)
	}
	line := got.Rectangles[0]
	want := [][2]uint16{{1, 1}, {2, 1}, {3, 2}, {4, 2}}
	if line.operation != rdpBitmapRectangleLine || len(line.linePoints) != len(want) || line.lineColor != [4]byte{0x12, 0x34, 0x56, 0xff} {
		t.Fatalf("LineTo geometry = %+v", line)
	}
	for i, point := range line.linePoints {
		if point != want[i] {
			t.Fatalf("LineTo point %d = %v, want %v", i, point, want[i])
		}
	}
}

func TestParseRDPOrdersUpdateLineToAppliesBoundsAfterRasterization(t *testing.T) {
	base := mcsTestLineToOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, 6, 2, 1, 2, 3)
	order := mcsTestLineToOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 3, 0, 2, 0, 4, 0, 2, 0})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]uint16{{3, 2}, {4, 2}}
	if !state.lineToUsed || len(update.Rectangles) != 1 || len(update.Rectangles[0].linePoints) != len(want) {
		t.Fatalf("clipped LineTo update=%+v state=%+v", update, state)
	}
	for i, point := range update.Rectangles[0].linePoints {
		if point != want[i] {
			t.Fatalf("clipped pixel %d=%v want=%v", i, point, want[i])
		}
	}
}

func TestParseRDPOrdersUpdateLineToFullyClippedIsNoOp(t *testing.T) {
	base := mcsTestLineToOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, 6, 2, 1, 2, 3)
	order := mcsTestLineToOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 0, 5, 7, 5, 7, 5, 7, 5})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || len(update.Rectangles) != 0 || !state.lineToUsed {
		t.Fatalf("fully clipped LineTo update=%+v state=%+v err=%v", update, state, err)
	}
}

func TestParseRDPOrdersUpdateLineToAppliesDeltaBounds(t *testing.T) {
	first := mcsTestLineToOrderWithBounds(
		mcsTestLineToOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, 6, 2, 1, 2, 3),
		rdpOrderBounds, []byte{0x0f, 1, 0, 1, 0, 6, 0, 3, 0})
	second := mcsTestLineToOrderWithBounds(
		mcsTestLineToOrder(rdpOrderStandard|rdpOrderBounds, false, 1, 2, 6, 2, 4, 5, 6),
		0, []byte{0xf0, 1, 1, 0xff, 0xff})
	orders := append(append([]byte{}, first...), second...)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || !state.lineToUsed || len(update.Rectangles) != 2 {
		t.Fatalf("delta-bounds LineTo update=%+v state=%+v err=%v", update, state, err)
	}
	want := [][2]uint16{{2, 2}, {3, 2}, {4, 2}, {5, 2}}
	got := update.Rectangles[1].linePoints
	if len(got) != len(want) {
		t.Fatalf("delta-clipped pixels=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delta-clipped pixel %d=%v want=%v", i, got[i], want[i])
		}
	}
	if state.bounds != [4]int32{2, 2, 5, 2} {
		t.Fatalf("resolved delta bounds=%v", state.bounds)
	}
}

func TestParseRDPOrdersUpdateLineToZeroBoundsReuseAndNoImplicitInheritance(t *testing.T) {
	first := mcsTestLineToOrderWithBounds(
		mcsTestLineToOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, 6, 2, 1, 2, 3),
		rdpOrderBounds, []byte{0x0f, 2, 0, 2, 0, 3, 0, 3, 0})
	second := mcsTestLineToOrder(rdpOrderStandard|rdpOrderBounds|rdpOrderZeroBoundsDeltas, false, 1, 2, 6, 2, 4, 5, 6)
	third := mcsTestLineToOrder(rdpOrderStandard, false, 1, 3, 6, 3, 7, 8, 9)
	orders := append(append(append([]byte{}, first...), second...), third...)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(3, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || !state.lineToUsed || len(update.Rectangles) != 3 {
		t.Fatalf("LineTo bounds sequence update=%+v state=%+v err=%v", update, state, err)
	}
	if got := update.Rectangles[0].linePoints; len(got) != 2 || got[0] != [2]uint16{2, 2} || got[1] != [2]uint16{3, 2} {
		t.Fatalf("absolute bounds pixels=%v", got)
	}
	if got := update.Rectangles[1].linePoints; len(got) != 2 || got[0] != [2]uint16{2, 2} || got[1] != [2]uint16{3, 2} {
		t.Fatalf("zero-delta bounds pixels=%v", got)
	}
	if got := update.Rectangles[2].linePoints; len(got) != 5 || got[0] != [2]uint16{1, 3} || got[4] != [2]uint16{5, 3} {
		t.Fatalf("bounds leaked to following order: %v", got)
	}
}

func TestParseRDPOrdersUpdateLineToChargesGeometryBeforeClipping(t *testing.T) {
	const lineCount = 513 // 513 * 32,767 rasterized pixels exceeds maxRDPDesktopArea.
	orders := make([]byte, 0, lineCount*34)
	bounds := []byte{0x0f, 0, 0, 1, 0, 0xff, 0x7f, 1, 0} // Entirely clips the y=0 line.
	for i := 0; i < lineCount; i++ {
		control := rdpOrderStandard | rdpOrderBounds
		typeChange := false
		if i == 0 {
			control |= rdpOrderTypeChange
			typeChange = true
		}
		order := mcsTestLineToOrder(control, typeChange, 0, 0, 32767, 0, 1, 2, 3)
		orders = append(orders, mcsTestLineToOrderWithBounds(order, 0, bounds)...)
	}
	if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(lineCount, orders, 0, 0), 32768, 512, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("fully clipped over-budget LineTo update error=%v, want ErrMCSConnection", err)
	}
}

func TestParseRDPOrdersUpdateLineToRejectsInvalidBoundsControlsAndRollsBack(t *testing.T) {
	base := mcsTestLineToOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 2, 6, 2, 1, 2, 3)
	initial := rdpPrimaryOrderState{bounds: [4]int32{1, 1, 6, 6}}
	cases := map[string][]byte{
		"zero bounds without bounds": mcsTestLineToOrder(rdpOrderStandard|rdpOrderZeroBoundsDeltas|rdpOrderTypeChange, true, 1, 2, 6, 2, 1, 2, 3),
		"unknown control bit":        mcsTestLineToOrder(0x29, true, 1, 2, 6, 2, 1, 2, 3),
		"truncated bounds":           mcsTestLineToOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 1, 0}),
		"inverted bounds":            mcsTestLineToOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 5, 0, 1, 0, 4, 0, 3, 0}),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			_, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial)
			if !errors.Is(err, ErrMCSConnection) || state != initial {
				t.Fatalf("state=%+v err=%v; want initial state and ErrMCSConnection", state, err)
			}
		})
	}
}

func mcsTestLineToOrderWithBounds(order []byte, controlFlags byte, encodedBounds []byte) []byte {
	out := append([]byte(nil), order...)
	prefixLength := 3 // Control byte plus the two LineTo field-flag bytes.
	if len(out) == 0 {
		return out
	}
	if out[0]&rdpOrderTypeChange != 0 {
		prefixLength++
	}
	if len(out) < prefixLength {
		return out
	}
	withBounds := append([]byte(nil), out[:prefixLength]...)
	withBounds[0] |= controlFlags
	withBounds = append(withBounds, encodedBounds...)
	return append(withBounds, out[prefixLength:]...)
}

func mcsTestLineToOrder(controlFlags byte, typeChange bool, startX, startY, endX, endY int16, red, green, blue byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, rdpOrderLineTo)
	}
	out = append(out, 0xff, 0x03) // All ten fields present across two field-flag bytes.
	var mode [2]byte
	binary.LittleEndian.PutUint16(mode[:], 1)
	out = append(out, mode[:]...)
	for _, value := range []int16{startX, startY, endX, endY} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, 0, 0, 0, 0x0d, 0, 1, red, green, blue) // BackColor, R2_COPYPEN, solid 1px pen, PenColor.
	return out
}

func TestParseRDPOrdersUpdateRejectsMalformedLineTo(t *testing.T) {
	valid := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 1, 2, 3)
	cases := map[string][]byte{
		"wrong field mask":         func() []byte { out := append([]byte(nil), valid...); out[2] = 0xfe; return out }(),
		"opaque background mode":   func() []byte { out := append([]byte(nil), valid...); out[4] = 2; return out }(),
		"nonzero background color": func() []byte { out := append([]byte(nil), valid...); out[4+10] = 1; return out }(),
		"unsupported ROP2":         func() []byte { out := append([]byte(nil), valid...); out[4+13] = 0x00; return out }(),
		"dashed pen":               func() []byte { out := append([]byte(nil), valid...); out[4+14] = 1; return out }(),
		"wide pen":                 func() []byte { out := append([]byte(nil), valid...); out[4+15] = 2; return out }(),
		"negative start":           mcsTestLineToOrder(0x09, true, -1, 1, 5, 3, 1, 2, 3),
		"end outside desktop":      mcsTestLineToOrder(0x09, true, 1, 1, 8, 3, 1, 2, 3),
		"delta coordinates":        mcsTestLineToOrder(0x19, true, 1, 1, 5, 3, 1, 2, 3),
		"truncated":                valid[:len(valid)-1],
		"trailing bytes":           append(append([]byte(nil), valid...), 0),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func TestParseRDPOrdersUpdateDecodesMultiScrBlt(t *testing.T) {
	order := mcsTestMultiScrBltOrder(0x09, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 2, []byte{0x05, 1, 1, 2, 2, 3, 1})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiScrBltUsed || state.orderType != rdpOrderMultiScrBlt || len(got.Rectangles) != 2 {
		t.Fatalf("MultiScrBlt update = %+v, state=%+v", got, state)
	}
	want := []struct {
		bounds [4]uint16
		source [2]uint16
	}{
		{bounds: [4]uint16{1, 1, 2, 2}, source: [2]uint16{0, 0}},
		{bounds: [4]uint16{4, 1, 1, 2}, source: [2]uint16{3, 0}},
	}
	for i, rect := range got.Rectangles {
		if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != want[i].bounds || rect.operation != rdpBitmapRectangleScrCopy ||
			[2]uint16{rect.sourceX, rect.sourceY} != want[i].source {
			t.Fatalf("rectangle %d = %+v, want bounds %v and source %v", i, rect, want[i].bounds, want[i].source)
		}
	}
}

func mcsTestMultiScrBltOrder(controlFlags byte, typeChange bool, left, top, width, height int16, rop byte, sourceX, sourceY int16, count byte, deltaRects []byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, rdpOrderMultiScrBlt)
	}
	out = append(out, 0xff, 0x01) // All nine fields present across two field-flag bytes.
	for _, value := range []int16{left, top, width, height} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, rop)
	for _, value := range []int16{sourceX, sourceY} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, count)
	var length [2]byte
	binary.LittleEndian.PutUint16(length[:], uint16(len(deltaRects)))
	out = append(out, length[:]...)
	return append(out, deltaRects...)
}

func mcsTestMultiScrBltOrderWithBounds(controlFlags byte, bounds []byte, typeChange bool, left, top, width, height int16,
	rop byte, sourceX, sourceY int16, count byte, deltaRects []byte) []byte {
	order := mcsTestMultiScrBltOrder(controlFlags, typeChange, left, top, width, height, rop, sourceX, sourceY, count, deltaRects)
	if controlFlags&rdpOrderBounds == 0 || len(bounds) == 0 {
		return order
	}
	return append(append(append([]byte(nil), order[:4]...), bounds...), order[4:]...)
}

func TestParseRDPOrdersUpdateClipsMultiScrBltSourceAndDestination(t *testing.T) {
	tests := []struct {
		name                                         string
		sourceX, sourceY                             int16
		orderLeft, orderTop, orderWidth, orderHeight int16
		clip                                         []byte
		want                                         [6]uint16 // destination x,y,w,h, source x,y
	}{
		{name: "source right", sourceX: 7, orderLeft: 1, orderTop: 1, orderWidth: 2, orderHeight: 2, want: [6]uint16{1, 1, 1, 2, 7, 0}},
		{name: "source left", sourceX: -1, orderLeft: 1, orderTop: 1, orderWidth: 2, orderHeight: 2, want: [6]uint16{2, 1, 1, 2, 0, 0}},
		{name: "source bottom", sourceY: 7, orderLeft: 1, orderTop: 1, orderWidth: 2, orderHeight: 2, want: [6]uint16{1, 1, 2, 1, 0, 7}},
		{name: "source top", sourceY: -1, orderLeft: 1, orderTop: 1, orderWidth: 2, orderHeight: 2, want: [6]uint16{1, 2, 2, 1, 0, 0}},
		{name: "destination and explicit bounds", sourceX: 0, orderLeft: 1, orderTop: 1, orderWidth: 2, orderHeight: 2,
			clip: []byte{0x0f, 2, 0, 2, 0, 2, 0, 2, 0}, want: [6]uint16{2, 2, 1, 1, 1, 1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestMultiScrBltOrderWithBounds(0x09|boolByte(len(test.clip) != 0)*rdpOrderBounds, test.clip, true,
				test.orderLeft, test.orderTop, test.orderWidth, test.orderHeight, rdpScrBltSrcCopy,
				test.sourceX, test.sourceY, 1, []byte{0x00, 1, 1, 2, 2})
			update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if err != nil || len(update.Rectangles) != 1 {
				t.Fatalf("update=%+v state=%+v err=%v", update, state, err)
			}
			rect := update.Rectangles[0]
			got := [6]uint16{rect.X, rect.Y, rect.Width, rect.Height, rect.sourceX, rect.sourceY}
			if got != test.want {
				t.Fatalf("clipped rectangle=%v, want %v", got, test.want)
			}
		})
	}
}

func boolByte(value bool) byte {
	if value {
		return 1
	}
	return 0
}

func TestParseRDPOrdersUpdateMultiScrBltPreservesOriginalDeltaCoordinates(t *testing.T) {
	// First destination starts at -1 and is clipped to x=0. The next
	// rectangle's +3 delta must still be relative to the original x=-1.
	deltaRects := []byte{0x07, 0x7f, 1, 2, 2, 3}
	order := mcsTestMultiScrBltOrder(0x09, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 2, 0, 2, deltaRects)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || len(update.Rectangles) != 2 || !state.multiScrBltUsed {
		t.Fatalf("update=%+v state=%+v err=%v", update, state, err)
	}
	want := [][6]uint16{{0, 1, 1, 2, 1, 0}, {2, 1, 2, 2, 3, 0}}
	for i, rect := range update.Rectangles {
		got := [6]uint16{rect.X, rect.Y, rect.Width, rect.Height, rect.sourceX, rect.sourceY}
		if got != want[i] {
			t.Fatalf("rectangle %d = %v, want %v", i, got, want[i])
		}
	}
}

func TestParseRDPOrdersUpdateMultiScrBltFullyClippedIsNoOp(t *testing.T) {
	order := mcsTestMultiScrBltOrder(0x09, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 0x76, 1, 2, 2})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || len(update.Rectangles) != 0 || !state.multiScrBltUsed {
		t.Fatalf("fully clipped MultiScrBlt update=%+v state=%+v err=%v", update, state, err)
	}
}

func TestParseRDPOrdersUpdateMultiScrBltBoundsZeroDeltasAndRollback(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{2, 2, 4, 4}}
	zero := mcsTestMultiScrBltOrder(0x2d, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 2, 2})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, zero, 0, 0), 8, 8, initial)
	if err != nil || len(update.Rectangles) != 1 || update.Rectangles[0].X != 2 || update.Rectangles[0].Y != 2 || state.bounds != initial.bounds {
		t.Fatalf("zero bounds update=%+v state=%+v err=%v", update, state, err)
	}
	deltaBounds := mcsTestMultiScrBltOrderWithBounds(0x0d, []byte{0xf0, 1, 1, 1, 1}, true,
		2, 2, 2, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 2, 2, 2, 2})
	update, state, err = parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, deltaBounds, 0, 0), 8, 8, initial)
	if err != nil || len(update.Rectangles) != 1 || state.bounds != [4]int32{3, 3, 5, 5} ||
		[4]uint16{update.Rectangles[0].X, update.Rectangles[0].Y, update.Rectangles[0].Width, update.Rectangles[0].Height} != [4]uint16{3, 3, 1, 1} ||
		[2]uint16{update.Rectangles[0].sourceX, update.Rectangles[0].sourceY} != [2]uint16{1, 1} {
		t.Fatalf("delta bounds update=%+v state=%+v err=%v", update, state, err)
	}
	withoutBounds := mcsTestMultiScrBltOrder(0x09, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 2, 2})
	update, state, err = parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, withoutBounds, 0, 0), 8, 8, initial)
	if err != nil || len(update.Rectangles) != 1 || update.Rectangles[0].X != 1 || state.bounds != initial.bounds {
		t.Fatalf("bounds inherited without TS_BOUNDS: update=%+v state=%+v err=%v", update, state, err)
	}
	bad := mcsTestMultiScrBltOrderWithBounds(0x0d, []byte{0x0f, 5, 0, 2, 0, 4, 0, 4, 0}, true,
		1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 2, 2})
	if _, gotState, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, bad, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || gotState != initial {
		t.Fatalf("inverted bounds state=%+v err=%v; want rollback to %+v", gotState, err, initial)
	}
	invalidZero := mcsTestMultiScrBltOrder(0x29, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 2, 2})
	if _, gotState, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, invalidZero, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || gotState != initial {
		t.Fatalf("zero bounds without TS_BOUNDS state=%+v err=%v", gotState, err)
	}
}

func TestParseRDPOrdersUpdateRejectsMalformedMultiScrBlt(t *testing.T) {
	valid := mcsTestMultiScrBltOrder(0x09, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 2, 2})
	cases := map[string][]byte{
		"wrong field mask":     func() []byte { out := append([]byte(nil), valid...); out[2] = 0xfe; return out }(),
		"unsupported ROP":      mcsTestMultiScrBltOrder(0x09, true, 1, 1, 2, 2, 0x00, 0, 0, 1, []byte{0x00, 1, 1, 2, 2}),
		"zero rectangles":      mcsTestMultiScrBltOrder(0x09, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 0, nil),
		"too many rectangles":  mcsTestMultiScrBltOrder(0x09, true, 0, 0, 1, 1, rdpScrBltSrcCopy, 0, 0, 46, mcsTestMultiDstBltDeltaRects(46)),
		"truncated delta list": valid[:len(valid)-1],
		"trailing bytes":       append(append([]byte(nil), valid...), 0),
		"delta coordinates":    mcsTestMultiScrBltOrder(0x19, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 2, 2}),
		"zero width":           mcsTestMultiScrBltOrder(0x09, true, 1, 1, 0, 2, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 2, 2}),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func TestParseRDPOrdersUpdateDecodesMultiPatBlt(t *testing.T) {
	order := mcsTestMultiPatBltOrder(0x09, true, 0, 0, 2, 2, rdpPatBltPatCopy,
		[3]byte{0x01, 0x02, 0x03}, [3]byte{0x12, 0x34, 0x56}, 2, []byte{0x05, 1, 1, 2, 2, 3, 1})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 16, 16, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiPatBltUsed || state.orderType != rdpOrderMultiPatBlt || len(got.Rectangles) != 2 {
		t.Fatalf("MultiPatBlt update = %+v, state=%+v", got, state)
	}
	want := [][4]uint16{{1, 1, 2, 2}, {4, 1, 1, 2}}
	for i, rect := range got.Rectangles {
		if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != want[i] || rect.operation != rdpBitmapRectangleReplace {
			t.Fatalf("rectangle %d = %+v, want bounds %v and PATCOPY", i, rect, want[i])
		}
		for offset := 0; offset < len(rect.Pixels); offset += 4 {
			if !bytes.Equal(rect.Pixels[offset:offset+4], []byte{0x12, 0x34, 0x56, 0xff}) {
				t.Fatalf("rectangle %d pixel = %x", i, rect.Pixels[offset:offset+4])
			}
		}
	}
}

func mcsTestMultiPatBltOrder(controlFlags byte, typeChange bool, left, top, width, height int16, rop byte, back, fore [3]byte, count byte, deltaRects []byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, rdpOrderMultiPatBlt)
	}
	out = append(out, 0xff, 0x3f) // All fourteen fields present across two field-flag bytes.
	for _, value := range []int16{left, top, width, height} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, rop)
	out = append(out, back[:]...)
	out = append(out, fore[:]...)
	out = append(out, 0, 0, rdpPatBltSolidBrush, 0) // Brush origin, solid style, hatch.
	out = append(out, make([]byte, 7)...)
	out = append(out, count)
	var length [2]byte
	binary.LittleEndian.PutUint16(length[:], uint16(len(deltaRects)))
	out = append(out, length[:]...)
	return append(out, deltaRects...)
}

func mcsTestMultiPatBltOrderWithBounds(controlFlags byte, bounds []byte, typeChange bool, left, top, width, height int16, rop byte, back, fore [3]byte, count byte, deltaRects []byte) []byte {
	order := mcsTestMultiPatBltOrder(controlFlags, typeChange, left, top, width, height, rop, back, fore, count, deltaRects)
	if controlFlags&rdpOrderBounds == 0 {
		return order
	}
	return append(append(append([]byte(nil), order[:4]...), bounds...), order[4:]...)
}

func TestParseRDPOrdersUpdateClipsMultiPatBltAfterDeltaDecode(t *testing.T) {
	// The second rectangle is outside the clip. The third rectangle's origin
	// is relative to that original, unclipped second rectangle.
	order := mcsTestMultiPatBltOrderWithBounds(0x0d, []byte{0x0f, 2, 0, 2, 0, 4, 0, 4, 0}, true,
		0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{0xaa, 0xbb, 0xcc}, [3]byte{0x12, 0x34, 0x56},
		3, []byte{0x05, 0x10, 1, 1, 2, 2, 4, 1, 0x7d, 3, 2})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiPatBltUsed || len(got.Rectangles) != 2 || state.bounds != [4]int32{2, 2, 4, 4} {
		t.Fatalf("clipped MultiPatBlt = %+v, state=%+v", got, state)
	}
	want := [][4]uint16{{2, 2, 1, 1}, {2, 4, 2, 1}}
	for i, rect := range got.Rectangles {
		if actual := [4]uint16{rect.X, rect.Y, rect.Width, rect.Height}; actual != want[i] {
			t.Fatalf("rectangle %d = %v, want %v", i, actual, want[i])
		}
		if rect.operation != rdpBitmapRectangleReplace || len(rect.Pixels) != int(rect.Width)*int(rect.Height)*4 {
			t.Fatalf("rectangle %d operation/pixels = %+v", i, rect)
		}
		for offset := 0; offset < len(rect.Pixels); offset += 4 {
			if !bytes.Equal(rect.Pixels[offset:offset+4], []byte{0x12, 0x34, 0x56, 0xff}) {
				t.Fatalf("rectangle %d pixel = %x", i, rect.Pixels[offset:offset+4])
			}
		}
	}
}

func TestParseRDPOrdersUpdateMultiPatBltBoundsZeroAndNoInheritance(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{2, 2, 4, 4}}
	zeroBounds := mcsTestMultiPatBltOrder(0x2d, true, 0, 0, 2, 2, rdpPatBltPatCopy,
		[3]byte{}, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 1, 2, 2})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, zeroBounds, 0, 0), 8, 8, initial)
	if err != nil || len(got.Rectangles) != 1 || got.Rectangles[0].X != 2 || got.Rectangles[0].Y != 2 || state.bounds != initial.bounds {
		t.Fatalf("zero bounds result=%+v state=%+v err=%v", got, state, err)
	}

	withoutBounds := mcsTestMultiPatBltOrder(0x09, true, 0, 0, 2, 2, rdpPatBltPatCopy,
		[3]byte{}, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 1, 2, 2})
	got, state, err = parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, withoutBounds, 0, 0), 8, 8, initial)
	if err != nil || len(got.Rectangles) != 1 || got.Rectangles[0].X != 1 || got.Rectangles[0].Y != 1 || state.bounds != initial.bounds {
		t.Fatalf("MultiPatBlt inherited bounds: result=%+v state=%+v err=%v", got, state, err)
	}
}

func TestParseRDPOrdersUpdateMultiPatBltDeltaBounds(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{2, 2, 4, 4}}
	order := mcsTestMultiPatBltOrderWithBounds(0x0d, []byte{0xf0, 1, 1, 1, 1}, true,
		0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{0x11, 0x22, 0x33},
		1, []byte{0x00, 1, 1, 4, 4})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	if state.bounds != [4]int32{3, 3, 5, 5} || len(got.Rectangles) != 1 {
		t.Fatalf("delta bounds result=%+v state=%+v", got, state)
	}
	if rect := got.Rectangles[0]; [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != [4]uint16{3, 3, 2, 2} {
		t.Fatalf("clipped rectangle = %+v, want 2x2 at 3,3", rect)
	}
}

func TestParseRDPOrdersUpdateMultiPatBltClipsBeforeRasterAllocation(t *testing.T) {
	// A large rectangle intersects the desktop in one pixel. Only that pixel
	// may be materialized; the encoded rectangle remains fully budgeted input.
	order := mcsTestMultiPatBltOrder(0x09, true, 0, 0, 1, 1, rdpPatBltPatCopy,
		[3]byte{}, [3]byte{0x11, 0x22, 0x33}, 1, []byte{0x00, 7, 7, 0xbf, 0xff, 0xbf, 0xff})
	got, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 {
		t.Fatalf("visible rectangles = %+v, want one", got.Rectangles)
	}
	rect := got.Rectangles[0]
	if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != [4]uint16{7, 7, 1, 1} || len(rect.Pixels) != 4 {
		t.Fatalf("clipped large rectangle = %+v, want 1x1 at 7,7", rect)
	}
}

func TestParseRDPOrdersUpdateMultiPatBltBoundsRollbackAndInvisibleNoop(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{1, 1, 6, 6}}
	validBounds := []byte{0x0f, 1, 0, 1, 0, 6, 0, 6, 0}
	validBoundedOrder := mcsTestMultiPatBltOrderWithBounds(0x0d, validBounds, true,
		0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 1, 2, 2})
	truncatedFields := append([]byte(nil), validBoundedOrder[:4+len(validBounds)+18]...)
	truncatedDeltaList := append([]byte(nil), validBoundedOrder[:len(validBoundedOrder)-1]...)
	invalidOrders := map[string][]byte{
		"inverted bounds": mcsTestMultiPatBltOrderWithBounds(0x0d, []byte{0x0f, 5, 0, 2, 0, 4, 0, 4, 0}, true,
			0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 1, 2, 2}),
		"truncated bounds": mcsTestMultiPatBltOrderWithBounds(0x0d, []byte{0x0f, 2, 0}, true,
			0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 1, 2, 2}),
		"truncated fixed fields after bounds": truncatedFields,
		"truncated delta list after bounds":   truncatedDeltaList,
		"zero bounds without bounds flag": mcsTestMultiPatBltOrder(0x29, true, 0, 0, 2, 2, rdpPatBltPatCopy,
			[3]byte{}, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 1, 2, 2}),
	}
	for name, order := range invalidOrders {
		t.Run(name, func(t *testing.T) {
			if _, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || state != initial {
				t.Fatalf("state=%+v err=%v, want rollback to %+v", state, err, initial)
			}
		})
	}

	invisible := mcsTestMultiPatBltOrder(0x09, true, 0, 0, 1, 1, rdpPatBltPatCopy,
		[3]byte{}, [3]byte{1, 2, 3}, 1, []byte{0x00, 10, 10, 1, 1})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, invisible, 0, 0), 8, 8, initial)
	if err != nil || len(got.Rectangles) != 0 || !state.multiPatBltUsed {
		t.Fatalf("invisible MultiPatBlt result=%+v state=%+v err=%v", got, state, err)
	}
}

func TestParseRDPOrdersUpdateMapsMultiPatBltRasterOperations(t *testing.T) {
	cases := []struct {
		name          string
		rop           byte
		wantOperation rdpBitmapRectangleOperation
		wantColor     [3]byte
	}{
		{name: "PATCOPY", rop: rdpPatBltPatCopy, wantOperation: rdpBitmapRectangleReplace, wantColor: [3]byte{0x12, 0x34, 0x56}},
		{name: "PATINVERT", rop: rdpPatBltPatInvert, wantOperation: rdpBitmapRectanglePatInvert, wantColor: [3]byte{0x12, 0x34, 0x56}},
		{name: "PATAND", rop: rdpPatBltPatAnd, wantOperation: rdpBitmapRectanglePatAnd, wantColor: [3]byte{0x12, 0x34, 0x56}},
		{name: "PATOR", rop: rdpPatBltPatOr, wantOperation: rdpBitmapRectanglePatOr, wantColor: [3]byte{0x12, 0x34, 0x56}},
		{name: "NOTPATCOPY", rop: rdpPatBltNotPatCopy, wantOperation: rdpBitmapRectangleReplace, wantColor: [3]byte{0xed, 0xcb, 0xa9}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestMultiPatBltOrder(0x09, true, 0, 0, 1, 1, test.rop, [3]byte{0xaa, 0xbb, 0xcc}, [3]byte{0x12, 0x34, 0x56}, 1, []byte{0x00, 0, 0, 1, 1})
			update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 4, 4, rdpPrimaryOrderState{})
			if err != nil {
				t.Fatal(err)
			}
			if !state.multiPatBltUsed || len(update.Rectangles) != 1 {
				t.Fatalf("update = %+v, state=%+v", update, state)
			}
			rect := update.Rectangles[0]
			if rect.operation != test.wantOperation || !bytes.Equal(rect.Pixels, []byte{test.wantColor[0], test.wantColor[1], test.wantColor[2], 0xff}) {
				t.Fatalf("rectangle = %+v, want operation %v and color %x", rect, test.wantOperation, test.wantColor)
			}
		})
	}
}

func TestParseRDPOrdersUpdateRejectsMalformedMultiPatBlt(t *testing.T) {
	valid := mcsTestMultiPatBltOrder(0x09, true, 0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 1, []byte{0x00, 1, 1, 1, 1})
	cases := map[string][]byte{
		"wrong field mask":     func() []byte { out := append([]byte(nil), valid...); out[2] = 0xfe; return out }(),
		"unsupported ROP":      mcsTestMultiPatBltOrder(0x09, true, 0, 0, 2, 2, 0xcc, [3]byte{}, [3]byte{4, 5, 6}, 1, []byte{0x00, 1, 1, 1, 1}),
		"nonzero brush origin": func() []byte { out := append([]byte(nil), valid...); out[4+15] = 1; return out }(),
		"pattern brush":        func() []byte { out := append([]byte(nil), valid...); out[4+17] = 1; return out }(),
		"nonzero hatch":        func() []byte { out := append([]byte(nil), valid...); out[4+18] = 1; return out }(),
		"nonzero brush extra":  func() []byte { out := append([]byte(nil), valid...); out[4+19] = 1; return out }(),
		"zero rectangles":      mcsTestMultiPatBltOrder(0x09, true, 0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{4, 5, 6}, 0, nil),
		"too many rectangles":  mcsTestMultiPatBltOrder(0x09, true, 0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{4, 5, 6}, 46, mcsTestMultiDstBltDeltaRects(46)),
		"truncated delta list": valid[:len(valid)-1],
		"trailing bytes":       append(append([]byte(nil), valid...), 0),
		"delta coordinates":    mcsTestMultiPatBltOrder(0x19, true, 0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{4, 5, 6}, 1, []byte{0x00, 1, 1, 1, 1}),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func TestParseRDPOrdersUpdateDecodesMultiOpaqueRect(t *testing.T) {
	order := mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 2, 2, 0x12, 0x34, 0x56,
		2, []byte{0x05, 1, 1, 2, 2, 3, 1})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 16, 16, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiOpaqueRectUsed || state.orderType != rdpOrderMultiOpaqueRect || len(got.Rectangles) != 2 {
		t.Fatalf("MultiOpaqueRect update = %+v, state=%+v", got, state)
	}
	want := [][4]uint16{{1, 1, 2, 2}, {4, 1, 1, 2}}
	for i, rect := range got.Rectangles {
		if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != want[i] || len(rect.Pixels) != int(rect.Width)*int(rect.Height)*4 {
			t.Fatalf("rectangle %d = %+v, want bounds %v and opaque pixels", i, rect, want[i])
		}
		for offset := 0; offset < len(rect.Pixels); offset += 4 {
			if !bytes.Equal(rect.Pixels[offset:offset+4], []byte{0x12, 0x34, 0x56, 0xff}) {
				t.Fatalf("rectangle %d pixel = %x", i, rect.Pixels[offset:offset+4])
			}
		}
	}
}

func mcsTestMultiOpaqueRectOrder(controlFlags byte, typeChange bool, left, top, width, height int16, red, green, blue byte, count byte, deltaRects []byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, rdpOrderMultiOpaqueRect)
	}
	out = append(out, 0xff, 0x01) // All nine fields present across two field-flag bytes.
	for _, value := range []int16{left, top, width, height} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, red, green, blue, count)
	var length [2]byte
	binary.LittleEndian.PutUint16(length[:], uint16(len(deltaRects)))
	out = append(out, length[:]...)
	return append(out, deltaRects...)
}

func mcsTestMultiOpaqueRectOrderWithBounds(controlFlags byte, bounds []byte, typeChange bool, left, top, width, height int16, red, green, blue byte, count byte, deltaRects []byte) []byte {
	order := mcsTestMultiOpaqueRectOrder(controlFlags, typeChange, left, top, width, height, red, green, blue, count, deltaRects)
	if controlFlags&rdpOrderBounds == 0 {
		return order
	}
	return append(append(append([]byte(nil), order[:4]...), bounds...), order[4:]...)
}

func TestParseRDPOrdersUpdateClipsMultiOpaqueRectAfterDeltaDecode(t *testing.T) {
	// Bounds [2,2]-[4,4]. The first rectangle is partially visible, the
	// second is invisible, and the third is positioned relative to the
	// second decoded (not clipped) rectangle.
	order := mcsTestMultiOpaqueRectOrderWithBounds(0x0d, []byte{0x0f, 2, 0, 2, 0, 4, 0, 4, 0}, true,
		0, 0, 2, 2, 0x12, 0x34, 0x56, 3, []byte{0x05, 0x10, 1, 1, 2, 2, 4, 1, 0x7d, 3, 2})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiOpaqueRectUsed || len(got.Rectangles) != 2 {
		t.Fatalf("clipped MultiOpaqueRect = %+v, state=%+v", got, state)
	}
	want := [][4]uint16{{2, 2, 1, 1}, {2, 4, 2, 1}}
	for i, rect := range got.Rectangles {
		if actual := [4]uint16{rect.X, rect.Y, rect.Width, rect.Height}; actual != want[i] {
			t.Fatalf("rectangle %d = %v, want %v", i, actual, want[i])
		}
	}
}

func TestParseRDPOrdersUpdateMultiOpaqueRectDoesNotInheritBounds(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{2, 2, 4, 4}}
	order := mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 1, 1, 2, 2})
	got, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || got.Rectangles[0].X != 1 || got.Rectangles[0].Y != 1 ||
		got.Rectangles[0].Width != 2 || got.Rectangles[0].Height != 2 {
		t.Fatalf("MultiOpaqueRect inherited bounds without TS_BOUNDS: %+v", got.Rectangles)
	}
}

func TestParseRDPOrdersUpdateMultiOpaqueRectZeroBoundsDeltasAndRollback(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{2, 2, 4, 4}}
	zeroBounds := mcsTestMultiOpaqueRectOrder(0x2d, true, 0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 1, 1, 2, 2})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, zeroBounds, 0, 0), 8, 8, initial)
	if err != nil || len(got.Rectangles) != 1 || got.Rectangles[0].X != 2 || got.Rectangles[0].Y != 2 {
		t.Fatalf("zero bounds delta result=%+v state=%+v err=%v", got, state, err)
	}
	inverted := mcsTestMultiOpaqueRectOrderWithBounds(0x0d, []byte{0x0f, 5, 0, 2, 0, 4, 0, 4, 0}, true,
		0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 1, 1, 2, 2})
	if _, gotState, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, inverted, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || gotState != initial {
		t.Fatalf("inverted bounds state=%+v err=%v, want rollback to %+v", gotState, err, initial)
	}
	zeroWithoutBounds := mcsTestMultiOpaqueRectOrder(0x29, true, 0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 1, 1, 2, 2})
	if _, gotState, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, zeroWithoutBounds, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || gotState != initial {
		t.Fatalf("zero bounds without TS_BOUNDS state=%+v err=%v, want rollback to %+v", gotState, err, initial)
	}
	truncated := mcsTestMultiOpaqueRectOrderWithBounds(0x0d, []byte{0x0f, 2, 0}, true,
		0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 1, 1, 2, 2})
	if _, gotState, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, truncated, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || gotState != initial {
		t.Fatalf("truncated bounds state=%+v err=%v, want rollback to %+v", gotState, err, initial)
	}
}

func TestParseRDPOrdersUpdateRejectsMalformedMultiOpaqueRect(t *testing.T) {
	valid := mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 1, 1, 1, 1})
	cases := map[string][]byte{
		"wrong field mask":          func() []byte { out := append([]byte(nil), valid...); out[2] = 0xfe; return out }(),
		"missing second field byte": func() []byte { out := append([]byte(nil), valid...); return append(out[:3], out[4:]...) }(),
		"zero rectangles":           mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 2, 2, 1, 2, 3, 0, nil),
		"too many rectangles":       mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 2, 2, 1, 2, 3, 46, mcsTestMultiDstBltDeltaRects(46)),
		"truncated delta list":      valid[:len(valid)-1],
		"trailing bytes":            append(append([]byte(nil), valid...), 0),
		"outside desktop":           mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 0x7f, 1, 1, 1}),
		"negative delta left":       mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 0x7f, 0, 1, 1}),
		"delta coordinates":         mcsTestMultiOpaqueRectOrder(0x19, true, 0, 0, 2, 2, 1, 2, 3, 1, []byte{0x00, 1, 1, 1, 1}),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func TestParseRDPOrdersUpdateDecodesMultiDstBlt(t *testing.T) {
	order := mcsTestMultiDstBltOrder(0x09, true, 0, 0, 2, 2, rdpDstBltInvert,
		2, []byte{0x05, 1, 1, 2, 2, 3, 1})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 16, 16, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiDstBltUsed || state.orderType != rdpOrderMultiDstBlt || len(got.Rectangles) != 2 {
		t.Fatalf("MultiDstBlt update = %+v, state=%+v", got, state)
	}
	want := [][4]uint16{{1, 1, 2, 2}, {4, 1, 1, 2}}
	for i, rect := range got.Rectangles {
		if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != want[i] ||
			rect.operation != rdpBitmapRectangleDstInvert || len(rect.Pixels) != 0 {
			t.Errorf("rectangle %d = %+v, want bounds %v and DSTINVERT", i, rect, want[i])
		}
	}
}

func TestParseRDPOrdersUpdateClipsMultiDstBlt(t *testing.T) {
	// Both rectangles are reconstructed from the original DELTA_RECTS chain
	// before the inclusive order bounds are applied.
	order := mcsTestMultiDstBltOrder(0x0d, true, 0, 0, 2, 2, rdpDstBltInvert,
		2, []byte{0x05, 1, 1, 2, 2, 3, 1})
	order = mcsTestMultiDstBltInsertBounds(order, [4]int16{2, 2, 4, 4})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]uint16{{2, 2, 1, 1}, {4, 2, 1, 1}}
	if !state.multiDstBltUsed || len(got.Rectangles) != len(want) {
		t.Fatalf("clipped MultiDstBlt = %+v, state=%+v", got, state)
	}
	for i, rect := range got.Rectangles {
		if actual := [4]uint16{rect.X, rect.Y, rect.Width, rect.Height}; actual != want[i] {
			t.Errorf("clipped rectangle %d = %v, want %v", i, actual, want[i])
		}
	}
}

func TestParseRDPOrdersUpdateClipsMultiDstBltOffDesktopAndPreservesDeltaBase(t *testing.T) {
	// The first rectangle is wholly left of the desktop. Its original right
	// edge remains the base for the second rectangle's positive X delta.
	order := mcsTestMultiDstBltOrder(0x09, true, 0, 0, 2, 2, rdpDstBltBlackness,
		2, []byte{0x05, 0x7e, 0, 1, 1, 3, 1})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiDstBltUsed || len(got.Rectangles) != 1 {
		t.Fatalf("off-desktop MultiDstBlt = %+v, state=%+v", got, state)
	}
	if rect := got.Rectangles[0]; [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != [4]uint16{1, 0, 1, 1} {
		t.Fatalf("visible rectangle after invisible delta base = %+v", rect)
	}
}

func TestParseRDPOrdersUpdateClipsMultiDstBltAtDesktopEdges(t *testing.T) {
	for _, test := range []struct {
		name string
		x, y byte
		w, h byte
		want [4]uint16
	}{
		{name: "left", x: 0x7f, y: 2, w: 2, h: 1, want: [4]uint16{0, 2, 1, 1}},
		{name: "top", x: 2, y: 0x7f, w: 1, h: 2, want: [4]uint16{2, 0, 1, 1}},
		{name: "right", x: 7, y: 2, w: 2, h: 1, want: [4]uint16{7, 2, 1, 1}},
		{name: "bottom", x: 2, y: 7, w: 1, h: 2, want: [4]uint16{2, 7, 1, 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestMultiDstBltOrder(0x09, true, 0, 0, 2, 2, rdpDstBltBlackness,
				1, []byte{0x00, test.x, test.y, test.w, test.h})
			got, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Rectangles) != 1 {
				t.Fatalf("edge-clipped rectangles = %+v", got.Rectangles)
			}
			if rect := got.Rectangles[0]; [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != test.want {
				t.Fatalf("edge-clipped rectangle = %+v, want %v", rect, test.want)
			}
		})
	}
}

func TestParseRDPOrdersUpdateMultiDstBltBoundsDelta(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{1, 1, 4, 4}}
	order := mcsTestMultiDstBltOrder(0x0d, true, 0, 0, 3, 3, rdpDstBltInvert,
		1, []byte{0x00, 1, 1, 3, 3})
	// Move all four inclusive edges inward by one using signed deltas.
	order = mcsTestMultiDstBltInsertRawBounds(order, []byte{0xf0, 1, 1, 0xff, 0xff})
	got, next, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	if next.bounds != [4]int32{2, 2, 3, 3} || len(got.Rectangles) != 1 {
		t.Fatalf("delta bounds update=%+v state=%+v", got, next)
	}
	if rect := got.Rectangles[0]; [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != [4]uint16{2, 2, 2, 2} {
		t.Fatalf("delta-bounded rectangle = %+v", rect)
	}
}

func TestParseRDPOrdersUpdateMultiDstBltBoundsAreExplicit(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{2, 2, 3, 3}}
	order := mcsTestMultiDstBltOrder(0x09, true, 0, 0, 2, 2, rdpDstBltBlackness,
		1, []byte{0x00, 1, 1, 1, 1})
	got, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || [4]uint16{got.Rectangles[0].X, got.Rectangles[0].Y, got.Rectangles[0].Width, got.Rectangles[0].Height} != [4]uint16{1, 1, 1, 1} {
		t.Fatalf("bounds leaked into order without TS_BOUNDS: %+v", got.Rectangles)
	}

	zeroDeltaOrder := mcsTestMultiDstBltOrder(0x2d, true, 0, 0, 2, 2, rdpDstBltBlackness,
		1, []byte{0x00, 2, 2, 1, 1})
	got, next, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, zeroDeltaOrder, 0, 0), 8, 8, initial)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || [4]uint16{got.Rectangles[0].X, got.Rectangles[0].Y, got.Rectangles[0].Width, got.Rectangles[0].Height} != [4]uint16{2, 2, 1, 1} || next.bounds != initial.bounds {
		t.Fatalf("TS_ZERO_BOUNDS_DELTAS result=%+v state=%+v", got, next)
	}
}

func TestParseRDPOrdersUpdateMultiDstBltAllInvisibleIsNoOp(t *testing.T) {
	order := mcsTestMultiDstBltOrder(0x0d, true, 0, 0, 2, 2, rdpDstBltBlackness,
		1, []byte{0x00, 1, 1, 1, 1})
	order = mcsTestMultiDstBltInsertBounds(order, [4]int16{6, 6, 7, 7})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 0 || !state.multiDstBltUsed || state.bounds != [4]int32{6, 6, 7, 7} {
		t.Fatalf("fully clipped MultiDstBlt = %+v, state=%+v", got, state)
	}
}

func TestParseRDPOrdersUpdateMultiDstBltLateFailureRollsBack(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{1, 1, 6, 6}}
	// First rectangle is valid; the second has a negative width. No first
	// rectangle may escape as a partial update when the later entry fails.
	order := mcsTestMultiDstBltOrder(0x09, true, 0, 0, 2, 2, rdpDstBltBlackness,
		2, []byte{0x05, 1, 1, 1, 1, 1, 0x7f, 1})
	if update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || state != initial || len(update.Rectangles) != 0 {
		t.Fatalf("late malformed rectangle update=%+v state=%+v err=%v", update, state, err)
	}
}

func TestParseRDPOrdersUpdateMultiDstBltRejectsInvalidBoundsAtomically(t *testing.T) {
	initial := rdpPrimaryOrderState{bounds: [4]int32{1, 1, 6, 6}}
	order := mcsTestMultiDstBltOrder(0x0d, true, 0, 0, 2, 2, rdpDstBltBlackness,
		1, []byte{0x00, 1, 1, 1, 1})
	// left=4, top=2, right=3, bottom=4: inverted horizontal bounds.
	order = mcsTestMultiDstBltInsertRawBounds(order, []byte{0x0f, 4, 0, 2, 0, 3, 0, 4, 0})
	if _, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || state != initial {
		t.Fatalf("invalid bounds error=%v state=%+v, want atomic rejection", err, state)
	}
	withoutBounds := mcsTestMultiDstBltOrder(0x29, true, 0, 0, 2, 2, rdpDstBltBlackness,
		1, []byte{0x00, 1, 1, 1, 1})
	if _, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, withoutBounds, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) || state != initial {
		t.Fatalf("TS_ZERO_BOUNDS_DELTAS without TS_BOUNDS error=%v state=%+v", err, state)
	}
}

func mcsTestMultiDstBltInsertBounds(order []byte, bounds [4]int16) []byte {
	encoded := []byte{0x0f}
	for _, value := range bounds {
		encoded = append(encoded, byte(value), byte(uint16(value)>>8))
	}
	return mcsTestMultiDstBltInsertRawBounds(order, encoded)
}

func mcsTestMultiDstBltInsertRawBounds(order, bounds []byte) []byte {
	if len(order) < 3 {
		return order
	}
	out := append([]byte(nil), order[:3]...)
	out = append(out, bounds...)
	return append(out, order[3:]...)
}

func TestParseRDPOrdersUpdateDecodesMultiDstBltConstantROP(t *testing.T) {
	for _, test := range []struct {
		name  string
		rop   byte
		pixel []byte
	}{
		{name: "BLACKNESS", rop: rdpDstBltBlackness, pixel: []byte{0, 0, 0, 0xff}},
		{name: "WHITENESS", rop: rdpDstBltWhiteness, pixel: []byte{0xff, 0xff, 0xff, 0xff}},
	} {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestMultiDstBltOrder(0x09, true, 2, 3, 2, 1, test.rop, 1, []byte{0x00, 0x01, 0x00, 0x01, 0x01})
			got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if err != nil {
				t.Fatal(err)
			}
			if !state.multiDstBltUsed || len(got.Rectangles) != 1 {
				t.Fatalf("MultiDstBlt update = %+v, state=%+v", got, state)
			}
			for _, rect := range got.Rectangles {
				if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != [4]uint16{1, 0, 1, 1} {
					t.Fatalf("%s rectangle bounds = (%d,%d,%d,%d)", test.name, rect.X, rect.Y, rect.Width, rect.Height)
				}
				if len(rect.Pixels) < 4 || !bytes.Equal(rect.Pixels[:4], test.pixel) {
					t.Fatalf("%s rectangle pixel = %v, want %v", test.name, rect.Pixels, test.pixel)
				}
			}
		})
	}
}

func TestDecodeRDPMultiDstBltRectanglesKeepsDimensionsAbsolute(t *testing.T) {
	got, err := decodeRDPMultiDstBltRectangles([]byte{0x05, 1, 1, 2, 2, 3, 1}, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]int32{{1, 1, 2, 2}, {4, 1, 1, 2}}
	if len(got) != len(want) {
		t.Fatalf("decoded rectangles = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("rectangle %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestDecodeRDPMultiDstBltRectanglesForClippingPreservesSignedOffDesktopCoordinates(t *testing.T) {
	got, err := decodeRDPMultiDstBltRectanglesForClipping([]byte{0x00, 0x7f, 0x00, 0x01, 0x01}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != [4]int32{-1, 0, 1, 1} {
		t.Fatalf("signed off-desktop rectangle = %v, want [[-1 0 1 1]]", got)
	}
}

func TestDecodeRDPMultiDstBltRectanglesRemainsStrictOutsideDesktop(t *testing.T) {
	if _, err := decodeRDPMultiDstBltRectangles([]byte{0x00, 0x7f, 0x00, 0x01, 0x01}, 1); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("strict decoder negative-left error = %v, want ErrMCSConnection", err)
	}
}

func TestDecodeRDPMultiDstBltRectanglesRejectsZeroDimensions(t *testing.T) {
	if _, err := decodeRDPMultiDstBltRectangles([]byte{0x00, 0, 0, 0, 1}, 1); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("zero-width rectangle error = %v, want ErrMCSConnection", err)
	}
}

func TestDecodeRDPMultiDstBltRectanglesSupportsSigned15BitDeltas(t *testing.T) {
	got, err := decodeRDPMultiDstBltRectangles([]byte{0x40, 0x80, 0x64, 0x01, 0x01}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != [4]int32{100, 0, 1, 1} {
		t.Fatalf("15-bit delta rectangles = %v, want [[100 0 1 1]]", got)
	}
	if value, rest, err := readRDPPackedSignedDelta([]byte{0xff, 0xff}); err != nil || value != -1 || len(rest) != 0 {
		t.Fatalf("15-bit signed delta = %d, remaining=%x, err=%v; want -1", value, rest, err)
	}
	if value, rest, err := readRDPPackedSignedDelta([]byte{0x7f}); err != nil || value != -1 || len(rest) != 0 {
		t.Fatalf("7-bit signed delta = %d, remaining=%x, err=%v; want -1", value, rest, err)
	}
}

func TestParseRDPOrdersUpdateRejectsMalformedMultiDstBlt(t *testing.T) {
	valid := mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, rdpDstBltBlackness, 1, []byte{0x00, 0x01, 0x01, 0x01, 0x01})
	cases := map[string][]byte{
		"source-dependent ROP":           mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, 0xcc, 1, []byte{0x00, 1, 1, 1, 1}),
		"pattern-dependent ROP":          mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, 0xf0, 1, []byte{0x00, 1, 1, 1, 1}),
		"wrong field mask":               func() []byte { out := append([]byte(nil), valid...); out[2] = 0x3f; return out }(),
		"delta coordinates":              mcsTestMultiDstBltOrder(0x19, true, 1, 1, 2, 2, rdpDstBltBlackness, 1, []byte{0x00, 1, 1, 1, 1}),
		"missing type change":            mcsTestMultiDstBltOrder(0x01, false, 1, 1, 2, 2, rdpDstBltBlackness, 1, []byte{0x00, 1, 1, 1, 1}),
		"zero delta entries":             mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, rdpDstBltBlackness, 0, nil),
		"too many delta entries":         mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, rdpDstBltBlackness, 46, mcsTestMultiDstBltDeltaRects(46)),
		"truncated variable field":       valid[:len(valid)-1],
		"variable field length mismatch": func() []byte { out := append([]byte(nil), valid...); out[len(out)-7]++; return out }(),
		"trailing bytes":                 append(append([]byte(nil), valid...), 0),
		"negative delta width":           mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, rdpDstBltBlackness, 1, []byte{0x00, 0x01, 0x01, 0x7e, 0x01}),
		"zero delta width":               mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, rdpDstBltBlackness, 1, []byte{0x00, 0, 0, 0, 1}),
		"trailing delta payload":         mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, rdpDstBltBlackness, 1, []byte{0x00, 1, 1, 1, 1, 0}),
		"nonzero unused zero bits":       mcsTestMultiDstBltOrder(0x09, true, 1, 1, 2, 2, rdpDstBltBlackness, 1, []byte{0x01, 1, 1, 1, 1}),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func mcsTestMultiDstBltDeltaRects(count int) []byte {
	encoded := make([]byte, (count+1)/2)
	for i := range encoded {
		encoded[i] = 0xcc // left/top unchanged; width/height explicitly set.
	}
	if count%2 != 0 {
		encoded[len(encoded)-1] &= 0xf0 // Unused low nibble must be zero.
	}
	for i := 0; i < count; i++ {
		encoded = append(encoded, 1, 1)
	}
	return encoded
}

func mcsTestMultiDstBltOrder(controlFlags byte, typeChange bool, left, top, width, height int16, rop byte, deltaEntries byte, deltaRects []byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, rdpOrderMultiDstBlt)
	}
	out = append(out, 0x7f) // Four coordinates, bRop, nDeltaEntries and CodedDeltaList.
	for _, value := range []int16{left, top, width, height} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, rop, deltaEntries)
	var length [2]byte
	binary.LittleEndian.PutUint16(length[:], uint16(len(deltaRects)))
	out = append(out, length[:]...)
	return append(out, deltaRects...)
}

func TestParseRDPOrdersUpdateDecodesOpaqueRectangles(t *testing.T) {
	orders := append(mcsTestOpaqueRectOrder(0x09, true, 1, 2, 2, 1, 0x11, 0x22, 0x33),
		mcsTestOpaqueRectOrder(0x01, false, 4, 0, 1, 2, 0xaa, 0xbb, 0xcc)...)
	userData := mcsTestOrdersShareData(0x000103ea, 2, orders, 0x7f, 0x42)

	got, err := parseRDPBitmapShareData(userData, 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 2 {
		t.Fatalf("rectangle count = %d, want 2", len(got.Rectangles))
	}
	want := []struct {
		x, y, width, height uint16
		pixel               []byte
	}{
		{1, 2, 2, 1, []byte{0x11, 0x22, 0x33, 0xff}},
		{4, 0, 1, 2, []byte{0xaa, 0xbb, 0xcc, 0xff}},
	}
	for i, rect := range got.Rectangles {
		w := want[i]
		if rect.X != w.x || rect.Y != w.y || rect.Width != w.width || rect.Height != w.height {
			t.Errorf("rectangle %d = %+v, want (%d,%d %dx%d)", i, rect, w.x, w.y, w.width, w.height)
		}
		for offset := 0; offset < len(rect.Pixels); offset += 4 {
			if string(rect.Pixels[offset:offset+4]) != string(w.pixel) {
				t.Errorf("rectangle %d pixel %d = %v, want %v", i, offset/4, rect.Pixels[offset:offset+4], w.pixel)
				break
			}
		}
	}
}

func TestParseRDPOrdersUpdateRejectsUnsupportedScrBltProfiles(t *testing.T) {
	valid := mcsTestScrBltOrder(0x09, true, 2, 2, 2, 2, 0xcc, 0, 0)
	cases := map[string][]byte{
		"unsupported ROP":          mcsTestScrBltOrder(0x09, true, 2, 2, 2, 2, 0x66, 0, 0),
		"negative source X":        mcsTestScrBltOrder(0x09, true, 2, 2, 2, 2, 0xcc, -1, 0),
		"negative source Y":        mcsTestScrBltOrder(0x09, true, 2, 2, 2, 2, 0xcc, 0, -1),
		"source X outside desktop": mcsTestScrBltOrder(0x09, true, 2, 2, 2, 2, 0xcc, 7, 0),
		"source Y outside desktop": mcsTestScrBltOrder(0x09, true, 2, 2, 2, 2, 0xcc, 0, 7),
		"destination X outside":    mcsTestScrBltOrder(0x09, true, 7, 2, 2, 2, 0xcc, 0, 0),
		"destination Y outside":    mcsTestScrBltOrder(0x09, true, 2, 7, 2, 2, 0xcc, 0, 0),
		"zero width":               mcsTestScrBltOrder(0x09, true, 2, 2, 0, 2, 0xcc, 0, 0),
		"missing type change":      mcsTestScrBltOrder(0x01, false, 2, 2, 2, 2, 0xcc, 0, 0),
		"wrong field mask":         func() []byte { out := append([]byte(nil), valid...); out[2] = 0x3f; return out }(),
		"delta coordinates":        mcsTestScrBltOrder(0x19, true, 2, 2, 2, 2, 0xcc, 0, 0),
		"truncated order":          valid[:len(valid)-1],
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func TestParseRDPOrdersUpdateDecodesSolidPatBlt(t *testing.T) {
	order := mcsTestPatBltOrder(0x01, false, 26, 451, 13, 13, 0xf0, [3]byte{0xff, 0xff, 0x00}, [3]byte{0x5b, 0xef, 0x00}, 0x00)
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 640, 480, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || !state.hasOrderType || state.orderType != rdpOrderPatBlt || !state.patBltOpaqueRectUsed {
		t.Fatalf("PatBlt update = %+v, state=%+v", got, state)
	}
	rect := got.Rectangles[0]
	if rect.X != 26 || rect.Y != 451 || rect.Width != 13 || rect.Height != 13 {
		t.Fatalf("PatBlt rectangle = %+v", rect)
	}
	wantPixel := []byte{0x5b, 0xef, 0x00, 0xff}
	for offset := 0; offset < len(rect.Pixels); offset += 4 {
		if !bytes.Equal(rect.Pixels[offset:offset+4], wantPixel) {
			t.Fatalf("PatBlt pixel %d = %v, want %v", offset/4, rect.Pixels[offset:offset+4], wantPixel)
		}
	}
}

func TestParseRDPOrdersUpdateDecodesDstBltSupportedRasterOperations(t *testing.T) {
	for _, test := range []struct {
		name     string
		rop      byte
		color    [3]byte
		stateful bool
	}{
		{name: "BLACKNESS", rop: 0x00, color: [3]byte{0x00, 0x00, 0x00}},
		{name: "WHITENESS", rop: 0xff, color: [3]byte{0xff, 0xff, 0xff}},
		{name: "DSTINVERT", rop: 0x55, stateful: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestDstBltOrder(0x09, true, 2, 3, 2, 2, test.rop)
			got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Rectangles) != 1 || !state.hasOrderType || state.orderType != rdpOrderDstBlt || !state.dstBltUsed {
				t.Fatalf("DstBlt update = %+v, state=%+v", got, state)
			}
			rect := got.Rectangles[0]
			if rect.X != 2 || rect.Y != 3 || rect.Width != 2 || rect.Height != 2 {
				t.Fatalf("DstBlt rectangle = %+v", rect)
			}
			if test.stateful {
				if len(rect.Pixels) != 0 {
					t.Fatalf("DSTINVERT unexpectedly carries replacement pixels: %d bytes", len(rect.Pixels))
				}
			} else {
				wantPixel := []byte{test.color[0], test.color[1], test.color[2], 0xff}
				for offset := 0; offset < len(rect.Pixels); offset += 4 {
					if !bytes.Equal(rect.Pixels[offset:offset+4], wantPixel) {
						t.Fatalf("DstBlt pixel %d = %v, want %v", offset/4, rect.Pixels[offset:offset+4], wantPixel)
					}
				}
			}
		})
	}
}

func TestParseRDPOrdersUpdateRejectsUnsupportedDstBltProfiles(t *testing.T) {
	valid := mcsTestDstBltOrder(0x09, true, 1, 1, 2, 2, 0x00)
	cases := map[string][]byte{
		"source-dependent ROP":        mcsTestDstBltOrder(0x09, true, 1, 1, 2, 2, 0xcc),
		"unsupported destination ROP": mcsTestDstBltOrder(0x09, true, 1, 1, 2, 2, 0x01),
		"missing initial type change": mcsTestDstBltOrder(0x01, false, 1, 1, 2, 2, 0x00),
		"wrong field mask":            func() []byte { out := append([]byte(nil), valid...); out[2] = 0x0f; return out }(),
		"zero height":                 mcsTestDstBltOrder(0x09, true, 1, 1, 2, 0, 0x00),
		"truncated order":             valid[:len(valid)-1],
		"delta coordinates":           mcsTestDstBltOrder(0x19, true, 1, 1, 2, 2, 0x00),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func mcsTestDstBltOrder(controlFlags byte, typeChange bool, left, top, width, height int16, rop byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, rdpOrderDstBlt)
	}
	out = append(out, 0x1f) // Four coordinates and bRop.
	for _, value := range []int16{left, top, width, height} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	return append(out, rop)
}

func mcsTestDstBltRawOrder(control byte, typeChange bool, fieldFlags []byte, bounds, fields []byte) []byte {
	out := []byte{control}
	if typeChange {
		out = append(out, rdpOrderDstBlt)
	}
	out = append(out, fieldFlags...)
	out = append(out, bounds...)
	return append(out, fields...)
}

func TestParseRDPDstBltSupportsCachedFieldsAndDeltaCoordinates(t *testing.T) {
	first := mcsTestDstBltOrder(0x09, true, 2, 2, 3, 2, rdpDstBltBlackness)
	second := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderDeltaCoordinates, false, []byte{0x03}, nil,
		[]byte{0x01, 0xff}) // left +1, top -1; other fields are reused.
	orders := append(first, second...)
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]uint16{{2, 2, 3, 2}, {3, 1, 3, 2}}
	if len(got.Rectangles) != len(want) || !state.dstBltUsed || state.dstBltFields != [5]int32{3, 1, 3, 2, int32(rdpDstBltBlackness)} {
		t.Fatalf("DstBlt cached update = %+v, state=%+v", got, state)
	}
	for i, rect := range got.Rectangles {
		if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != want[i] {
			t.Errorf("rectangle %d = %+v, want %v", i, rect, want[i])
		}
	}
}

func TestParseRDPDstBltSupportsOmittedFieldsAndBounds(t *testing.T) {
	first := mcsTestDstBltOrder(0x09, true, 1, 1, 5, 5, rdpDstBltBlackness)
	// One zero field-flag byte is omitted. Bounds are inclusive: [2,2]-[3,3].
	second := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderBounds|rdpOrderZeroFieldByteBit0, false, nil,
		[]byte{0x0f, 2, 0, 2, 0, 3, 0, 3, 0}, nil)
	// Reuse the previous bounds and all five previous DstBlt fields.
	third := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderBounds|rdpOrderZeroBoundsDeltas|rdpOrderZeroFieldByteBit0,
		false, nil, nil, nil)
	orders := append(append(first, second...), third...)
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(3, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]uint16{{1, 1, 5, 5}, {2, 2, 2, 2}, {2, 2, 2, 2}}
	if len(got.Rectangles) != len(want) || state.bounds != [4]int32{2, 2, 3, 3} {
		t.Fatalf("DstBlt bounded update = %+v, state=%+v", got, state)
	}
	for i, rect := range got.Rectangles {
		if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != want[i] {
			t.Errorf("rectangle %d = %+v, want %v", i, rect, want[i])
		}
	}
}

func TestParseRDPDstBltSupportsDeltaBoundsAndDestinationCopy(t *testing.T) {
	first := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderBounds|rdpOrderTypeChange, true, []byte{0x1f},
		[]byte{0x0f, 2, 0, 2, 0, 5, 0, 5, 0},
		[]byte{1, 0, 1, 0, 5, 0, 5, 0, rdpDstBltBlackness})
	// Shift the left/top bounds by +1/-1, and change the ROP to DSTCOPY (no visible change).
	second := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderBounds, false, []byte{0x10},
		[]byte{0x30, 1, 0xff}, []byte{rdpDstBltCopy})
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, append(first, second...), 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || state.bounds != [4]int32{3, 1, 5, 5} || state.dstBltFields[4] != int32(rdpDstBltCopy) {
		t.Fatalf("DstBlt delta-bounds/DSTCOPY = %+v, state=%+v", got, state)
	}
}

func TestParseRDPScrBltSupportsCachedFieldsAndDeltaCoordinates(t *testing.T) {
	first := mcsTestScrBltOrder(rdpOrderStandard|rdpOrderTypeChange, true, 2, 2, 3, 2, rdpScrBltSrcCopy, 1, 1)
	second := mcsTestScrBltRawOrder(rdpOrderStandard|rdpOrderDeltaCoordinates, false, []byte{0x63}, []byte{1, 0xff, 1, 0xff})
	// Omit the sole field-flag byte and reuse all seven cached fields.
	third := mcsTestScrBltRawOrder(rdpOrderStandard|rdpOrderZeroFieldByteBit0, false, nil, nil)
	orders := append(append(first, second...), third...)
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(3, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	want := [][4]uint16{{2, 2, 3, 2}, {3, 1, 3, 2}, {3, 1, 3, 2}}
	if len(got.Rectangles) != len(want) || !state.scrBltUsed ||
		state.scrBltFields != [7]int32{3, 1, 3, 2, int32(rdpScrBltSrcCopy), 2, 0} {
		t.Fatalf("ScrBlt cached update = %+v, state=%+v", got, state)
	}
	for i, rect := range got.Rectangles {
		if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != want[i] {
			t.Errorf("rectangle %d = %+v, want %v", i, rect, want[i])
		}
	}
	if got.Rectangles[1].sourceX != 2 || got.Rectangles[1].sourceY != 0 {
		t.Fatalf("delta ScrBlt source = (%d,%d), want (2,0)", got.Rectangles[1].sourceX, got.Rectangles[1].sourceY)
	}
}

func TestParseRDPScrBltClipsToSharedBoundsAndAdjustsSource(t *testing.T) {
	order := []byte{rdpOrderStandard | rdpOrderTypeChange | rdpOrderBounds, rdpOrderScrBlt, 0x7f, 0x0f}
	for _, value := range []int16{2, 2, 5, 5, 1, 1, 5, 5} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		order = append(order, encoded[:]...)
	}
	order = append(order, rdpScrBltSrcCopy)
	for _, value := range []int16{0, 0} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		order = append(order, encoded[:]...)
	}
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || state.bounds != [4]int32{2, 2, 5, 5} {
		t.Fatalf("bounded ScrBlt = %+v, state=%+v", got, state)
	}
	rect := got.Rectangles[0]
	if [4]uint16{rect.X, rect.Y, rect.Width, rect.Height} != [4]uint16{2, 2, 4, 4} ||
		rect.sourceX != 1 || rect.sourceY != 1 {
		t.Fatalf("clipped ScrBlt = %+v, want destination 2,2 4x4 and source 1,1", rect)
	}
}

func mcsTestScrBltRawOrder(control byte, typeChange bool, fieldFlags, fields []byte) []byte {
	out := []byte{control}
	if typeChange {
		out = append(out, rdpOrderScrBlt)
	}
	out = append(out, fieldFlags...)
	return append(out, fields...)
}

func TestReadBitmapUpdateCarriesDstBltFieldCacheAcrossPDUs(t *testing.T) {
	certificate, roots, _ := rdpTestCertificate(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	const shareID = uint32(0x000103ea)
	firstOrder := mcsTestDstBltOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 1, 2, 2, rdpDstBltWhiteness)
	secondOrder := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderDeltaCoordinates, false, []byte{0x03}, nil, []byte{1, 0})
	stream := append(mcsTestOrdersUpdatePacket(shareID, 1, firstOrder), mcsTestOrdersUpdatePacket(shareID, 1, secondOrder)...)
	serverResult := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			serverResult <- acceptErr
			return
		}
		defer conn.Close()
		tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
		defer tlsConn.Close()
		if acceptErr = tlsConn.Handshake(); acceptErr == nil {
			acceptErr = writeFull(tlsConn, stream)
		}
		serverResult <- acceptErr
	}()
	raw, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tlsConn := tls.Client(raw, &tls.Config{RootCAs: roots, ServerName: "rdp.test", MinVersion: tls.VersionTLS12})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatal(err)
	}
	session := &CredSSPClientSession{
		transport: &Transport{Conn: tlsConn}, connectionFinalized: true, capabilitiesExchanged: true,
		primaryOrdersEnabled: true, dstBltEnabled: true,
		mcsResponse:        MCSConnectResponse{IOChannelID: mcsGlobalChannelID},
		serverCapabilities: RDPServerCapabilities{ShareID: shareID, DesktopWidth: 8, DesktopHeight: 8, PreferredBitsPerPixel: 32},
	}
	first, firstErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	second, secondErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if firstErr != nil || secondErr != nil || len(first.Rectangles) != 1 || len(second.Rectangles) != 1 ||
		first.Rectangles[0].X != 1 || first.Rectangles[0].Y != 1 || second.Rectangles[0].X != 2 || second.Rectangles[0].Y != 1 ||
		session.primaryOrderState.dstBltFields != [5]int32{2, 1, 2, 2, int32(rdpDstBltWhiteness)} {
		t.Fatalf("first=%+v (%v), second=%+v (%v), state=%+v", first, firstErr, second, secondErr, session.primaryOrderState)
	}
	session.Close()
	if err := <-serverResult; err != nil {
		t.Fatal(err)
	}
}

func TestReadBitmapUpdateSkipsNoOpDstCopy(t *testing.T) {
	certificate, roots, _ := rdpTestCertificate(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	const shareID = uint32(0x000103ea)
	noOp := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestDstBltOrder(rdpOrderStandard|rdpOrderTypeChange, true, 1, 1, 2, 2, rdpDstBltCopy))
	bitmap := mcsTestBitmapUpdatePacket(shareID, mcsTestBitmapRectangle(3, 2, 1, 1, 32, 0, []byte{0x12, 0x34, 0x56, 0}))
	serverResult := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			serverResult <- acceptErr
			return
		}
		defer conn.Close()
		tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
		defer tlsConn.Close()
		if acceptErr = tlsConn.Handshake(); acceptErr == nil {
			acceptErr = writeFull(tlsConn, append(noOp, bitmap...))
		}
		serverResult <- acceptErr
	}()
	raw, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tlsConn := tls.Client(raw, &tls.Config{RootCAs: roots, ServerName: "rdp.test", MinVersion: tls.VersionTLS12})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatal(err)
	}
	session := &CredSSPClientSession{
		transport: &Transport{Conn: tlsConn}, connectionFinalized: true, capabilitiesExchanged: true,
		primaryOrdersEnabled: true, dstBltEnabled: true,
		mcsResponse:        MCSConnectResponse{IOChannelID: mcsGlobalChannelID},
		serverCapabilities: RDPServerCapabilities{ShareID: shareID, DesktopWidth: 8, DesktopHeight: 8, PreferredBitsPerPixel: 32},
	}
	update, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(update.Rectangles) != 1 || update.Rectangles[0].X != 3 || update.Rectangles[0].Y != 2 ||
		!session.primaryOrderState.dstBltUsed {
		t.Fatalf("update after DSTCOPY = %+v, state=%+v, err=%v", update, session.primaryOrderState, readErr)
	}
	session.Close()
	if err := <-serverResult; err != nil {
		t.Fatal(err)
	}
}

func TestParseRDPDstBltRejectsCoordinateAndBoundsDeltaOverflow(t *testing.T) {
	coordinateBase := mcsTestDstBltOrder(rdpOrderStandard|rdpOrderTypeChange, true, 32767, 1, 2, 2, rdpDstBltBlackness)
	coordinateDelta := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderDeltaCoordinates, false, []byte{0x01}, nil, []byte{1})
	coordinateOrders := append(coordinateBase, coordinateDelta...)
	if _, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, coordinateOrders, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) || state != (rdpPrimaryOrderState{}) {
		t.Fatalf("coordinate delta overflow: state=%+v, err=%v", state, err)
	}

	boundsBase := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderBounds|rdpOrderTypeChange, true, []byte{0x1f},
		[]byte{0x0f, 0xff, 0x7f, 0, 0, 0xff, 0x7f, 0, 0}, []byte{0, 0, 0, 0, 1, 0, 1, 0, rdpDstBltBlackness})
	boundsDelta := mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderBounds, false, []byte{0}, []byte{0x10, 1}, nil)
	boundsOrders := append(boundsBase, boundsDelta...)
	if _, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, boundsOrders, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) || state != (rdpPrimaryOrderState{}) {
		t.Fatalf("bounds delta overflow: state=%+v, err=%v", state, err)
	}
}

func TestParseRDPDstBltClipsToDesktopAndRejectsMalformedProfiles(t *testing.T) {
	clipped := mcsTestDstBltOrder(0x09, true, -1, 1, 4, 3, rdpDstBltWhiteness)
	got, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, clipped, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || len(got.Rectangles) != 1 || [4]uint16{got.Rectangles[0].X, got.Rectangles[0].Y, got.Rectangles[0].Width, got.Rectangles[0].Height} != [4]uint16{0, 1, 3, 3} {
		t.Fatalf("clipped DstBlt = %+v, err=%v", got, err)
	}
	outside := mcsTestDstBltOrder(0x09, true, 10, 10, 2, 2, rdpDstBltWhiteness)
	clippedAway, clippedState, clipErr := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, outside, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if clipErr != nil || len(clippedAway.Rectangles) != 0 || !clippedState.dstBltUsed {
		t.Fatalf("fully clipped DstBlt = %+v, state=%+v, err=%v", clippedAway, clippedState, clipErr)
	}
	base := mcsTestDstBltOrder(0x09, true, 1, 1, 2, 2, rdpDstBltBlackness)
	cases := map[string][]byte{
		"zero bounds deltas without bounds": mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderZeroBoundsDeltas, false, []byte{0}, nil, nil),
		"too many omitted field bytes":      mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderZeroFieldByteMask, false, nil, nil, nil),
		"reserved field flag":               mcsTestDstBltRawOrder(rdpOrderStandard, false, []byte{0x20}, nil, nil),
		"truncated coordinate delta":        mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderDeltaCoordinates, false, []byte{0x01}, nil, nil),
		"source-dependent ROP3":             mcsTestDstBltRawOrder(rdpOrderStandard, false, []byte{0x10}, nil, []byte{0xcc}),
		"inverted bounds":                   mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderBounds, false, []byte{0}, []byte{0x0f, 4, 0, 2, 0, 3, 0, 5, 0}, nil),
	}
	for name, malformed := range cases {
		t.Run(name, func(t *testing.T) {
			orders := append(append([]byte(nil), base...), malformed...)
			_, state, parseErr := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if !errors.Is(parseErr, ErrMCSConnection) || state != (rdpPrimaryOrderState{}) {
				t.Fatalf("malformed DstBlt = state=%+v, err=%v", state, parseErr)
			}
		})
	}
}

func TestParseRDPOrdersUpdateDecodesSolidPatInvert(t *testing.T) {
	order := mcsTestPatBltOrder(0x09, true, 2, 3, 2, 2, 0x5a, [3]byte{0xff, 0xff, 0xff}, [3]byte{0x0f, 0xf0, 0xaa}, 0)
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || !state.hasOrderType || state.orderType != rdpOrderPatBlt || !state.patBltOpaqueRectUsed {
		t.Fatalf("PATINVERT update = %+v, state=%+v", got, state)
	}
	wantPatternPixel := []byte{0x0f, 0xf0, 0xaa, 0xff}
	for offset := 0; offset < len(got.Rectangles[0].Pixels); offset += 4 {
		if !bytes.Equal(got.Rectangles[0].Pixels[offset:offset+4], wantPatternPixel) {
			t.Fatalf("PATINVERT pattern pixel %d = %v, want %v", offset/4, got.Rectangles[0].Pixels[offset:offset+4], wantPatternPixel)
		}
	}
}

func TestParseRDPOrdersUpdateDecodesSolidPatBltBooleanRasterOperations(t *testing.T) {
	for _, test := range []struct {
		name string
		rop  byte
	}{
		{name: "PATAND", rop: 0xa0},
		{name: "PATOR", rop: 0xfa},
	} {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestPatBltOrder(0x09, true, 2, 3, 2, 2, test.rop, [3]byte{0xff, 0xff, 0xff}, [3]byte{0x0f, 0xf0, 0xaa}, 0)
			got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Rectangles) != 1 || !state.patBltOpaqueRectUsed {
				t.Fatalf("%s update = %+v, state=%+v", test.name, got, state)
			}
			wantPattern := []byte{0x0f, 0xf0, 0xaa, 0xff}
			for offset := 0; offset < len(got.Rectangles[0].Pixels); offset += 4 {
				if !bytes.Equal(got.Rectangles[0].Pixels[offset:offset+4], wantPattern) {
					t.Fatalf("%s pattern pixel %d = %v, want %v", test.name, offset/4, got.Rectangles[0].Pixels[offset:offset+4], wantPattern)
				}
			}
		})
	}
}

func TestParseRDPOrdersUpdateDecodesSolidNotPatCopy(t *testing.T) {
	order := mcsTestPatBltOrder(0x09, true, 2, 3, 2, 2, 0x0f, [3]byte{0xff, 0xff, 0xff}, [3]byte{0x0f, 0xf0, 0xaa}, 0)
	got, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rectangles) != 1 || !state.patBltOpaqueRectUsed {
		t.Fatalf("NOTPATCOPY update = %+v, state=%+v", got, state)
	}
	wantPixel := []byte{0xf0, 0x0f, 0x55, 0xff}
	for offset := 0; offset < len(got.Rectangles[0].Pixels); offset += 4 {
		if !bytes.Equal(got.Rectangles[0].Pixels[offset:offset+4], wantPixel) {
			t.Fatalf("NOTPATCOPY pixel %d = %v, want %v", offset/4, got.Rectangles[0].Pixels[offset:offset+4], wantPixel)
		}
	}
}

func TestParseRDPOrdersUpdateRejectsUnsupportedPatBltProfiles(t *testing.T) {
	valid := mcsTestPatBltOrder(0x09, true, 1, 1, 2, 2, 0xf0, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 0)
	cases := map[string][]byte{
		"unsupported ROP":                  mcsTestPatBltOrder(0x09, true, 1, 1, 2, 2, 0xcc, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 0),
		"unsupported destination-only ROP": mcsTestPatBltOrder(0x09, true, 1, 1, 2, 2, 0x55, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 0),
		"negative coordinate":              mcsTestPatBltOrder(0x09, true, -1, 1, 2, 2, 0xf0, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 0),
		"outside desktop":                  mcsTestPatBltOrder(0x09, true, 7, 7, 2, 2, 0xf0, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 0),
		"non-solid brush":                  mcsTestPatBltOrder(0x09, true, 1, 1, 2, 2, 0xf0, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 2),
		"incomplete field mask":            func() []byte { out := append([]byte(nil), valid...); out[2] = 0x3f; return out }(),
		"unexpected field mask":            func() []byte { out := append([]byte(nil), valid...); out[3] = 0x03; return out }(),
		"zero width":                       mcsTestPatBltOrder(0x09, true, 1, 1, 0, 2, 0xf0, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 0),
		"truncated order":                  valid[:len(valid)-1],
		"delta coordinates":                mcsTestPatBltOrder(0x19, true, 1, 1, 2, 2, 0xf0, [3]byte{1, 2, 3}, [3]byte{4, 5, 6}, 0),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func mcsTestPatBltOrder(controlFlags byte, typeChange bool, left, top, width, height int16, rop byte, backColor, foreColor [3]byte, brushStyle byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, rdpOrderPatBlt)
	}
	out = append(out, 0x7f, 0x02) // Four coordinates, ROP, both colors, and BrushStyle.
	for _, value := range []int16{left, top, width, height} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, rop)
	out = append(out, backColor[:]...)
	out = append(out, foreColor[:]...)
	return append(out, brushStyle)
}

func TestParseRDPOrdersUpdateRejectsUnsupportedAndMalformedOrders(t *testing.T) {
	valid := mcsTestOpaqueRectOrder(0x09, true, 1, 1, 2, 2, 1, 2, 3)
	cases := map[string][]byte{
		"unsupported order type": mcsTestOpaqueRectOrderWithType(0x09, 0x01, true, 1, 1, 2, 2, 1, 2, 3),
		"bounds flag":            mcsTestOpaqueRectOrder(0x0d, true, 1, 1, 2, 2, 1, 2, 3),
		"delta coordinates":      mcsTestOpaqueRectOrder(0x19, true, 1, 1, 2, 2, 1, 2, 3),
		"partial fields":         mcsTestOpaqueRectOrder(0x09, true, 1, 1, 2, 2, 1, 2, 3)[:3+8],
		"omitted fields": func() []byte {
			order := mcsTestOpaqueRectOrder(0x09, true, 1, 1, 2, 2, 1, 2, 3)
			order[2] = 0x3f
			return order
		}(),
		"secondary order":     mcsTestOpaqueRectOrder(0x0b, true, 1, 1, 2, 2, 1, 2, 3),
		"negative left":       mcsTestOpaqueRectOrder(0x09, true, -1, 1, 2, 2, 1, 2, 3),
		"outside desktop":     mcsTestOpaqueRectOrder(0x09, true, 7, 7, 2, 2, 1, 2, 3),
		"zero width":          mcsTestOpaqueRectOrder(0x09, true, 1, 1, 0, 2, 1, 2, 3),
		"missing type change": mcsTestOpaqueRectOrder(0x01, false, 1, 1, 2, 2, 1, 2, 3),
	}
	for name, orderData := range cases {
		t.Run(name, func(t *testing.T) {
			userData := mcsTestOrdersShareData(0x000103ea, 1, orderData, 0, 0)
			if _, err := parseRDPBitmapShareData(userData, 0x000103ea, 8, 8); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
	trailing := append(append([]byte(nil), valid...), 0)
	if _, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, trailing, 0, 0), 0x000103ea, 8, 8); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("trailing order data error = %v, want ErrMCSConnection", err)
	}
	if _, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 0, valid, 0, 0), 0x000103ea, 8, 8); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("zero order count error = %v, want ErrMCSConnection", err)
	}
	if _, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, maxRDPPrimaryOrders+1, valid, 0, 0), 0x000103ea, 8, 8); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("excessive order count error = %v, want ErrMCSConnection", err)
	}
}

func mcsTestOpaqueRectOrder(controlFlags byte, typeChange bool, left, top, width, height int16, red, green, blue byte) []byte {
	return mcsTestOpaqueRectOrderWithType(controlFlags, 0x0a, typeChange, left, top, width, height, red, green, blue)
}

func mcsTestOpaqueRectOrderWithType(controlFlags, orderType byte, typeChange bool, left, top, width, height int16, red, green, blue byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, orderType)
	}
	out = append(out, 0x7f)
	for _, value := range []int16{left, top, width, height} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	return append(out, red, green, blue)
}

func mcsTestOrdersShareData(shareID uint32, orderCount uint16, orders []byte, padA, padB byte) []byte {
	payload := []byte{0, 0}
	payload = append(payload, mcsTestOrdersUpdateData(orderCount, orders, padA, padB)...)
	share := make([]byte, 18+len(payload))
	binary.LittleEndian.PutUint16(share[0:2], uint16(len(share)))
	binary.LittleEndian.PutUint16(share[2:4], rdpShareDataPDU)
	binary.LittleEndian.PutUint16(share[4:6], rdpServerChannelID)
	binary.LittleEndian.PutUint32(share[6:10], shareID)
	share[11] = 2
	binary.LittleEndian.PutUint16(share[12:14], uint16(len(share)))
	share[14] = rdpPDU2Update
	copy(share[18:], payload)
	return share
}

func TestParseRDPOrdersUpdateRetainsOrderTypeAcrossPDUs(t *testing.T) {
	firstOrder := mcsTestOpaqueRectOrder(0x09, true, 1, 1, 1, 1, 0x10, 0x20, 0x30)
	first, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, firstOrder, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil || len(first.Rectangles) != 1 || !state.hasOrderType || state.orderType != rdpOrderOpaqueRect {
		t.Fatalf("first order update = %+v, state=%+v, err=%v", first, state, err)
	}

	secondOrder := mcsTestOpaqueRectOrder(0x01, false, 2, 2, 1, 1, 0x40, 0x50, 0x60)
	second, nextState, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, secondOrder, 0, 0), 8, 8, state)
	if err != nil || len(second.Rectangles) != 1 || nextState != state {
		t.Fatalf("second order update = %+v, state=%+v, err=%v", second, nextState, err)
	}
	if got := second.Rectangles[0].Pixels; string(got) != string([]byte{0x40, 0x50, 0x60, 0xff}) {
		t.Fatalf("second order pixel = %v", got)
	}
}

func TestParseRDPOrdersUpdateDoesNotCommitStateOnMalformedOrder(t *testing.T) {
	initial := rdpPrimaryOrderState{orderType: rdpOrderOpaqueRect, hasOrderType: true}
	malformed := mcsTestOpaqueRectOrder(0x01, false, 7, 7, 2, 2, 1, 2, 3)
	if _, gotState, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, malformed, 0, 0), 8, 8, initial); !errors.Is(err, ErrMCSConnection) {
		t.Fatalf("malformed order error = %v, want ErrMCSConnection", err)
	} else if gotState != initial {
		t.Fatalf("malformed order changed state: got %+v, want %+v", gotState, initial)
	}
}

func FuzzParseRDPOrdersUpdate(f *testing.F) {
	f.Add(mcsTestOrdersUpdateData(1, mcsTestOpaqueRectOrder(0x09, true, 0, 0, 1, 1, 0, 0, 0), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestScrBltOrder(0x09, true, 1, 0, 1, 1, 0xcc, 0, 0), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPatBltOrder(0x01, false, 0, 0, 1, 1, 0xf0, [3]byte{}, [3]byte{0xff, 0xff, 0xff}, 0), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPatBltOrder(0x09, true, 0, 0, 1, 1, 0x5a, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPatBltOrder(0x09, true, 0, 0, 1, 1, 0xa0, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPatBltOrder(0x09, true, 0, 0, 1, 1, 0xfa, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPatBltOrder(0x09, true, 0, 0, 1, 1, 0x0f, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestDstBltOrder(0x09, true, 0, 0, 1, 1, 0x00), 0, 0))
	f.Add(mcsTestOrdersUpdateData(2, append(
		mcsTestDstBltOrder(0x09, true, 1, 1, 3, 2, rdpDstBltBlackness),
		mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderDeltaCoordinates, false, []byte{0x03}, nil, []byte{1, 0xff})...),
		0, 0))
	f.Add(mcsTestOrdersUpdateData(2, append(
		mcsTestDstBltOrder(0x09, true, 1, 1, 3, 2, rdpDstBltBlackness),
		mcsTestDstBltRawOrder(rdpOrderStandard|rdpOrderBounds|rdpOrderZeroFieldByteBit0, false, nil,
			[]byte{0x0f, 0, 0, 0, 0, 2, 0, 2, 0}, nil)...),
		0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestMultiDstBltOrder(0x09, true, 0, 0, 1, 1, rdpDstBltBlackness, 1, []byte{0x00, 1, 0, 1, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestMultiDstBltInsertBounds(
		mcsTestMultiDstBltOrder(0x0d, true, 0, 0, 1, 1, rdpDstBltInvert, 1, []byte{0x00, 0x7f, 0, 1, 1}),
		[4]int16{0, 0, 4, 4}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestMultiDstBltOrder(0x09, true, 0, 0, 1, 1, rdpDstBltBlackness, 1, []byte{0x00, 0x7f, 0, 1, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 1, 1, 0x11, 0x22, 0x33, 1, []byte{0x00, 1, 0, 1, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestMultiPatBltOrder(0x09, true, 0, 0, 1, 1, rdpPatBltPatCopy, [3]byte{}, [3]byte{0x11, 0x22, 0x33}, 1, []byte{0x00, 1, 0, 1, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestMultiPatBltOrderWithBounds(0x0d, []byte{0x0f, 1, 0, 1, 0, 6, 0, 6, 0}, true, 0, 0, 1, 1, rdpPatBltPatCopy, [3]byte{}, [3]byte{0x11, 0x22, 0x33}, 1, []byte{0x00, 1, 1, 1, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestMultiScrBltOrder(0x09, true, 0, 0, 1, 1, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 0, 1, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestMultiScrBltOrderWithBounds(0x0d, []byte{0x0f, 1, 0, 1, 0, 6, 0, 6, 0}, true, 0, 0, 1, 1, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 1, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestLineToOrder(0x09, true, 0, 0, 3, 2, 0x11, 0x22, 0x33), 0, 0))
	lineToNot := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToNot[17] = rdpROP2Not
	f.Add(mcsTestOrdersUpdateData(1, lineToNot, 0, 0))
	lineToXor := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToXor[17] = rdpROP2XorPen
	f.Add(mcsTestOrdersUpdateData(1, lineToXor, 0, 0))
	lineToNotXor := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToNotXor[17] = rdpROP2NotXorPen
	f.Add(mcsTestOrdersUpdateData(1, lineToNotXor, 0, 0))
	lineToNop := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToNop[17] = rdpROP2Nop
	f.Add(mcsTestOrdersUpdateData(1, lineToNop, 0, 0))
	lineToNotCopyPen := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToNotCopyPen[17] = rdpROP2NotCopyPen
	f.Add(mcsTestOrdersUpdateData(1, lineToNotCopyPen, 0, 0))
	lineToMaskPenNot := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToMaskPenNot[17] = rdpROP2MaskPenNot
	f.Add(mcsTestOrdersUpdateData(1, lineToMaskPenNot, 0, 0))
	lineToNotMergePen := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToNotMergePen[17] = rdpROP2NotMergePen
	f.Add(mcsTestOrdersUpdateData(1, lineToNotMergePen, 0, 0))
	lineToMaskPen := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToMaskPen[17] = rdpROP2MaskPen
	f.Add(mcsTestOrdersUpdateData(1, lineToMaskPen, 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 0, 0, 0x0d, 0, [3]byte{0x11, 0x22, 0x33}, 1, []byte{0x00, 1, 1}), 0, 0))
	polylineNot := mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2Not, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1})
	f.Add(mcsTestOrdersUpdateData(1, polylineNot, 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2XorPen, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2NotXorPen, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2Nop, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2NotCopyPen, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2MaskPenNot, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x06, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x06, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x07, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2NotXorPen, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x07, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2NotXorPen, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2Nop, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2Nop, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2NotCopyPen, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2NotCopyPen, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2MaskPenNot, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2MaskPenNot, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2MaskPen, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2MaskPen, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2MaskPen, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2NotMergePen, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2NotMergePen, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2NotMergePen, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	lineToMergeNotPen := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToMergeNotPen[17] = rdpROP2MergeNotPen
	f.Add(mcsTestOrdersUpdateData(1, lineToMergeNotPen, 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2MergeNotPen, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2MergeNotPen, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2MergeNotPen, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	lineToMaskNotPen := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToMaskNotPen[17] = rdpROP2MaskNotPen
	f.Add(mcsTestOrdersUpdateData(1, lineToMaskNotPen, 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2MaskNotPen, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2MaskNotPen, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2MaskNotPen, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33), 0, 0)) // R2_COPYPEN baseline.
	lineToBlack := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToBlack[17] = rdpROP2Black
	f.Add(mcsTestOrdersUpdateData(1, lineToBlack, 0, 0))
	lineToWhite := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x11, 0x22, 0x33)
	lineToWhite[17] = rdpROP2White
	f.Add(mcsTestOrdersUpdateData(1, lineToWhite, 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2Black, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2White, 0, [3]byte{0x11, 0x22, 0x33}, 2, []byte{0x00, 2, 1, 2, 1}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2Black, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestPolygonSCOrder(0x09, true, 1, 1, rdpROP2White, 0x01, [3]byte{0x11, 0x22, 0x33}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2Black, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, rdpROP2White, 0x01, [3]byte{0x11, 0x22, 0x33}), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestDstBltOrder(0x09, true, 0, 0, 1, 1, 0x55), 0, 0))
	f.Add(mcsTestOrdersUpdateData(1, mcsTestRDPRev2BitmapCacheOrder(0, 2, 2, mcsTestRDP2x2RawBitmap()), 0, 0))
	f.Add(mcsTestOrdersUpdateData(2, append(mcsTestRDPRev2BitmapCacheOrder(0, 2, 2, mcsTestRDP2x2RawBitmap()), mcsTestRDPMemBltOrder(0, 0, 0, 0, 2, 2, 0xcc, 0, 0)...), 0, 0))
	f.Add(mcsTestOrdersUpdateData(2, append(mcsTestRDPRev3BitmapCacheOrder(0, 2, 2, mcsTestRDP2x2RawBitmap()), mcsTestRDPMem3BltOrder(0, 0, 0, 0, 2, 2, 0xf0, 0, 0, [3]byte{1, 2, 3}, 0)...), 0, 0))
	f.Add([]byte("not an orders update"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _, _ = parseRDPOrdersUpdateData(data, 64, 64, rdpPrimaryOrderState{})
	})
}

func mcsTestOrdersUpdateData(orderCount uint16, orders []byte, padA, padB byte) []byte {
	data := make([]byte, 6)
	data[0], data[1], data[4], data[5] = padA, 0, padB, 0
	binary.LittleEndian.PutUint16(data[2:4], orderCount)
	return append(data, orders...)
}

func mcsTestPolygonCBOrder(startX, startY int16, brushIndex byte, codedPoints []byte) []byte {
	out := []byte{0x09, rdpOrderPolygonCB, 0xff, 0x1b}
	var coord [2]byte
	binary.LittleEndian.PutUint16(coord[:], uint16(startX))
	out = append(out, coord[:]...)
	binary.LittleEndian.PutUint16(coord[:], uint16(startY))
	out = append(out, coord[:]...)
	out = append(out, rdpROP2CopyPen, 0x01, 0, 0, 0, 0x11, 0x22, 0x33, 1, 0xff, 0x85, brushIndex, 3, byte(len(codedPoints)))
	return append(out, codedPoints...)
}

func mcsTestEllipseCBOrder(left, top, right, bottom int16, brushIndex byte) []byte {
	out := []byte{0x09, rdpOrderEllipseCB, 0xff, 0x0f}
	for _, value := range []int16{left, top, right, bottom} {
		var coord [2]byte
		binary.LittleEndian.PutUint16(coord[:], uint16(value))
		out = append(out, coord[:]...)
	}
	return append(out, rdpROP2CopyPen, 0x01, 0, 0, 0, 0x11, 0x22, 0x33, 1, 0xff, 0x85, brushIndex)
}

func mcsTestOrderWithBounds(order []byte, controlFlags byte, encodedBounds []byte) []byte {
	copyOrder := append([]byte(nil), order...)
	copyOrder[0] |= controlFlags
	if len(encodedBounds) == 0 {
		return copyOrder
	}
	out := append([]byte(nil), copyOrder[:4]...)
	out = append(out, encodedBounds...)
	return append(out, copyOrder[4:]...)
}

func mcsTestColorBrushState(index byte) rdpPrimaryOrderState {
	pixels := make([]byte, 8*8*4)
	for i := 0; i < 64; i++ {
		pixels[i*4], pixels[i*4+1], pixels[i*4+2], pixels[i*4+3] = byte(i), 0x34, 0x56, 0xff
	}
	return rdpPrimaryOrderState{brushCache: &rdpBrushCacheState{
		mono:  make(map[byte]rdpCachedBrush),
		color: map[byte]rdpCachedBrush{index: {format: rdpBrushFormat24BPP, pixels: pixels}},
	}}
}

func TestParseRDPOrdersUpdateDecodesPolygonCBFromCachedColorBrush(t *testing.T) {
	state := mcsTestColorBrushState(7)
	order := mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	update, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 16, 16, 32, state)
	if err != nil || len(update.Rectangles) != 1 || !next.polygonCBUsed {
		t.Fatalf("PolygonCB update=%+v state=%+v err=%v", update, next, err)
	}
	rect := update.Rectangles[0]
	if rect.operation != rdpBitmapRectanglePolygon || len(rect.patternPixels) != 256 || rect.polygonROP2 != rdpROP2CopyPen {
		t.Fatalf("PolygonCB rectangle=%+v", rect)
	}
}

func TestParseRDPOrdersUpdateDecodesEllipseCBFromCachedColorBrush(t *testing.T) {
	state := mcsTestColorBrushState(9)
	order := mcsTestEllipseCBOrder(1, 1, 5, 5, 9)
	update, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 16, 16, 32, state)
	if err != nil || len(update.Rectangles) != 1 || !next.ellipseCBUsed {
		t.Fatalf("EllipseCB update=%+v state=%+v err=%v", update, next, err)
	}
	rect := update.Rectangles[0]
	if rect.operation != rdpBitmapRectangleEllipse || len(rect.patternPixels) != 256 || rect.ellipseROP2 != rdpROP2CopyPen {
		t.Fatalf("EllipseCB rectangle=%+v", rect)
	}
}

func mcsTestMonoBrushState(index byte) rdpPrimaryOrderState {
	return rdpPrimaryOrderState{brushCache: &rdpBrushCacheState{
		mono:  map[byte]rdpCachedBrush{index: {format: rdpBrushFormat1BPP, pixels: []byte{0, 0, 0, 0, 0, 0xa0, 0, 0}}},
		color: make(map[byte]rdpCachedBrush),
	}}
}

func TestParseRDPOrdersUpdateDecodesPolygonCBAndEllipseCBFromCachedMonoBrush(t *testing.T) {
	for name, order := range map[string][]byte{
		"polygon": mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}),
		"ellipse": mcsTestEllipseCBOrder(1, 1, 5, 5, 9),
	} {
		t.Run(name, func(t *testing.T) {
			index := byte(7)
			styleOffset := 18
			if name == "ellipse" {
				index, styleOffset = 9, 22
			}
			order = append([]byte(nil), order...)
			order[styleOffset] = 0x80 | rdpBrushFormat1BPP
			state := mcsTestMonoBrushState(index)
			update, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 16, 16, 32, state)
			if err != nil || len(update.Rectangles) != 1 {
				t.Fatalf("mono CB update=%+v state=%+v err=%v", update, next, err)
			}
			if name == "polygon" && !next.polygonCBUsed || name == "ellipse" && !next.ellipseCBUsed {
				t.Fatalf("CB usage not recorded: %+v", next)
			}
			pattern := update.Rectangles[0].patternPixels
			foreground := []byte{0x11, 0x22, 0x33, 0xff}
			background := []byte{0, 0, 0, 0xff}
			foregroundOffset := (2 * 8) * 4
			backgroundOffset := foregroundOffset + 4
			if len(pattern) != 8*8*4 || !bytes.Equal(pattern[foregroundOffset:foregroundOffset+4], foreground) ||
				!bytes.Equal(pattern[backgroundOffset:backgroundOffset+4], background) {
				t.Fatalf("mono brush was not expanded using ForeColor/BackColor: %x", pattern[foregroundOffset:foregroundOffset+8])
			}
		})
	}
}

func TestParseRDPOrdersUpdateRejectsMalformedCachedBrushOrders(t *testing.T) {
	polygon := mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	ellipse := mcsTestEllipseCBOrder(1, 1, 5, 5, 9)
	cases := []struct {
		name  string
		order []byte
		index byte
	}{
		{name: "polygon inline brush extra", order: append(append([]byte(nil), polygon...), make([]byte, 7)...), index: 7},
		{name: "polygon missing mono cache entry", order: append([]byte(nil), polygon...), index: 7},
		{name: "polygon unsupported brush format", order: append([]byte(nil), polygon...), index: 7},
		{name: "polygon invalid cache index", order: append([]byte(nil), polygon...), index: 7},
		{name: "polygon trailing bytes", order: append(append([]byte(nil), polygon...), 0), index: 7},
		{name: "ellipse inline brush extra", order: append(append([]byte(nil), ellipse...), make([]byte, 7)...), index: 9},
		{name: "ellipse missing mono cache entry", order: append([]byte(nil), ellipse...), index: 9},
		{name: "ellipse unsupported brush format", order: append([]byte(nil), ellipse...), index: 9},
		{name: "ellipse invalid cache index", order: append([]byte(nil), ellipse...), index: 9},
		{name: "ellipse trailing bytes", order: append(append([]byte(nil), ellipse...), 0), index: 9},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			order := append([]byte(nil), test.order...)
			switch test.name {
			case "polygon inline brush extra":
				order[3] |= 0x04 // BrushExtra field must remain absent for cached brushes.
			case "polygon missing mono cache entry":
				order[18] = 0x81
			case "polygon unsupported brush format":
				order[18] = 0x82
			case "polygon invalid cache index":
				order[19] = 64
			case "ellipse inline brush extra":
				order[3] |= 0x10 // BrushExtra field must remain absent for cached brushes.
			case "ellipse missing mono cache entry":
				order[22] = 0x81
			case "ellipse unsupported brush format":
				order[22] = 0x82
			case "ellipse invalid cache index":
				order[23] = 64
			}
			state := mcsTestColorBrushState(test.index)
			if _, _, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 16, 16, 32, state); err == nil {
				t.Fatal("malformed cached-brush order was accepted")
			}
		})
	}
}

func TestParseRDPOrdersUpdateRejectsCBWithoutCachedBrush(t *testing.T) {
	for name, order := range map[string][]byte{
		"polygon": mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}),
		"ellipse": mcsTestEllipseCBOrder(1, 1, 5, 5, 9),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 16, 16, 32, rdpPrimaryOrderState{}); err == nil {
				t.Fatal("CB order without a cached brush was accepted")
			}
		})
	}
}

func TestReadBitmapUpdateOverTLSRetainsPrimaryOrderType(t *testing.T) {
	certificate, roots, _ := rdpTestCertificate(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	const shareID = uint32(0x000103ea)
	first := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestDstBltOrder(0x09, true, 0, 0, 1, 1, 0x00))
	second := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestPatBltOrder(0x09, true, 1, 0, 1, 1, 0xf0, [3]byte{1, 2, 3}, [3]byte{0x11, 0x22, 0x33}, 0))
	third := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestOpaqueRectOrder(0x09, true, 2, 0, 1, 1, 0xaa, 0xbb, 0xcc))
	fourth := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestScrBltOrder(0x09, true, 3, 0, 1, 1, 0xcc, 0, 0))
	fifth := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestMultiDstBltOrder(0x09, true, 4, 0, 1, 1, rdpDstBltBlackness, 1, []byte{0x00, 1, 0, 1, 1}))
	sixth := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestMultiOpaqueRectOrder(0x09, true, 5, 0, 1, 1, 0x11, 0x22, 0x33, 1, []byte{0x00, 1, 0, 1, 1}))
	seventh := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestMultiPatBltOrder(0x09, true, 6, 0, 1, 1, rdpPatBltPatCopy, [3]byte{}, [3]byte{0x44, 0x55, 0x66}, 1, []byte{0x00, 1, 0, 1, 1}))
	eighth := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestMultiScrBltOrder(0x09, true, 1, 1, 1, 1, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 1, 1, 1}))
	ninth := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x12, 0x34, 0x56))
	tenth := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2XorPen, 0, [3]byte{0x21, 0x43, 0x65}, 1, []byte{0x00, 1, 1}))
	eleventh := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{0x12, 0x34, 0x56}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}))
	twelfth := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{0x21, 0x43, 0x65}))
	lineToBlack := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x12, 0x34, 0x56)
	lineToBlack[17] = rdpROP2Black
	thirteenth := mcsTestOrdersUpdatePacket(shareID, 1, lineToBlack)
	fourteenth := mcsTestOrdersUpdatePacket(shareID, 1, mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2White, 0, [3]byte{0x21, 0x43, 0x65}, 2, []byte{0x00, 2, 1, 2, 1}))
	nopLine := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x21, 0x43, 0x65)
	nopLine[17] = rdpROP2Nop
	fifteenth := mcsTestOrdersUpdatePacket(shareID, 1, nopLine)
	notCopyPenLine := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x21, 0x43, 0x65)
	notCopyPenLine[17] = rdpROP2NotCopyPen
	sixteenth := mcsTestOrdersUpdatePacket(shareID, 1, notCopyPenLine)
	maskPenNotLine := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x21, 0x43, 0x65)
	maskPenNotLine[17] = rdpROP2MaskPenNot
	seventeenth := mcsTestOrdersUpdatePacket(shareID, 1, maskPenNotLine)
	maskPenLine := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x21, 0x43, 0x65)
	maskPenLine[17] = rdpROP2MaskPen
	eighteenth := mcsTestOrdersUpdatePacket(shareID, 1, maskPenLine)
	notMergePenLine := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x21, 0x43, 0x65)
	notMergePenLine[17] = rdpROP2NotMergePen
	nineteenth := mcsTestOrdersUpdatePacket(shareID, 1, notMergePenLine)
	mergeNotPenLine := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x21, 0x43, 0x65)
	mergeNotPenLine[17] = rdpROP2MergeNotPen
	twentieth := mcsTestOrdersUpdatePacket(shareID, 1, mergeNotPenLine)
	maskNotPenLine := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x21, 0x43, 0x65)
	maskNotPenLine[17] = rdpROP2MaskNotPen
	twentyFirst := mcsTestOrdersUpdatePacket(shareID, 1, maskNotPenLine)
	serverResult := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			serverResult <- acceptErr
			return
		}
		defer conn.Close()
		tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
		defer tlsConn.Close()
		if acceptErr = tlsConn.Handshake(); acceptErr == nil {
			acceptErr = writeFull(tlsConn, first)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, second)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, third)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, fourth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, fifth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, sixth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, seventh)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, eighth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, ninth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, tenth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, eleventh)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, twelfth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, thirteenth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, fourteenth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, fifteenth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, sixteenth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, seventeenth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, eighteenth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, nineteenth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, twentieth)
		}
		if acceptErr == nil {
			acceptErr = writeFull(tlsConn, twentyFirst)
		}
		serverResult <- acceptErr
	}()

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tlsConn := tls.Client(conn, &tls.Config{RootCAs: roots, ServerName: "rdp.test", MinVersion: tls.VersionTLS12})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatal(err)
	}
	session := &CredSSPClientSession{
		transport:               &Transport{Conn: tlsConn},
		connectionFinalized:     true,
		capabilitiesExchanged:   true,
		primaryOrdersEnabled:    true, // Simulates future Confirm Active order negotiation.
		patBltOpaqueRectEnabled: true, // Shared negotiation index 1.
		dstBltEnabled:           true, // DstBlt has its own independent negotiation index.
		scrBltEnabled:           true, // ScrBlt has its own independent negotiation index.
		multiDstBltEnabled:      true, // MultiDstBlt has its own independent negotiation index 15.
		multiOpaqueRectEnabled:  true, // MultiOpaqueRect has its own independent negotiation index 18.
		multiPatBltEnabled:      true, // MultiPatBlt has its own independent negotiation index 16.
		multiScrBltEnabled:      true, // MultiScrBlt has its own independent negotiation index 17.
		lineToEnabled:           true, // LineTo has its own independent negotiation index 8.
		polylineEnabled:         true, // Polyline has its own independent negotiation index 22.
		polygonSCEnabled:        true, // PolygonSC has its own independent negotiation index 20.
		ellipseSCEnabled:        true, // EllipseSC has its own independent negotiation index 25.
		mcsResponse:             MCSConnectResponse{IOChannelID: mcsGlobalChannelID},
		serverCapabilities:      RDPServerCapabilities{ShareID: shareID, DesktopWidth: 8, DesktopHeight: 8},
	}
	for i, want := range [][]byte{{0x00, 0x00, 0x00, 0xff}, {0x11, 0x22, 0x33, 0xff}, {0xaa, 0xbb, 0xcc, 0xff}} {
		update, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
		if readErr != nil || len(update.Rectangles) != 1 || string(update.Rectangles[0].Pixels) != string(want) {
			t.Fatalf("ReadBitmapUpdate #%d = %+v, err=%v", i, update, readErr)
		}
	}
	scrBltUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(scrBltUpdate.Rectangles) != 1 || scrBltUpdate.Rectangles[0].operation != rdpBitmapRectangleScrCopy {
		t.Fatalf("ReadBitmapUpdate ScrBlt = %+v, err=%v", scrBltUpdate, readErr)
	}
	multiDstUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(multiDstUpdate.Rectangles) != 1 || !session.primaryOrderState.multiDstBltUsed {
		t.Fatalf("ReadBitmapUpdate MultiDstBlt = %+v, state=%+v, err=%v", multiDstUpdate, session.primaryOrderState, readErr)
	}
	multiOpaqueUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(multiOpaqueUpdate.Rectangles) != 1 || !session.primaryOrderState.multiOpaqueRectUsed ||
		!bytes.Equal(multiOpaqueUpdate.Rectangles[0].Pixels, []byte{0x11, 0x22, 0x33, 0xff}) {
		t.Fatalf("ReadBitmapUpdate MultiOpaqueRect = %+v, state=%+v, err=%v", multiOpaqueUpdate, session.primaryOrderState, readErr)
	}
	multiPatUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(multiPatUpdate.Rectangles) != 1 || !session.primaryOrderState.multiPatBltUsed ||
		!bytes.Equal(multiPatUpdate.Rectangles[0].Pixels, []byte{0x44, 0x55, 0x66, 0xff}) {
		t.Fatalf("ReadBitmapUpdate MultiPatBlt = %+v, state=%+v, err=%v", multiPatUpdate, session.primaryOrderState, readErr)
	}
	multiScrUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(multiScrUpdate.Rectangles) != 1 || !session.primaryOrderState.multiScrBltUsed ||
		multiScrUpdate.Rectangles[0].operation != rdpBitmapRectangleScrCopy {
		t.Fatalf("ReadBitmapUpdate MultiScrBlt = %+v, state=%+v, err=%v", multiScrUpdate, session.primaryOrderState, readErr)
	}
	lineUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(lineUpdate.Rectangles) != 1 || !session.primaryOrderState.lineToUsed ||
		lineUpdate.Rectangles[0].operation != rdpBitmapRectangleLine {
		t.Fatalf("ReadBitmapUpdate LineTo = %+v, state=%+v, err=%v", lineUpdate, session.primaryOrderState, readErr)
	}
	polylineUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(polylineUpdate.Rectangles) != 1 || !session.primaryOrderState.polylineUsed ||
		polylineUpdate.Rectangles[0].operation != rdpBitmapRectangleLine || polylineUpdate.Rectangles[0].lineROP2 != rdpROP2XorPen {
		t.Fatalf("ReadBitmapUpdate Polyline = %+v, state=%+v, err=%v", polylineUpdate, session.primaryOrderState, readErr)
	}
	polygonUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(polygonUpdate.Rectangles) != 1 || !session.primaryOrderState.polygonSCUsed ||
		polygonUpdate.Rectangles[0].operation != rdpBitmapRectanglePolygon {
		t.Fatalf("ReadBitmapUpdate PolygonSC = %+v, state=%+v, err=%v", polygonUpdate, session.primaryOrderState, readErr)
	}
	ellipseUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(ellipseUpdate.Rectangles) != 1 || !session.primaryOrderState.ellipseSCUsed ||
		ellipseUpdate.Rectangles[0].operation != rdpBitmapRectangleEllipse {
		t.Fatalf("ReadBitmapUpdate EllipseSC = %+v, state=%+v, err=%v", ellipseUpdate, session.primaryOrderState, readErr)
	}
	lineBlackUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(lineBlackUpdate.Rectangles) != 1 || lineBlackUpdate.Rectangles[0].lineROP2 != rdpROP2Black {
		t.Fatalf("ReadBitmapUpdate LineTo R2_BLACK = %+v, err=%v", lineBlackUpdate, readErr)
	}
	polylineWhiteUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(polylineWhiteUpdate.Rectangles) != 2 ||
		polylineWhiteUpdate.Rectangles[0].lineROP2 != rdpROP2White || polylineWhiteUpdate.Rectangles[1].lineROP2 != rdpROP2White {
		t.Fatalf("ReadBitmapUpdate Polyline R2_WHITE = %+v, err=%v", polylineWhiteUpdate, readErr)
	}
	nopLineUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(nopLineUpdate.Rectangles) != 1 || nopLineUpdate.Rectangles[0].lineROP2 != rdpROP2Nop {
		t.Fatalf("ReadBitmapUpdate LineTo R2_NOP = %+v, err=%v", nopLineUpdate, readErr)
	}
	notCopyPenUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(notCopyPenUpdate.Rectangles) != 1 || notCopyPenUpdate.Rectangles[0].lineROP2 != rdpROP2NotCopyPen {
		t.Fatalf("ReadBitmapUpdate LineTo R2_NOTCOPYPEN = %+v, err=%v", notCopyPenUpdate, readErr)
	}
	maskPenUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(maskPenUpdate.Rectangles) != 1 || maskPenUpdate.Rectangles[0].lineROP2 != rdpROP2MaskPenNot {
		t.Fatalf("ReadBitmapUpdate LineTo R2_MASKPENNOT = %+v, err=%v", maskPenUpdate, readErr)
	}
	maskPenNextUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(maskPenNextUpdate.Rectangles) != 1 || maskPenNextUpdate.Rectangles[0].lineROP2 != rdpROP2MaskPen {
		t.Fatalf("ReadBitmapUpdate LineTo R2_MASKPEN = %+v, err=%v", maskPenNextUpdate, readErr)
	}
	notMergePenUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(notMergePenUpdate.Rectangles) != 1 || notMergePenUpdate.Rectangles[0].lineROP2 != rdpROP2NotMergePen {
		t.Fatalf("ReadBitmapUpdate LineTo R2_NOTMERGEPEN = %+v, err=%v", notMergePenUpdate, readErr)
	}
	mergeNotPenUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(mergeNotPenUpdate.Rectangles) != 1 || mergeNotPenUpdate.Rectangles[0].lineROP2 != rdpROP2MergeNotPen {
		t.Fatalf("ReadBitmapUpdate LineTo R2_MERGENOTPEN = %+v, err=%v", mergeNotPenUpdate, readErr)
	}
	maskNotPenUpdate, readErr := session.ReadBitmapUpdate(context.Background(), time.Second)
	if readErr != nil || len(maskNotPenUpdate.Rectangles) != 1 || maskNotPenUpdate.Rectangles[0].lineROP2 != rdpROP2MaskNotPen {
		t.Fatalf("ReadBitmapUpdate LineTo R2_MASKNOTPEN = %+v, err=%v", maskNotPenUpdate, readErr)
	}
	if serverErr := <-serverResult; serverErr != nil {
		t.Fatal(serverErr)
	}
	session.Close()
}

func mcsTestOrdersUpdatePacket(shareID uint32, orderCount uint16, orders []byte) []byte {
	userData := mcsTestOrdersShareData(shareID, orderCount, orders, 0, 0)
	mcs := []byte{mcsSendDataIndication, 0, 1, 0x03, 0xeb, 0x70}
	mcs = appendPERLength(mcs, len(userData))
	mcs = append(mcs, userData...)
	packet := make([]byte, 7+len(mcs))
	packet[0], packet[1] = 3, 0
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
	copy(packet[4:7], []byte{2, 0xf0, 0x80})
	copy(packet[7:], mcs)
	return packet
}

func TestRDPFramebufferAppliesOpaqueRectOrder(t *testing.T) {
	order := mcsTestOpaqueRectOrder(0x09, true, 2, 3, 2, 2, 0x12, 0x34, 0x56)
	update, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, order, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	message, err := framebuffer.Apply(update, time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for y := 3; y < 5; y++ {
		for x := 2; x < 4; x++ {
			r, g, b, a := decoded.At(x, y).RGBA()
			if r != 0x12*257 || g != 0x34*257 || b != 0x56*257 || a != 0xffff {
				t.Fatalf("pixel (%d,%d) = (%x,%x,%x,%x)", x, y, r, g, b, a)
			}
		}
	}
	if r, g, b, a := decoded.At(0, 0).RGBA(); r != 0 || g != 0 || b != 0 || a != 0xffff {
		t.Fatalf("untouched pixel = (%x,%x,%x,%x), want opaque black", r, g, b, a)
	}
}

func TestRDPFramebufferAppliesDstBltOrder(t *testing.T) {
	for _, test := range []struct {
		name  string
		rop   byte
		color [3]byte
	}{
		{name: "BLACKNESS", rop: 0x00, color: [3]byte{0x00, 0x00, 0x00}},
		{name: "WHITENESS", rop: 0xff, color: [3]byte{0xff, 0xff, 0xff}},
	} {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestDstBltOrder(0x09, true, 2, 3, 2, 2, test.rop)
			update, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, order, 0, 0), 0x000103ea, 8, 8)
			if err != nil {
				t.Fatal(err)
			}
			framebuffer, err := NewRDPFramebuffer(8, 8)
			if err != nil {
				t.Fatal(err)
			}
			message, err := framebuffer.Apply(update, time.Unix(3, 0))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := png.Decode(bytes.NewReader(message.PNG))
			if err != nil {
				t.Fatal(err)
			}
			for y := 3; y < 5; y++ {
				for x := 2; x < 4; x++ {
					r, g, b, a := decoded.At(x, y).RGBA()
					if r != uint32(test.color[0])*257 || g != uint32(test.color[1])*257 || b != uint32(test.color[2])*257 || a != 0xffff {
						t.Fatalf("pixel (%d,%d) = (%x,%x,%x,%x)", x, y, r, g, b, a)
					}
				}
			}
		})
	}
}

func TestRDPFramebufferAppliesDstInvertOperation(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	seedOrder := mcsTestPatBltOrder(0x01, false, 2, 3, 2, 2, 0xf0, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0)
	seedUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, seedOrder, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := framebuffer.Apply(seedUpdate, time.Unix(4, 0)); err != nil {
		t.Fatal(err)
	}

	invertOrder := mcsTestDstBltOrder(0x09, true, 2, 3, 2, 2, 0x55)
	invertUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, invertOrder, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(invertUpdate.Rectangles) != 1 || len(invertUpdate.Rectangles[0].Pixels) != 0 {
		t.Fatalf("DSTINVERT update = %+v", invertUpdate)
	}
	message, err := framebuffer.Apply(invertUpdate, time.Unix(5, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for y := 3; y < 5; y++ {
		for x := 2; x < 4; x++ {
			r, g, b, a := decoded.At(x, y).RGBA()
			if r != 0xed*257 || g != 0xcb*257 || b != 0xa9*257 || a != 0xffff {
				t.Fatalf("inverted pixel (%d,%d) = (%x,%x,%x,%x)", x, y, r, g, b, a)
			}
		}
	}
}

func TestRDPFramebufferAppliesPatInvertOperation(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	seedOrder := mcsTestPatBltOrder(0x01, false, 2, 3, 2, 2, 0xf0, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0)
	seedUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, seedOrder, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := framebuffer.Apply(seedUpdate, time.Unix(6, 0)); err != nil {
		t.Fatal(err)
	}

	invertOrder := mcsTestPatBltOrder(0x09, true, 2, 3, 2, 2, 0x5a, [3]byte{}, [3]byte{0x0f, 0xf0, 0xaa}, 0)
	invertUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, invertOrder, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(invertUpdate.Rectangles) != 1 {
		t.Fatalf("PATINVERT update = %+v", invertUpdate)
	}
	message, err := framebuffer.Apply(invertUpdate, time.Unix(7, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for y := 3; y < 5; y++ {
		for x := 2; x < 4; x++ {
			r, g, b, a := decoded.At(x, y).RGBA()
			if r != 0x1d*257 || g != 0xc4*257 || b != 0xfc*257 || a != 0xffff {
				t.Fatalf("PATINVERT pixel (%d,%d) = (%x,%x,%x,%x)", x, y, r, g, b, a)
			}
		}
	}
}

func TestRDPFramebufferAppliesNotPatCopy(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	seedOrder := mcsTestPatBltOrder(0x01, false, 2, 3, 2, 2, 0xf0, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0)
	seedUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, seedOrder, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := framebuffer.Apply(seedUpdate, time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}

	order := mcsTestPatBltOrder(0x09, true, 2, 3, 2, 2, 0x0f, [3]byte{}, [3]byte{0x0f, 0xf0, 0xaa}, 0)
	update, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, order, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	message, err := framebuffer.Apply(update, time.Unix(11, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for y := 3; y < 5; y++ {
		for x := 2; x < 4; x++ {
			r, g, b, a := decoded.At(x, y).RGBA()
			if r != 0xf0*257 || g != 0x0f*257 || b != 0x55*257 || a != 0xffff {
				t.Fatalf("NOTPATCOPY pixel (%d,%d) = (%x,%x,%x,%x)", x, y, r, g, b, a)
			}
		}
	}
}

func TestRDPFramebufferAppliesOverlappingScrBltSourceCopy(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(1, 3)
	if err != nil {
		t.Fatal(err)
	}
	seed := RDPBitmapUpdate{Rectangles: []RDPBitmapRectangle{{
		Width: 1, Height: 3, Pixels: []byte{
			0x10, 0x20, 0x30, 0xff,
			0x40, 0x50, 0x60, 0xff,
			0x70, 0x80, 0x90, 0xff,
		},
	}}}
	if _, err := framebuffer.Apply(seed, time.Unix(12, 0)); err != nil {
		t.Fatal(err)
	}
	order := mcsTestScrBltOrder(0x09, true, 0, 1, 1, 2, 0xcc, 0, 0)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 1, 3, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.scrBltUsed {
		t.Fatalf("ScrBlt negotiation state = %+v", state)
	}
	message, err := framebuffer.Apply(update, time.Unix(13, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	want := []color.RGBA{
		{R: 0x10, G: 0x20, B: 0x30, A: 0xff},
		{R: 0x10, G: 0x20, B: 0x30, A: 0xff},
		{R: 0x40, G: 0x50, B: 0x60, A: 0xff},
	}
	for y, expected := range want {
		if got := color.RGBAModel.Convert(decoded.At(0, y)).(color.RGBA); got != expected {
			t.Fatalf("overlapping ScrBlt pixel %d = %#v, want %#v", y, got, expected)
		}
	}
}

func TestRDPFramebufferAppliesMultiOpaqueRect(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	order := mcsTestMultiOpaqueRectOrder(0x09, true, 0, 0, 2, 2, 0x12, 0x34, 0x56, 2, []byte{0x05, 1, 1, 2, 2, 3, 1})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiOpaqueRectUsed || len(update.Rectangles) != 2 {
		t.Fatalf("MultiOpaqueRect = %+v, state=%+v", update, state)
	}
	message, err := framebuffer.Apply(update, time.Unix(20, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range [][2]int{{1, 1}, {2, 2}, {4, 1}} {
		r, g, b, a := decoded.At(point[0], point[1]).RGBA()
		if r != 0x12*257 || g != 0x34*257 || b != 0x56*257 || a != 0xffff {
			t.Fatalf("MultiOpaqueRect pixel %v = (%x,%x,%x,%x)", point, r, g, b, a)
		}
	}
	if got := color.RGBAModel.Convert(decoded.At(0, 0)).(color.RGBA); got != (color.RGBA{A: 0xff}) {
		t.Fatalf("unpainted pixel = %+v, want opaque black", got)
	}
}

func TestRDPFramebufferAppliesPolyline(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	order := mcsTestPolylineOrder(0x09, true, 1, 1, 0x0d, 0, [3]byte{0x12, 0x34, 0x56}, 2, []byte{0x00, 2, 1, 2, 1})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.polylineUsed || len(update.Rectangles) != 2 {
		t.Fatalf("Polyline update = %+v, state=%+v", update, state)
	}
	message, err := framebuffer.Apply(update, time.Unix(60, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	painted := map[[2]int]bool{{1, 1}: true, {2, 1}: true, {3, 2}: true, {4, 2}: true}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			got := color.RGBAModel.Convert(decoded.At(x, y)).(color.RGBA)
			if painted[[2]int{x, y}] {
				if got != (color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}) {
					t.Fatalf("polyline pixel (%d,%d) = %#v", x, y, got)
				}
			} else if got != (color.RGBA{A: 0xff}) {
				t.Fatalf("unpainted pixel (%d,%d) = %#v", x, y, got)
			}
		}
	}
}

func TestRDPFramebufferAppliesLineTo(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	order := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 0x12, 0x34, 0x56)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.lineToUsed || len(update.Rectangles) != 1 {
		t.Fatalf("LineTo update = %+v, state=%+v", update, state)
	}
	message, err := framebuffer.Apply(update, time.Unix(50, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	painted := map[[2]int]bool{{1, 1}: true, {2, 1}: true, {3, 2}: true, {4, 2}: true}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			got := color.RGBAModel.Convert(decoded.At(x, y)).(color.RGBA)
			if painted[[2]int{x, y}] {
				if got != (color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}) {
					t.Fatalf("line pixel (%d,%d) = %#v", x, y, got)
				}
			} else if got != (color.RGBA{A: 0xff}) {
				t.Fatalf("unpainted pixel (%d,%d) = %#v", x, y, got)
			}
		}
	}
}

func TestRDPFramebufferAppliesMultiScrBltSourceOffsets(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 4)
	if err != nil {
		t.Fatal(err)
	}
	pixels := make([]byte, 8*2*4)
	for y := 0; y < 2; y++ {
		for x := 0; x < 8; x++ {
			offset := (y*8 + x) * 4
			pixels[offset], pixels[offset+1], pixels[offset+2], pixels[offset+3] = byte(x*10+1), byte(y*20+2), byte(x+y+3), 0xff
		}
	}
	seed := RDPBitmapUpdate{Rectangles: []RDPBitmapRectangle{{X: 0, Y: 0, Width: 8, Height: 2, Pixels: pixels}}}
	if _, err := framebuffer.Apply(seed, time.Unix(40, 0)); err != nil {
		t.Fatal(err)
	}
	order := mcsTestMultiScrBltOrder(0x09, true, 1, 1, 2, 2, rdpScrBltSrcCopy, 0, 0, 2, []byte{0x05, 1, 1, 2, 2, 3, 1})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 4, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiScrBltUsed || len(update.Rectangles) != 2 {
		t.Fatalf("MultiScrBlt update = %+v, state=%+v", update, state)
	}
	message, err := framebuffer.Apply(update, time.Unix(41, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		destination [2]int
		source      [2]int
	}{
		{destination: [2]int{1, 1}, source: [2]int{0, 0}},
		{destination: [2]int{2, 2}, source: [2]int{1, 1}},
		{destination: [2]int{4, 1}, source: [2]int{3, 0}},
		{destination: [2]int{4, 2}, source: [2]int{3, 1}},
	} {
		got := color.RGBAModel.Convert(decoded.At(check.destination[0], check.destination[1])).(color.RGBA)
		want := color.RGBA{R: byte(check.source[0]*10 + 1), G: byte(check.source[1]*20 + 2), B: byte(check.source[0] + check.source[1] + 3), A: 0xff}
		if got != want {
			t.Fatalf("MultiScrBlt destination %v = %#v, want source %v (%#v)", check.destination, got, check.source, want)
		}
	}
}

func TestRDPFramebufferAppliesMultiPatBltPatInvert(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	seed := mcsTestPatBltOrder(0x09, true, 1, 1, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0)
	seedUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, seed, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := framebuffer.Apply(seedUpdate, time.Unix(30, 0)); err != nil {
		t.Fatal(err)
	}
	order := mcsTestMultiPatBltOrder(0x09, true, 0, 0, 2, 2, rdpPatBltPatInvert, [3]byte{}, [3]byte{0x0f, 0xf0, 0xaa}, 2, []byte{0x05, 1, 1, 2, 2, 3, 1})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if !state.multiPatBltUsed || len(update.Rectangles) != 2 {
		t.Fatalf("MultiPatBlt update = %+v, state=%+v", update, state)
	}
	message, err := framebuffer.Apply(update, time.Unix(31, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range [][2]int{{1, 1}, {2, 2}} {
		got := color.RGBAModel.Convert(decoded.At(point[0], point[1])).(color.RGBA)
		if got != (color.RGBA{R: 0x1d, G: 0xc4, B: 0xfc, A: 0xff}) {
			t.Fatalf("PATINVERT pixel %v = %#v", point, got)
		}
	}
	for _, point := range [][2]int{{4, 1}, {4, 2}} {
		got := color.RGBAModel.Convert(decoded.At(point[0], point[1])).(color.RGBA)
		if got != (color.RGBA{R: 0x0f, G: 0xf0, B: 0xaa, A: 0xff}) {
			t.Fatalf("PATINVERT pixel %v = %#v", point, got)
		}
	}
}

func TestRDPFramebufferAppliesClippedMultiDstBltROP(t *testing.T) {
	for _, test := range []struct {
		name string
		rop  byte
		want color.RGBA
	}{
		{name: "BLACKNESS", rop: rdpDstBltBlackness, want: color.RGBA{A: 0xff}},
		{name: "WHITENESS", rop: rdpDstBltWhiteness, want: color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}},
		{name: "DSTINVERT", rop: rdpDstBltInvert, want: color.RGBA{R: 0xed, G: 0xcb, B: 0xa9, A: 0xff}},
	} {
		t.Run(test.name, func(t *testing.T) {
			framebuffer, err := NewRDPFramebuffer(4, 4)
			if err != nil {
				t.Fatal(err)
			}
			seed := mcsTestPatBltOrder(0x09, true, 0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0)
			seedUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, seed, 0, 0), 0x000103ea, 4, 4)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := framebuffer.Apply(seedUpdate, time.Unix(40, 0)); err != nil {
				t.Fatal(err)
			}
			order := mcsTestMultiDstBltOrder(0x0d, true, 0, 0, 2, 2, test.rop, 1, []byte{0x00, 0, 0, 2, 2})
			order = mcsTestMultiDstBltInsertBounds(order, [4]int16{1, 1, 1, 1})
			update, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 4, 4, rdpPrimaryOrderState{})
			if err != nil {
				t.Fatal(err)
			}
			if len(update.Rectangles) != 1 || [4]uint16{update.Rectangles[0].X, update.Rectangles[0].Y, update.Rectangles[0].Width, update.Rectangles[0].Height} != [4]uint16{1, 1, 1, 1} {
				t.Fatalf("clipped update = %+v", update)
			}
			message, err := framebuffer.Apply(update, time.Unix(41, 0))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := png.Decode(bytes.NewReader(message.PNG))
			if err != nil {
				t.Fatal(err)
			}
			if got := color.RGBAModel.Convert(decoded.At(1, 1)).(color.RGBA); got != test.want {
				t.Fatalf("%s clipped pixel = %#v, want %#v", test.name, got, test.want)
			}
			for _, point := range [][2]int{{0, 0}, {1, 0}, {0, 1}} {
				if got := color.RGBAModel.Convert(decoded.At(point[0], point[1])).(color.RGBA); got != (color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}) {
					t.Fatalf("%s changed unclipped pixel %v = %#v", test.name, point, got)
				}
			}
		})
	}
}

func TestRDPFramebufferAppliesMultiDstBltAtomically(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	seed := mcsTestPatBltOrder(0x01, false, 0, 0, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0)
	seedUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, seed, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := framebuffer.Apply(seedUpdate, time.Unix(20, 0)); err != nil {
		t.Fatal(err)
	}
	order := mcsTestMultiDstBltOrder(0x09, true, 6, 6, 1, 1, rdpDstBltInvert, 2,
		[]byte{0x00, 0, 0, 1, 1, 1, 0, 1, 1})
	update, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	message, err := framebuffer.Apply(update, time.Unix(21, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range [][2]int{{0, 0}, {1, 0}} {
		got := color.RGBAModel.Convert(decoded.At(point[0], point[1])).(color.RGBA)
		if got != (color.RGBA{R: 0xed, G: 0xcb, B: 0xa9, A: 0xff}) {
			t.Fatalf("MultiDstBlt pixel %v = %#v, want inverted seed", point, got)
		}
	}
	for _, point := range [][2]int{{2, 0}, {6, 6}} {
		if got := color.RGBAModel.Convert(decoded.At(point[0], point[1])).(color.RGBA); got != (color.RGBA{A: 0xff}) {
			t.Fatalf("untouched pixel %v = %#v, want opaque black", point, got)
		}
	}
}

func TestRDPFramebufferAppliesPatBltBooleanRasterOperations(t *testing.T) {
	for _, test := range []struct {
		name string
		rop  byte
		want [3]byte
	}{
		{name: "PATAND", rop: 0xa0, want: [3]byte{0x02, 0x30, 0x02}},
		{name: "PATOR", rop: 0xfa, want: [3]byte{0x1f, 0xf4, 0xfe}},
	} {
		t.Run(test.name, func(t *testing.T) {
			framebuffer, err := NewRDPFramebuffer(8, 8)
			if err != nil {
				t.Fatal(err)
			}
			seedOrder := mcsTestPatBltOrder(0x01, false, 2, 3, 2, 2, 0xf0, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0)
			seedUpdate, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, seedOrder, 0, 0), 0x000103ea, 8, 8)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := framebuffer.Apply(seedUpdate, time.Unix(8, 0)); err != nil {
				t.Fatal(err)
			}

			order := mcsTestPatBltOrder(0x09, true, 2, 3, 2, 2, test.rop, [3]byte{}, [3]byte{0x0f, 0xf0, 0xaa}, 0)
			update, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, order, 0, 0), 0x000103ea, 8, 8)
			if err != nil {
				t.Fatal(err)
			}
			message, err := framebuffer.Apply(update, time.Unix(9, 0))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := png.Decode(bytes.NewReader(message.PNG))
			if err != nil {
				t.Fatal(err)
			}
			for y := 3; y < 5; y++ {
				for x := 2; x < 4; x++ {
					r, g, b, a := decoded.At(x, y).RGBA()
					if r != uint32(test.want[0])*257 || g != uint32(test.want[1])*257 || b != uint32(test.want[2])*257 || a != 0xffff {
						t.Fatalf("%s pixel (%d,%d) = (%x,%x,%x,%x), want %v/opaque", test.name, x, y, r, g, b, a, test.want)
					}
				}
			}
		})
	}
}

func TestRDPFramebufferAppliesPatBltOrder(t *testing.T) {
	order := mcsTestPatBltOrder(0x01, false, 2, 3, 2, 2, 0xf0, [3]byte{0xff, 0xff, 0xff}, [3]byte{0x12, 0x34, 0x56}, 0)
	update, err := parseRDPBitmapShareData(mcsTestOrdersShareData(0x000103ea, 1, order, 0, 0), 0x000103ea, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	message, err := framebuffer.Apply(update, time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	for y := 3; y < 5; y++ {
		for x := 2; x < 4; x++ {
			r, g, b, a := decoded.At(x, y).RGBA()
			if r != 0x12*257 || g != 0x34*257 || b != 0x56*257 || a != 0xffff {
				t.Fatalf("pixel (%d,%d) = (%x,%x,%x,%x)", x, y, r, g, b, a)
			}
		}
	}
}

func TestReadBitmapUpdateRejectsUnnegotiatedPrimaryOrders(t *testing.T) {
	cases := []struct {
		name                    string
		order                   []byte
		primaryOrdersEnabled    bool
		patBltOpaqueRectEnabled bool
		dstBltEnabled           bool
		scrBltEnabled           bool
		multiDstBltEnabled      bool
		multiOpaqueRectEnabled  bool
		multiPatBltEnabled      bool
		multiScrBltEnabled      bool
		lineToEnabled           bool
		polylineEnabled         bool
		polygonSCEnabled        bool
		ellipseSCEnabled        bool
		polygonCBEnabled        bool
		ellipseCBEnabled        bool
		cachedBrushIndex        byte
	}{
		{
			name:                 "all primary orders disabled",
			order:                mcsTestOpaqueRectOrder(0x09, true, 0, 0, 1, 1, 0x11, 0x22, 0x33),
			primaryOrdersEnabled: false,
		},
		{
			name:                 "DstBlt negotiation index disabled",
			order:                mcsTestDstBltOrder(0x09, true, 0, 0, 1, 1, 0x00),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "PatBlt/OpaqueRect shared negotiation index disabled",
			order:                mcsTestOpaqueRectOrder(0x09, true, 0, 0, 1, 1, 0x11, 0x22, 0x33),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "ScrBlt negotiation index disabled",
			order:                mcsTestScrBltOrder(0x09, true, 1, 1, 1, 1, 0xcc, 0, 0),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "MultiDstBlt negotiation index disabled",
			order:                mcsTestMultiDstBltOrder(0x09, true, 1, 1, 1, 1, rdpDstBltBlackness, 1, []byte{0x00, 1, 0, 1, 1}),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "MultiOpaqueRect negotiation index disabled",
			order:                mcsTestMultiOpaqueRectOrder(0x09, true, 1, 1, 1, 1, 1, 2, 3, 1, []byte{0x00, 1, 0, 1, 1}),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "MultiPatBlt negotiation index disabled",
			order:                mcsTestMultiPatBltOrder(0x09, true, 1, 1, 1, 1, rdpPatBltPatCopy, [3]byte{}, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 0, 1, 1}),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "MultiScrBlt negotiation index disabled",
			order:                mcsTestMultiScrBltOrder(0x09, true, 1, 1, 1, 1, rdpScrBltSrcCopy, 0, 0, 1, []byte{0x00, 1, 0, 1, 1}),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "LineTo negotiation index disabled",
			order:                mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 1, 2, 3),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "Polyline negotiation index disabled",
			order:                mcsTestPolylineOrder(0x09, true, 1, 1, 0x0d, 0, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 1}),
			primaryOrdersEnabled: true,
		},
		{
			name:                 "PolygonSC negotiation index disabled",
			order:                mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}),
			primaryOrdersEnabled: true,
			polylineEnabled:      true,
		},
		{
			name:                 "EllipseSC negotiation index disabled",
			order:                mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{1, 2, 3}),
			primaryOrdersEnabled: true,
			polylineEnabled:      true,
			polygonSCEnabled:     true,
		},
		{
			name:                 "PolygonCB negotiation index disabled",
			order:                mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}),
			primaryOrdersEnabled: true, cachedBrushIndex: 7,
		},
		{
			name:                 "EllipseCB negotiation index disabled",
			order:                mcsTestEllipseCBOrder(1, 1, 5, 5, 9),
			primaryOrdersEnabled: true, cachedBrushIndex: 9,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			certificate, roots, _ := rdpTestCertificate(t)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			const shareID = uint32(0x000103ea)
			packet := mcsTestOrdersUpdatePacket(shareID, 1, test.order)
			serverResult := make(chan error, 1)
			go func() {
				conn, acceptErr := listener.Accept()
				if acceptErr != nil {
					serverResult <- acceptErr
					return
				}
				defer conn.Close()
				tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
				defer tlsConn.Close()
				if acceptErr = tlsConn.Handshake(); acceptErr == nil {
					acceptErr = writeFull(tlsConn, packet)
				}
				serverResult <- acceptErr
			}()

			conn, err := net.Dial("tcp", listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			tlsConn := tls.Client(conn, &tls.Config{RootCAs: roots, ServerName: "rdp.test", MinVersion: tls.VersionTLS12})
			if err := tlsConn.Handshake(); err != nil {
				t.Fatal(err)
			}
			session := &CredSSPClientSession{
				transport:               &Transport{Conn: tlsConn},
				connectionFinalized:     true,
				capabilitiesExchanged:   true,
				primaryOrdersEnabled:    test.primaryOrdersEnabled,
				patBltOpaqueRectEnabled: test.patBltOpaqueRectEnabled,
				dstBltEnabled:           test.dstBltEnabled,
				scrBltEnabled:           test.scrBltEnabled,
				multiDstBltEnabled:      test.multiDstBltEnabled,
				multiOpaqueRectEnabled:  test.multiOpaqueRectEnabled,
				multiPatBltEnabled:      test.multiPatBltEnabled,
				multiScrBltEnabled:      test.multiScrBltEnabled,
				lineToEnabled:           test.lineToEnabled,
				polylineEnabled:         test.polylineEnabled,
				polygonSCEnabled:        test.polygonSCEnabled,
				ellipseSCEnabled:        test.ellipseSCEnabled,
				polygonCBEnabled:        test.polygonCBEnabled,
				ellipseCBEnabled:        test.ellipseCBEnabled,
				mcsResponse:             MCSConnectResponse{IOChannelID: mcsGlobalChannelID},
				serverCapabilities:      RDPServerCapabilities{ShareID: shareID, DesktopWidth: 8, DesktopHeight: 8},
			}
			if test.cachedBrushIndex != 0 {
				session.primaryOrderState = mcsTestColorBrushState(test.cachedBrushIndex)
			}
			if update, readErr := session.ReadBitmapUpdate(context.Background(), time.Second); !errors.Is(readErr, ErrMCSConnection) || len(update.Rectangles) != 0 {
				t.Fatalf("unnegotiated orders update = %+v, err=%v", update, readErr)
			}
			session.mu.Lock()
			transportClosed := session.transport == nil
			session.mu.Unlock()
			if !transportClosed {
				t.Fatal("unnegotiated primary order did not close the transport")
			}
			if serverErr := <-serverResult; serverErr != nil {
				t.Fatal(serverErr)
			}
		})
	}
}

func mcsTestPolygonSCOrder(controlFlags byte, typeChange bool, startX, startY int16, rop2, fillMode byte, color [3]byte, count byte, codedPoints []byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, 0x14) // PolygonSC.
	}
	out = append(out, 0x7f) // All seven fields present.
	for _, value := range []int16{startX, startY} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, rop2, fillMode)
	out = append(out, color[:]...)
	out = append(out, count, byte(len(codedPoints)))
	return append(out, codedPoints...)
}

func TestParseRDPOrdersUpdateDecodesPolygonSC(t *testing.T) {
	// Square path: (1,1) -> (4,1) -> (4,4) -> (1,4).
	codedPoints := []byte{0x00, 3, 0, 0, 3, 0x7d, 0}
	order := mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{0x12, 0x34, 0x56}, 3, codedPoints)
	update, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatalf("PolygonSC should decode: %v", err)
	}
	if len(update.Rectangles) != 1 || update.Rectangles[0].X != 1 || update.Rectangles[0].Y != 1 ||
		update.Rectangles[0].Width != 4 || update.Rectangles[0].Height != 4 {
		t.Fatalf("PolygonSC update = %+v", update)
	}
}

func TestParseRDPOrdersUpdateRejectsMalformedPolygonSC(t *testing.T) {
	valid := mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	cases := map[string][]byte{
		"wrong field mask":      func() []byte { out := append([]byte(nil), valid...); out[2] = 0x3f; return out }(),
		"unsupported ROP2":      func() []byte { out := append([]byte(nil), valid...); out[7] = 0x00; return out }(),
		"unsupported fill mode": func() []byte { out := append([]byte(nil), valid...); out[8] = 0x02; return out }(),
		"zero entries":          mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 0, nil),
		"one delta entry":       mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 1, []byte{0x00, 1, 0}),
		"too many entries":      mcsTestPolygonSCOrder(0x09, true, 0, 0, 0x0d, 0x01, [3]byte{1, 2, 3}, 35, mcsTestDeltaPoints(35, 1, 0)),
		"truncated points":      valid[:len(valid)-1],
		"trailing bytes":        append(append([]byte(nil), valid...), 0),
		"unused zero bits":      mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 2, []byte{0x01, 1, 0, 0, 1}),
		"negative point":        mcsTestPolygonSCOrder(0x09, true, 0, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 2, []byte{0x00, 0x7f, 0, 1, 0}),
		"outside desktop":       mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 2, []byte{0x00, 7, 0, 0, 3}),
		"degenerate polygon":    mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 2, []byte{0x00, 2, 0, 2, 0}),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func TestRasterizeRDPPolygonAlternateSpans(t *testing.T) {
	points := [][2]uint16{{1, 1}, {4, 1}, {4, 4}, {1, 4}}
	spans, bounds, pixels, err := rasterizeRDPPolygon(points, 0x01, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if bounds != [4]uint16{1, 1, 4, 4} || pixels != 9 {
		t.Fatalf("bounds=%v pixels=%d", bounds, pixels)
	}
	want := []rdpBitmapSpan{{X: 1, Y: 1, Width: 3}, {X: 1, Y: 2, Width: 3}, {X: 1, Y: 3, Width: 3}}
	if len(spans) != len(want) {
		t.Fatalf("spans=%v want=%v", spans, want)
	}
	for i := range want {
		if spans[i] != want[i] {
			t.Fatalf("span %d=%+v want=%+v", i, spans[i], want[i])
		}
	}
}

func TestRasterizeRDPPolygonRejectsUnsupportedAndDegenerateProfiles(t *testing.T) {
	manyPoints := make([][2]uint16, 0, 36)
	for x := uint16(0); x <= 9; x++ {
		manyPoints = append(manyPoints, [2]uint16{x, 0})
	}
	for y := uint16(1); y <= 9; y++ {
		manyPoints = append(manyPoints, [2]uint16{9, y})
	}
	for x := uint16(8); ; x-- {
		manyPoints = append(manyPoints, [2]uint16{x, 9})
		if x == 0 {
			break
		}
	}
	for y := uint16(8); y > 0; y-- {
		manyPoints = append(manyPoints, [2]uint16{0, y})
	}
	cases := []struct {
		name     string
		points   [][2]uint16
		fillMode byte
	}{
		{name: "unsupported fill mode", points: [][2]uint16{{1, 1}, {4, 1}, {4, 4}}, fillMode: 0x02},
		{name: "too few vertices", points: [][2]uint16{{1, 1}, {4, 1}}, fillMode: 0x01},
		{name: "collinear", points: [][2]uint16{{1, 1}, {3, 1}, {5, 1}}, fillMode: 0x01},
		{name: "outside desktop", points: [][2]uint16{{1, 1}, {8, 1}, {8, 4}}, fillMode: 0x01},
		{name: "too many points", points: manyPoints, fillMode: 0x01},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			width, height := uint16(8), uint16(8)
			if test.name == "too many points" {
				width, height = 10, 10
			}
			if _, _, _, err := rasterizeRDPPolygon(test.points, test.fillMode, width, height); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error=%v want ErrMCSConnection", err)
			}
		})
	}
}

func TestRasterizeRDPPolygonAlternateHandlesSlopedAndSelfIntersectingPaths(t *testing.T) {
	cases := []struct {
		name   string
		points [][2]uint16
		want   []rdpBitmapSpan
	}{
		{
			name:   "sloped triangle",
			points: [][2]uint16{{1, 1}, {5, 1}, {3, 5}},
			want:   []rdpBitmapSpan{{X: 1, Y: 1, Width: 4}, {X: 2, Y: 2, Width: 2}, {X: 2, Y: 3, Width: 2}},
		},
		{
			name:   "self intersecting bow tie uses even odd fill",
			points: [][2]uint16{{1, 1}, {5, 5}, {1, 5}, {5, 1}},
			want:   []rdpBitmapSpan{{X: 1, Y: 1, Width: 3}, {X: 2, Y: 2, Width: 1}, {X: 2, Y: 3, Width: 1}, {X: 1, Y: 4, Width: 3}},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			spans, _, _, err := rasterizeRDPPolygon(test.points, 0x01, 8, 8)
			if err != nil {
				t.Fatal(err)
			}
			if len(spans) != len(test.want) {
				t.Fatalf("spans=%v want=%v", spans, test.want)
			}
			for i := range test.want {
				if spans[i] != test.want[i] {
					t.Fatalf("span %d=%+v want=%+v", i, spans[i], test.want[i])
				}
			}
		})
	}
}

func TestParseRDPOrdersUpdateRetainsPolygonSCTypeWhenTypeChangeOmitted(t *testing.T) {
	first := mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	second := mcsTestPolygonSCOrder(0x01, false, 2, 2, 0x0d, 0x01, [3]byte{4, 5, 6}, 3, []byte{0x00, 2, 0, 0, 2, 0x7e, 0})
	if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, first, 0, 0), 8, 8, rdpPrimaryOrderState{}); err != nil {
		t.Fatalf("first PolygonSC order: %v", err)
	}
	secondWithTypeChange := mcsTestPolygonSCOrder(0x09, true, 2, 2, 0x0d, 0x01, [3]byte{4, 5, 6}, 3, []byte{0x00, 2, 0, 0, 2, 0x7e, 0})
	if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, secondWithTypeChange, 0, 0), 8, 8, rdpPrimaryOrderState{}); err != nil {
		t.Fatalf("second PolygonSC order with type change: %v", err)
	}
	orders := append(first, second...)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(update.Rectangles) != 2 || !state.polygonSCUsed || update.Rectangles[0].operation != rdpBitmapRectanglePolygon ||
		update.Rectangles[1].operation != rdpBitmapRectanglePolygon || update.Rectangles[1].polygonColor != [4]byte{4, 5, 6, 0xff} {
		t.Fatalf("PolygonSC type-change state not retained: update=%+v state=%+v", update, state)
	}
}

func TestParseRDPOrdersUpdateParsesPolylineThenPolygonSCInSamePDU(t *testing.T) {
	polyline := mcsTestPolylineOrder(0x09, true, 1, 1, 0x0d, 0, [3]byte{0x21, 0x43, 0x65}, 1, []byte{0x00, 1, 1})
	polygon := mcsTestPolygonSCOrder(0x09, true, 2, 2, 0x0d, 0x01, [3]byte{0x12, 0x34, 0x56}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	orders := append(polyline, polygon...)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(update.Rectangles) != 2 || !state.polylineUsed || !state.polygonSCUsed ||
		update.Rectangles[0].operation != rdpBitmapRectangleLine || update.Rectangles[1].operation != rdpBitmapRectanglePolygon {
		t.Fatalf("mixed primary orders = %+v, state=%+v", update, state)
	}
}

func TestReadBitmapUpdateOverTLSPolygonSCUsesIndependentNegotiationIndex(t *testing.T) {
	certificate, roots, _ := rdpTestCertificate(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	const shareID = uint32(0x000103ea)
	polygonOrder := mcsTestSCOrderWithBounds(
		mcsTestPolygonSCOrder(0x0d, true, 1, 1, 0x0d, 0x01, [3]byte{0x12, 0x34, 0x56}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}),
		mcsTestSCBoundsBlock(2, 2, 2, 2),
	)
	packet := mcsTestOrdersUpdatePacket(shareID, 1, polygonOrder)
	serverResult := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			serverResult <- acceptErr
			return
		}
		defer conn.Close()
		tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
		defer tlsConn.Close()
		if acceptErr = tlsConn.Handshake(); acceptErr == nil {
			acceptErr = writeFull(tlsConn, packet)
		}
		serverResult <- acceptErr
	}()

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tlsConn := tls.Client(conn, &tls.Config{RootCAs: roots, ServerName: "rdp.test", MinVersion: tls.VersionTLS12})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatal(err)
	}
	session := &CredSSPClientSession{
		transport:             &Transport{Conn: tlsConn},
		connectionFinalized:   true,
		capabilitiesExchanged: true,
		primaryOrdersEnabled:  true,
		polygonSCEnabled:      true,
		polylineEnabled:       false,
		mcsResponse:           MCSConnectResponse{IOChannelID: mcsGlobalChannelID},
		serverCapabilities:    RDPServerCapabilities{ShareID: shareID, DesktopWidth: 8, DesktopHeight: 8},
	}
	update, err := session.ReadBitmapUpdate(context.Background(), time.Second)
	if err != nil || len(update.Rectangles) != 1 || !session.primaryOrderState.polygonSCUsed ||
		update.Rectangles[0].operation != rdpBitmapRectanglePolygon || !update.Rectangles[0].hasClipBounds ||
		update.Rectangles[0].clipBounds != [4]uint16{2, 2, 2, 2} {
		t.Fatalf("PolygonSC with Polyline disabled = %+v, state=%+v, err=%v", update, session.primaryOrderState, err)
	}
	if serverErr := <-serverResult; serverErr != nil {
		t.Fatal(serverErr)
	}
	session.Close()
}

func mcsTestEllipseSCOrder(controlFlags byte, typeChange bool, left, top, right, bottom int16, rop2, fillMode byte, color [3]byte) []byte {
	out := []byte{controlFlags}
	if typeChange {
		out = append(out, 0x19) // EllipseSC.
	}
	out = append(out, 0x7f) // All seven fields present.
	for _, value := range []int16{left, top, right, bottom} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	out = append(out, rop2, fillMode)
	out = append(out, color[:]...)
	return out
}

func TestParseRDPOrdersUpdateDecodesEllipseSC(t *testing.T) {
	order := mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{0x12, 0x34, 0x56})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatalf("EllipseSC should decode: %v", err)
	}
	if len(update.Rectangles) != 1 || !state.ellipseSCUsed || update.Rectangles[0].X != 1 || update.Rectangles[0].Y != 1 ||
		update.Rectangles[0].Width != 5 || update.Rectangles[0].Height != 5 {
		t.Fatalf("EllipseSC update=%+v state=%+v", update, state)
	}
}

func TestParseRDPOrdersUpdateRejectsMalformedEllipseSC(t *testing.T) {
	valid := mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{1, 2, 3})
	cases := map[string][]byte{
		"wrong field mask":           func() []byte { out := append([]byte(nil), valid...); out[2] = 0x3f; return out }(),
		"unsupported ROP2":           func() []byte { out := append([]byte(nil), valid...); out[11] = 0x00; return out }(),
		"unsupported fill mode":      func() []byte { out := append([]byte(nil), valid...); out[12] = 0x02; return out }(),
		"negative left":              mcsTestEllipseSCOrder(0x09, true, -1, 1, 5, 5, 0x0d, 0x01, [3]byte{1, 2, 3}),
		"reversed horizontal bounds": mcsTestEllipseSCOrder(0x09, true, 5, 1, 1, 5, 0x0d, 0x01, [3]byte{1, 2, 3}),
		"reversed vertical bounds":   mcsTestEllipseSCOrder(0x09, true, 1, 5, 5, 1, 0x0d, 0x01, [3]byte{1, 2, 3}),
		"outside desktop":            mcsTestEllipseSCOrder(0x09, true, 1, 1, 8, 5, 0x0d, 0x01, [3]byte{1, 2, 3}),
		"truncated fields":           valid[:len(valid)-1],
		"trailing bytes":             append(append([]byte(nil), valid...), 0),
	}
	for name, order := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error = %v, want ErrMCSConnection", err)
			}
		})
	}
}

func TestRasterizeRDPEllipseInclusiveBounds(t *testing.T) {
	spans, bounds, pixels, err := rasterizeRDPEllipse(1, 1, 5, 5, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if bounds != [4]uint16{1, 1, 5, 5} || pixels != 21 {
		t.Fatalf("bounds=%v pixels=%d", bounds, pixels)
	}
	want := []rdpBitmapSpan{
		{X: 2, Y: 1, Width: 3},
		{X: 1, Y: 2, Width: 5},
		{X: 1, Y: 3, Width: 5},
		{X: 1, Y: 4, Width: 5},
		{X: 2, Y: 5, Width: 3},
	}
	if len(spans) != len(want) {
		t.Fatalf("spans=%v want=%v", spans, want)
	}
	for i := range want {
		if spans[i] != want[i] {
			t.Fatalf("span %d=%+v want=%+v", i, spans[i], want[i])
		}
	}
}

func TestRasterizeRDPEllipseRejectsInvalidBounds(t *testing.T) {
	cases := []struct {
		name                     string
		left, top, width, height uint16
	}{
		{name: "zero width", left: 1, top: 1, width: 0, height: 3},
		{name: "zero height", left: 1, top: 1, width: 3, height: 0},
		{name: "outside desktop", left: 1, top: 1, width: 8, height: 3},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, _, _, err := rasterizeRDPEllipse(test.left, test.top, test.width, test.height, 8, 8); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("error=%v want ErrMCSConnection", err)
			}
		})
	}
}

func TestParseRDPOrdersUpdateRetainsEllipseSCTypeWhenTypeChangeOmitted(t *testing.T) {
	first := mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{1, 2, 3})
	second := mcsTestEllipseSCOrder(0x01, false, 2, 2, 4, 4, 0x0d, 0x01, [3]byte{4, 5, 6})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, append(first, second...), 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(update.Rectangles) != 2 || !state.ellipseSCUsed || update.Rectangles[1].operation != rdpBitmapRectangleEllipse ||
		update.Rectangles[1].ellipseColor != [4]byte{4, 5, 6, 0xff} {
		t.Fatalf("EllipseSC type-change state not retained: update=%+v state=%+v", update, state)
	}
}

func TestReadBitmapUpdateOverTLSEllipseSCUsesIndependentNegotiationIndex(t *testing.T) {
	certificate, roots, _ := rdpTestCertificate(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	const shareID = uint32(0x000103ea)
	ellipseOrder := mcsTestSCOrderWithBounds(
		mcsTestEllipseSCOrder(0x0d, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{0x12, 0x34, 0x56}),
		mcsTestSCBoundsBlock(2, 2, 2, 2),
	)
	packet := mcsTestOrdersUpdatePacket(shareID, 1, ellipseOrder)
	serverResult := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			serverResult <- acceptErr
			return
		}
		defer conn.Close()
		tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
		defer tlsConn.Close()
		if acceptErr = tlsConn.Handshake(); acceptErr == nil {
			acceptErr = writeFull(tlsConn, packet)
		}
		serverResult <- acceptErr
	}()

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tlsConn := tls.Client(conn, &tls.Config{RootCAs: roots, ServerName: "rdp.test", MinVersion: tls.VersionTLS12})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatal(err)
	}
	session := &CredSSPClientSession{
		transport:             &Transport{Conn: tlsConn},
		connectionFinalized:   true,
		capabilitiesExchanged: true,
		primaryOrdersEnabled:  true,
		ellipseSCEnabled:      true,
		polygonSCEnabled:      false,
		polylineEnabled:       false,
		mcsResponse:           MCSConnectResponse{IOChannelID: mcsGlobalChannelID},
		serverCapabilities:    RDPServerCapabilities{ShareID: shareID, DesktopWidth: 8, DesktopHeight: 8},
	}
	update, err := session.ReadBitmapUpdate(context.Background(), time.Second)
	if err != nil || len(update.Rectangles) != 1 || !session.primaryOrderState.ellipseSCUsed ||
		update.Rectangles[0].operation != rdpBitmapRectangleEllipse || !update.Rectangles[0].hasClipBounds ||
		update.Rectangles[0].clipBounds != [4]uint16{2, 2, 2, 2} {
		t.Fatalf("EllipseSC with PolygonSC/Polyline disabled = %+v, state=%+v, err=%v", update, session.primaryOrderState, err)
	}
	if serverErr := <-serverResult; serverErr != nil {
		t.Fatal(serverErr)
	}
	session.Close()
}

func TestRasterizeRDPEllipseHandlesSinglePixelBounds(t *testing.T) {
	spans, bounds, pixels, err := rasterizeRDPEllipse(2, 3, 1, 1, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if bounds != [4]uint16{2, 3, 1, 1} || pixels != 1 || len(spans) != 1 || spans[0] != (rdpBitmapSpan{X: 2, Y: 3, Width: 1}) {
		t.Fatalf("single-pixel ellipse: spans=%v bounds=%v pixels=%d", spans, bounds, pixels)
	}
}

func TestParseRDPOrdersUpdateAcceptsPolygonSCNotROP2(t *testing.T) {
	order := mcsTestPolygonSCOrder(0x09, true, 1, 1, 0x06, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); err != nil {
		t.Fatalf("PolygonSC R2_NOT should decode: %v", err)
	}
}

func TestParseRDPOrdersUpdateAcceptsEllipseSCNotROP2(t *testing.T) {
	order := mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x06, 0x01, [3]byte{1, 2, 3})
	if _, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{}); err != nil {
		t.Fatalf("EllipseSC R2_NOT should decode: %v", err)
	}
}

func TestParseRDPOrdersUpdateAcceptsLineToNotROP2(t *testing.T) {
	order := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 1, 2, 3)
	order[17] = rdpROP2Not
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatalf("LineTo R2_NOT should decode: %v", err)
	}
	if !state.lineToUsed || len(update.Rectangles) != 1 || update.Rectangles[0].lineROP2 != rdpROP2Not {
		t.Fatalf("LineTo R2_NOT update = %+v, state=%+v", update, state)
	}
}

func TestRDPFramebufferAppliesLineToNotROP2(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(framebuffer.image.Pix); i += 4 {
		copy(framebuffer.image.Pix[i:i+4], []byte{0x12, 0x34, 0x56, 0xff})
	}
	order := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 1, 2, 3)
	order[17] = rdpROP2Not
	update, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	message, err := framebuffer.Apply(update, time.Unix(76, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	painted := map[[2]int]bool{{1, 1}: true, {2, 1}: true, {3, 2}: true, {4, 2}: true}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			got := color.RGBAModel.Convert(decoded.At(x, y)).(color.RGBA)
			want := color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}
			if painted[[2]int{x, y}] {
				want = color.RGBA{R: 0xed, G: 0xcb, B: 0xa9, A: 0xff}
			}
			if got != want {
				t.Fatalf("LineTo R2_NOT pixel (%d,%d)=%#v want=%#v", x, y, got, want)
			}
		}
	}
}

func TestParseRDPOrdersUpdateAcceptsPolylineNotROP2(t *testing.T) {
	order := mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2Not, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 2, 1, 2, 1})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatalf("Polyline R2_NOT should decode: %v", err)
	}
	if !state.polylineUsed || len(update.Rectangles) != 2 || update.Rectangles[0].lineROP2 != rdpROP2Not || update.Rectangles[1].lineROP2 != rdpROP2Not {
		t.Fatalf("Polyline R2_NOT update = %+v, state=%+v", update, state)
	}
}

func TestRDPFramebufferAppliesPolylineNotROP2(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(framebuffer.image.Pix); i += 4 {
		copy(framebuffer.image.Pix[i:i+4], []byte{0x12, 0x34, 0x56, 0xff})
	}
	order := mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2Not, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 2, 1, 2, 1})
	update, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	message, err := framebuffer.Apply(update, time.Unix(77, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	painted := map[[2]int]bool{{1, 1}: true, {2, 1}: true, {3, 2}: true, {4, 2}: true}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			got := color.RGBAModel.Convert(decoded.At(x, y)).(color.RGBA)
			want := color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}
			if painted[[2]int{x, y}] {
				want = color.RGBA{R: 0xed, G: 0xcb, B: 0xa9, A: 0xff}
			}
			if got != want {
				t.Fatalf("Polyline R2_NOT pixel (%d,%d)=%#v want=%#v", x, y, got, want)
			}
		}
	}
}

func TestParseRDPOrdersUpdateAcceptsPolylineXorROP2(t *testing.T) {
	order := mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2XorPen, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 2, 1, 2, 1})
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatalf("Polyline R2_XORPEN should decode: %v", err)
	}
	if !state.polylineUsed || len(update.Rectangles) != 2 || update.Rectangles[0].lineROP2 != rdpROP2XorPen || update.Rectangles[1].lineROP2 != rdpROP2XorPen {
		t.Fatalf("Polyline R2_XORPEN update = %+v, state=%+v", update, state)
	}
}

func TestParseRDPOrdersUpdateAcceptsLineToXorROP2(t *testing.T) {
	order := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 1, 2, 3)
	order[17] = rdpROP2XorPen
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatalf("LineTo R2_XORPEN should decode: %v", err)
	}
	if !state.lineToUsed || len(update.Rectangles) != 1 || update.Rectangles[0].lineROP2 != rdpROP2XorPen {
		t.Fatalf("LineTo R2_XORPEN update = %+v, state=%+v", update, state)
	}
}

func TestRDPFramebufferAppliesPolylineXorROP2(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(framebuffer.image.Pix); i += 4 {
		copy(framebuffer.image.Pix[i:i+4], []byte{0x12, 0x34, 0x56, 0xff})
	}
	order := mcsTestPolylineOrder(0x09, true, 1, 1, rdpROP2XorPen, 0, [3]byte{1, 2, 3}, 2, []byte{0x00, 2, 1, 2, 1})
	update, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	message, err := framebuffer.Apply(update, time.Unix(78, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	painted := map[[2]int]bool{{1, 1}: true, {2, 1}: true, {3, 2}: true, {4, 2}: true}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			got := color.RGBAModel.Convert(decoded.At(x, y)).(color.RGBA)
			want := color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}
			if painted[[2]int{x, y}] {
				want = color.RGBA{R: 0x13, G: 0x36, B: 0x55, A: 0xff}
			}
			if got != want {
				t.Fatalf("Polyline R2_XORPEN pixel (%d,%d)=%#v want=%#v", x, y, got, want)
			}
		}
	}
}

func TestRDPFramebufferAppliesLineToXorROP2(t *testing.T) {
	framebuffer, err := NewRDPFramebuffer(8, 8)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(framebuffer.image.Pix); i += 4 {
		copy(framebuffer.image.Pix[i:i+4], []byte{0x12, 0x34, 0x56, 0xff})
	}
	order := mcsTestLineToOrder(0x09, true, 1, 1, 5, 3, 1, 2, 3)
	order[17] = rdpROP2XorPen
	update, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	message, err := framebuffer.Apply(update, time.Unix(78, 0))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(message.PNG))
	if err != nil {
		t.Fatal(err)
	}
	painted := map[[2]int]bool{{1, 1}: true, {2, 1}: true, {3, 2}: true, {4, 2}: true}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			got := color.RGBAModel.Convert(decoded.At(x, y)).(color.RGBA)
			want := color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}
			if painted[[2]int{x, y}] {
				want = color.RGBA{R: 0x13, G: 0x36, B: 0x55, A: 0xff}
			}
			if got != want {
				t.Fatalf("LineTo R2_XORPEN pixel (%d,%d)=%#v want=%#v", x, y, got, want)
			}
		}
	}
}

// ADR-0089: text stays in the bitmaps. This client announces neither text orders nor a glyph cache,
// so a server's GlyphIndex (0x1b), FastIndex (0x13), FastGlyph (0x18) or Cache Glyph secondary order
// (0x03) is refused: by the orders parser, and in a session, which announced no order at all.
func TestTextOrdersAreRefused(t *testing.T) {
	cacheGlyph := []byte{0x03, 4, 0, 0, 0, 0x03, 1, 0, 0, 0, 0, 0, 0} // standard|secondary, TS_CACHE_GLYPH
	orders := map[string][]byte{
		"GlyphIndex":  mcsTestOpaqueRectOrderWithType(0x09, 0x1b, true, 1, 1, 2, 2, 1, 2, 3),
		"FastIndex":   mcsTestOpaqueRectOrderWithType(0x09, 0x13, true, 1, 1, 2, 2, 1, 2, 3),
		"FastGlyph":   mcsTestOpaqueRectOrderWithType(0x09, 0x18, true, 1, 1, 2, 2, 1, 2, 3),
		"Cache Glyph": cacheGlyph,
	}
	for name, order := range orders {
		t.Run(name, func(t *testing.T) {
			share := mcsTestOrdersShareData(reactivationOldShare, 1, order, 0, 0)
			if _, err := parseRDPBitmapShareData(share, reactivationOldShare, 8, 8); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("parser: %v, want ErrMCSConnection", err)
			}
			session, _ := reactivationSession(t, func(conn net.Conn) error {
				_ = writeFull(conn, mcsTestServerShare(share))
				_, _ = conn.Read(make([]byte, 64))
				return nil
			})
			if _, err := session.ReadBitmapUpdate(context.Background(), 2*time.Second); !errors.Is(err, ErrMCSConnection) {
				t.Fatalf("session: %v, want ErrMCSConnection", err)
			}
		})
	}
}

func mcsTestDeltaCoordinateOrder(order []byte, deltas ...int8) []byte {
	out := []byte{rdpOrderStandard | rdpOrderDeltaCoordinates}
	out = append(out, order[2:4]...)
	for _, delta := range deltas {
		out = append(out, byte(delta))
	}
	coordinateEnd := 4 + 2*len(deltas)
	return append(out, order[coordinateEnd:]...)
}

func TestParseRDPPolygonCBDeltaCoordinatesUseIndependentPreviousValues(t *testing.T) {
	state := mcsTestColorBrushState(7)
	first := mcsTestPolygonCBOrder(5, 6, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	second := mcsTestDeltaCoordinateOrder(first, 2, -3)
	orders := append(first, second...)
	update, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(2, orders, 0, 0), 16, 16, 32, state)
	if err != nil || len(update.Rectangles) != 2 {
		t.Fatalf("PolygonCB delta update=%+v err=%v", update, err)
	}
	if next.polygonCBCoords != [2]int32{7, 3} || next.ellipseCBCoords != [4]int32{} {
		t.Fatalf("PolygonCB coordinate caches=%v ellipse cache=%v", next.polygonCBCoords, next.ellipseCBCoords)
	}
	if got := update.Rectangles[1].polygonPoints[0]; got != [2]uint16{7, 3} {
		t.Fatalf("delta polygon start=%v, want [7 3]", got)
	}
}

func TestParseRDPEllipseCBDeltaCoordinatesUseIndependentPreviousValues(t *testing.T) {
	state := mcsTestColorBrushState(9)
	first := mcsTestEllipseCBOrder(2, 2, 6, 6, 9)
	second := mcsTestDeltaCoordinateOrder(first, 1, 1, -1, -1)
	orders := append(first, second...)
	update, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(2, orders, 0, 0), 16, 16, 32, state)
	if err != nil || len(update.Rectangles) != 2 {
		t.Fatalf("EllipseCB delta update=%+v err=%v", update, err)
	}
	if next.ellipseCBCoords != [4]int32{3, 3, 5, 5} || next.polygonCBCoords != [2]int32{} {
		t.Fatalf("EllipseCB coordinate caches=%v polygon cache=%v", next.ellipseCBCoords, next.polygonCBCoords)
	}
	if got := update.Rectangles[1]; got.X != 3 || got.Y != 3 || got.Width != 3 || got.Height != 3 {
		t.Fatalf("delta ellipse bounds=%+v, want 3,3 3x3", got)
	}
}

func TestParseRDPPolygonCBDeltaCoordinatesStartAtZeroAndRejectOverflow(t *testing.T) {
	state := mcsTestColorBrushState(7)
	absolute := mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	initialDelta := mcsTestDeltaCoordinateOrder(absolute, 2, 3)
	initialDelta[0] = rdpOrderStandard | rdpOrderTypeChange | rdpOrderDeltaCoordinates
	initialDelta = append(initialDelta[:1], append([]byte{rdpOrderPolygonCB}, initialDelta[1:]...)...)
	update, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, initialDelta, 0, 0), 16, 16, 32, state)
	if err != nil || len(update.Rectangles) != 1 || next.polygonCBCoords != [2]int32{2, 3} {
		t.Fatalf("zero-based PolygonCB delta state=%v update=%+v err=%v", next.polygonCBCoords, update, err)
	}
	state.polygonCBCoords = [2]int32{math.MaxInt16, 0}
	overflow := mcsTestDeltaCoordinateOrder(absolute, 1, 0)
	overflow[0] = rdpOrderStandard | rdpOrderTypeChange | rdpOrderDeltaCoordinates
	overflow = append(overflow[:1], append([]byte{rdpOrderPolygonCB}, overflow[1:]...)...)
	_, unchanged, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, overflow, 0, 0), 16, 16, 32, state)
	if err == nil || unchanged.polygonCBCoords != state.polygonCBCoords {
		t.Fatalf("overflow err=%v returned cache=%v, want unchanged %v", err, unchanged.polygonCBCoords, state.polygonCBCoords)
	}
}

func TestParseRDPPolygonCBDeltaCoordinatesRejectUnderflowAndDesktopOverflow(t *testing.T) {
	base := mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	tests := []struct {
		name           string
		previous       [2]int32
		deltaX, deltaY int8
	}{
		{name: "int16 underflow", previous: [2]int32{math.MinInt16, 1}, deltaX: -1},
		{name: "desktop overflow", previous: [2]int32{15, 1}, deltaX: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			state := mcsTestColorBrushState(7)
			state.polygonCBCoords = test.previous
			delta := mcsTestDeltaCoordinateOrder(base, test.deltaX, test.deltaY)
			_, unchanged, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, delta, 0, 0), 16, 16, 32, state)
			if err == nil || unchanged.polygonCBCoords != test.previous {
				t.Fatalf("invalid coordinate err=%v returned cache=%v, want unchanged %v", err, unchanged.polygonCBCoords, test.previous)
			}
		})
	}
}

func TestParseRDPPolygonCBDeltaCoordinatesRollbackOnTruncatedOrder(t *testing.T) {
	state := mcsTestColorBrushState(7)
	state.polygonCBCoords = [2]int32{4, 4}
	absolute := mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	delta := mcsTestDeltaCoordinateOrder(absolute, 1, -1)
	delta = delta[:4] // Keep only the first of the two required coordinate deltas.
	_, unchanged, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, delta, 0, 0), 16, 16, 32, state)
	if err == nil || unchanged.polygonCBCoords != state.polygonCBCoords {
		t.Fatalf("truncated order err=%v returned cache=%v, want unchanged %v", err, unchanged.polygonCBCoords, state.polygonCBCoords)
	}
}

func mcsTestOpaqueRectOrderWithBounds(order []byte, controlFlags byte, encodedBounds []byte) []byte {
	out := append([]byte(nil), order...)
	out[0] |= controlFlags
	if len(encodedBounds) == 0 {
		return out
	}
	withBounds := append([]byte(nil), out[:3]...)
	withBounds = append(withBounds, encodedBounds...)
	return append(withBounds, out[3:]...)
}

func TestParseRDPPrimaryOrderBoundsClipPatBltAndOpaqueRect(t *testing.T) {
	bounds := []byte{0x0f, 2, 0, 2, 0, 3, 0, 3, 0} // inclusive [2,2]-[3,3]
	tests := []struct {
		name          string
		order         []byte
		wantOperation rdpBitmapRectangleOperation
	}{
		{name: "PatBlt", order: mcsTestOrderWithBounds(mcsTestPatBltOrder(0x09, true, 1, 1, 4, 4, rdpPatBltPatCopy, [3]byte{}, [3]byte{0x12, 0x34, 0x56}, 0), rdpOrderBounds, bounds), wantOperation: rdpBitmapRectangleReplace},
		{name: "OpaqueRect", order: mcsTestOpaqueRectOrderWithBounds(mcsTestOpaqueRectOrder(0x09, true, 1, 1, 4, 4, 0x12, 0x34, 0x56), rdpOrderBounds, bounds), wantOperation: rdpBitmapRectangleReplace},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			update, state, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, test.order, 0, 0), 8, 8, 32, rdpPrimaryOrderState{})
			if err != nil || len(update.Rectangles) != 1 || state.bounds != [4]int32{2, 2, 3, 3} || !state.patBltOpaqueRectUsed {
				t.Fatalf("update=%+v state=%+v err=%v", update, state, err)
			}
			rect := update.Rectangles[0]
			if rect.X != 2 || rect.Y != 2 || rect.Width != 2 || rect.Height != 2 || rect.operation != test.wantOperation || len(rect.Pixels) != 16 {
				t.Fatalf("clipped rectangle=%+v; want 2x2 visible region", rect)
			}
			for offset := 0; offset < len(rect.Pixels); offset += 4 {
				if !equalBytes(rect.Pixels[offset:offset+4], []byte{0x12, 0x34, 0x56, 0xff}) {
					t.Fatalf("pixel %d = %x", offset/4, rect.Pixels[offset:offset+4])
				}
			}
		})
	}
}

func TestParseRDPPrimaryOrderBoundsFullyClipPatBltAndOpaqueRect(t *testing.T) {
	encodedBounds := []byte{0x0f, 6, 0, 6, 0, 7, 0, 7, 0} // inclusive [6,6]-[7,7]
	tests := []struct {
		name  string
		order []byte
	}{
		{name: "PatBlt", order: mcsTestOrderWithBounds(mcsTestPatBltOrder(0x09, true, 1, 1, 3, 3, rdpPatBltPatCopy, [3]byte{}, [3]byte{1, 2, 3}, 0), rdpOrderBounds, encodedBounds)},
		{name: "OpaqueRect", order: mcsTestOpaqueRectOrderWithBounds(mcsTestOpaqueRectOrder(0x09, true, 1, 1, 3, 3, 1, 2, 3), rdpOrderBounds, encodedBounds)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			update, state, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, test.order, 0, 0), 8, 8, 32, rdpPrimaryOrderState{})
			if err != nil || len(update.Rectangles) != 0 || !state.patBltOpaqueRectUsed || state.bounds != [4]int32{6, 6, 7, 7} {
				t.Fatalf("fully clipped update=%+v state=%+v err=%v", update, state, err)
			}
		})
	}
}

func TestParseRDPPrimaryOrderBoundsPreserveCachedPatBltBrushPhase(t *testing.T) {
	state := mcsTestColorBrushState(4)
	fullOrder := mcsTestRDPPatBltCachedBrushOrder(1, 1, 4, 4, rdpPatBltPatCopy, rdpBrushFormat24BPP, 4, 3, -2)
	clippedOrder := mcsTestOrderWithBounds(fullOrder, rdpOrderBounds, []byte{0x0f, 2, 0, 2, 0, 3, 0, 3, 0})
	full, _, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, fullOrder, 0, 0), 8, 8, 32, state)
	if err != nil || len(full.Rectangles) != 1 {
		t.Fatalf("full update=%+v err=%v", full, err)
	}
	clipped, _, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, clippedOrder, 0, 0), 8, 8, 32, state)
	if err != nil || len(clipped.Rectangles) != 1 {
		t.Fatalf("clipped update=%+v err=%v", clipped, err)
	}
	fullRect, clippedRect := full.Rectangles[0], clipped.Rectangles[0]
	if clippedRect.X != 2 || clippedRect.Y != 2 || clippedRect.Width != 2 || clippedRect.Height != 2 {
		t.Fatalf("clipped rectangle=%+v", clippedRect)
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			fullOffset := ((y+1)*int(fullRect.Width) + x + 1) * 4
			clippedOffset := (y*int(clippedRect.Width) + x) * 4
			if !equalBytes(clippedRect.Pixels[clippedOffset:clippedOffset+4], fullRect.Pixels[fullOffset:fullOffset+4]) {
				t.Fatalf("brush phase changed at (%d,%d): clipped=%x full crop=%x", x, y, clippedRect.Pixels[clippedOffset:clippedOffset+4], fullRect.Pixels[fullOffset:fullOffset+4])
			}
		}
	}
}

func TestParseRDPPrimaryOrderBoundsRollbackForPatBltAndOpaqueRect(t *testing.T) {
	initial := rdpPrimaryOrderState{orderType: rdpOrderOpaqueRect, hasOrderType: true, bounds: [4]int32{1, 1, 6, 6}}
	tests := []struct {
		name  string
		order []byte
	}{
		{name: "OpaqueRect truncated bounds", order: mcsTestOpaqueRectOrderWithBounds(mcsTestOpaqueRectOrder(0x01, false, 1, 1, 2, 2, 1, 2, 3), rdpOrderBounds, []byte{0x0f, 2, 0})},
		{name: "PatBlt truncated bounds", order: mcsTestOrderWithBounds(mcsTestPatBltOrder(0x09, true, 1, 1, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{1, 2, 3}, 0), rdpOrderBounds, []byte{0x0f, 2, 0})},
		{name: "OpaqueRect inverted bounds", order: mcsTestOpaqueRectOrderWithBounds(mcsTestOpaqueRectOrder(0x01, false, 1, 1, 2, 2, 1, 2, 3), rdpOrderBounds, []byte{0x0f, 4, 0, 3, 0, 2, 0, 4, 0})},
		{name: "PatBlt inverted bounds", order: mcsTestOrderWithBounds(mcsTestPatBltOrder(0x09, true, 1, 1, 2, 2, rdpPatBltPatCopy, [3]byte{}, [3]byte{1, 2, 3}, 0), rdpOrderBounds, []byte{0x0f, 4, 0, 3, 0, 2, 0, 4, 0})},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, test.order, 0, 0), 8, 8, 32, initial)
			if !errors.Is(err, ErrMCSConnection) || next != initial {
				t.Fatalf("state=%+v err=%v; want ErrMCSConnection and unchanged state %+v", next, err, initial)
			}
		})
	}
}

func TestParseRDPPrimaryOrderBoundsZeroDeltasAndNoImplicitInheritance(t *testing.T) {
	first := mcsTestOpaqueRectOrderWithBounds(mcsTestOpaqueRectOrder(0x09, true, 0, 0, 6, 6, 1, 2, 3), rdpOrderBounds, []byte{0x0f, 2, 0, 2, 0, 3, 0, 3, 0})
	second := mcsTestOpaqueRectOrderWithBounds(mcsTestOpaqueRectOrder(0x09, true, 0, 0, 6, 6, 4, 5, 6), rdpOrderBounds|rdpOrderZeroBoundsDeltas, nil)
	second[0] &^= rdpOrderTypeChange
	second = append(second[:1], second[2:]...)
	orders := append(first, second...)
	update, state, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(2, orders, 0, 0), 8, 8, 32, rdpPrimaryOrderState{})
	if err != nil || len(update.Rectangles) != 2 || state.bounds != [4]int32{2, 2, 3, 3} {
		t.Fatalf("absolute/zero bounds update=%+v state=%+v err=%v", update, state, err)
	}
	for _, rect := range update.Rectangles {
		if rect.X != 2 || rect.Y != 2 || rect.Width != 2 || rect.Height != 2 {
			t.Fatalf("zero-delta bounds not applied: %+v", rect)
		}
	}
	unbounded := mcsTestOpaqueRectOrder(0x01, false, 0, 0, 6, 6, 7, 8, 9)
	update, state, err = parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, unbounded, 0, 0), 8, 8, 32, state)
	if err != nil || len(update.Rectangles) != 1 || update.Rectangles[0].X != 0 || update.Rectangles[0].Y != 0 || update.Rectangles[0].Width != 6 || update.Rectangles[0].Height != 6 {
		t.Fatalf("bounds leaked into unbounded order: update=%+v state=%+v err=%v", update, state, err)
	}
}

func TestReadRDPPrimaryBoundsDeltaTakesPrecedenceOverAbsolute(t *testing.T) {
	previous := [4]int32{10, 20, 30, 40}
	// Both left-absolute and left-delta are set. Only the signed delta byte is consumed.
	got, rest, err := readRDPPrimaryBounds([]byte{0x11, 0xfe}, previous)
	if err != nil || got != [4]int32{8, 20, 30, 40} || len(rest) != 0 {
		t.Fatalf("bounds=%v rest=%x err=%v; want [8 20 30 40]", got, rest, err)
	}
}

func TestParseRDPPolygonCBAndEllipseCBApplySharedBounds(t *testing.T) {
	encodedBounds := []byte{0x0f, 2, 0, 2, 0, 3, 0, 3, 0} // inclusive [2,2]-[3,3]
	polygon := mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	ellipse := mcsTestEllipseCBOrder(1, 1, 5, 5, 9)
	tests := []struct {
		name      string
		order     []byte
		unbounded []byte
		state     rdpPrimaryOrderState
	}{
		{name: "polygon", order: mcsTestOrderWithBounds(polygon, rdpOrderBounds, encodedBounds), unbounded: polygon, state: mcsTestColorBrushState(7)},
		{name: "ellipse", order: mcsTestOrderWithBounds(ellipse, rdpOrderBounds, encodedBounds), unbounded: ellipse, state: mcsTestColorBrushState(9)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			update, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, test.order, 0, 0), 8, 8, 32, test.state)
			if err != nil || len(update.Rectangles) != 1 || next.bounds != [4]int32{2, 2, 3, 3} ||
				!update.Rectangles[0].hasClipBounds || update.Rectangles[0].clipBounds != [4]uint16{2, 2, 3, 3} {
				t.Fatalf("update=%+v bounds=%v err=%v", update, next.bounds, err)
			}
			fullUpdate, _, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, test.unbounded, 0, 0), 8, 8, 32, test.state)
			if err != nil || len(fullUpdate.Rectangles) != 1 {
				t.Fatalf("unbounded reference update=%+v err=%v", fullUpdate, err)
			}
			fullFB, err := NewRDPFramebuffer(8, 8)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fullFB.Apply(fullUpdate, time.Unix(153, 0)); err != nil {
				t.Fatal(err)
			}
			fb, err := NewRDPFramebuffer(8, 8)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fb.Apply(update, time.Unix(152, 0)); err != nil {
				t.Fatal(err)
			}
			fb.mu.Lock()
			defer fb.mu.Unlock()
			fullFB.mu.Lock()
			defer fullFB.mu.Unlock()
			painted := 0
			for y := 0; y < 8; y++ {
				for x := 0; x < 8; x++ {
					pixel := fb.image.RGBAAt(x, y)
					inside := x >= 2 && x <= 3 && y >= 2 && y <= 3
					if inside {
						if pixel != fullFB.image.RGBAAt(x, y) {
							t.Fatalf("clipped pixel at (%d,%d) = %#v, unbounded reference %#v", x, y, pixel, fullFB.image.RGBAAt(x, y))
						}
						if pixel != (color.RGBA{A: 0xff}) {
							painted++
						}
					} else if pixel != (color.RGBA{A: 0xff}) {
						t.Fatalf("pixel outside clipping at (%d,%d) = %#v", x, y, pixel)
					}
				}
			}
			if painted == 0 {
				t.Fatal("clipping removed every visible pixel")
			}
		})
	}
}

func TestParseRDPPrimaryBoundsZeroDeltasAndNonPersistentApplication(t *testing.T) {
	base := mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	state := mcsTestColorBrushState(7)
	absoluteBounds := mcsTestOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 2, 0, 2, 0, 3, 0, 3, 0})
	zeroBounds := mcsTestOrderWithBounds(base, rdpOrderBounds|rdpOrderZeroBoundsDeltas, nil)
	zeroBounds[0] &^= rdpOrderTypeChange                   // same primary order, cached type from the first order
	zeroBounds = append(zeroBounds[:1], zeroBounds[2:]...) // no orderType byte without TS_TYPE_CHANGE
	orders := append(absoluteBounds, zeroBounds...)
	update, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(2, orders, 0, 0), 8, 8, 32, state)
	if err != nil || len(update.Rectangles) != 2 || next.bounds != [4]int32{2, 2, 3, 3} {
		t.Fatalf("absolute/zero bounds update=%+v state=%+v err=%v", update, next, err)
	}
	for index, rect := range update.Rectangles {
		if !rect.hasClipBounds || rect.clipBounds != [4]uint16{2, 2, 3, 3} {
			t.Fatalf("order %d did not reuse clipping bounds: %+v", index, rect)
		}
	}

	// A subsequent order without TS_BOUNDS must not inherit the previous clip rectangle.
	unbounded := append([]byte(nil), base...)
	update, next, err = parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, unbounded, 0, 0), 8, 8, 32, next)
	if err != nil || len(update.Rectangles) != 1 || update.Rectangles[0].hasClipBounds || next.bounds != [4]int32{2, 2, 3, 3} {
		t.Fatalf("unbounded order inherited clipping: update=%+v state=%+v err=%v", update, next, err)
	}
}

func TestParseRDPPrimaryBoundsRejectsMalformedAndRollsBack(t *testing.T) {
	base := mcsTestPolygonCBOrder(1, 1, 7, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	initial := mcsTestColorBrushState(7)
	initial.bounds = [4]int32{1, 1, 6, 6}
	initial.polygonCBCoords = [2]int32{4, 4}
	tests := map[string][]byte{
		"zero bounds without bounds flag": mcsTestOrderWithBounds(base, rdpOrderZeroBoundsDeltas, nil),
		"truncated bounds":                mcsTestOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 2, 0}),
		"inverted bounds":                 mcsTestOrderWithBounds(base, rdpOrderBounds, []byte{0x0f, 5, 0, 2, 0, 4, 0, 3, 0}),
	}
	for name, order := range tests {
		t.Run(name, func(t *testing.T) {
			_, next, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, 32, initial)
			if err == nil || next.bounds != initial.bounds || next.polygonCBCoords != initial.polygonCBCoords {
				t.Fatalf("malformed bounds state=%+v err=%v; want prior bounds and coordinates", next, err)
			}
		})
	}
}

func TestParseRDPPrimaryBoundsOutsideShapeIsNoOp(t *testing.T) {
	order := mcsTestOrderWithBounds(mcsTestEllipseCBOrder(1, 1, 5, 5, 9), rdpOrderBounds,
		[]byte{0x0f, 6, 0, 6, 0, 7, 0, 7, 0})
	update, state, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, 32, mcsTestColorBrushState(9))
	if err != nil || len(update.Rectangles) != 0 || !state.ellipseCBUsed || state.bounds != [4]int32{6, 6, 7, 7} {
		t.Fatalf("outside-shape ellipse update=%+v state=%+v err=%v", update, state, err)
	}
}

func TestParseRDPPrimaryBoundsIntersectDesktop(t *testing.T) {
	order := mcsTestOrderWithBounds(mcsTestEllipseCBOrder(1, 1, 5, 5, 9), rdpOrderBounds,
		[]byte{0x0f, 0xfe, 0xff, 0xff, 0xff, 3, 0, 3, 0}) // [-2,-1]-[3,3]
	update, state, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, 32, mcsTestColorBrushState(9))
	if err != nil || len(update.Rectangles) != 1 || state.bounds != [4]int32{-2, -1, 3, 3} ||
		!update.Rectangles[0].hasClipBounds || update.Rectangles[0].clipBounds != [4]uint16{0, 0, 3, 3} {
		t.Fatalf("desktop-intersected bounds update=%+v state=%+v err=%v", update, state, err)
	}
}

func TestParseRDPPrimaryBoundsFullyOutsideDesktopIsNoOp(t *testing.T) {
	order := mcsTestOrderWithBounds(mcsTestEllipseCBOrder(1, 1, 5, 5, 9), rdpOrderBounds,
		[]byte{0x0f, 20, 0, 20, 0, 30, 0, 30, 0})
	update, state, err := parseRDPOrdersUpdateDataAt(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, 32, mcsTestColorBrushState(9))
	if err != nil || len(update.Rectangles) != 0 || !state.ellipseCBUsed || state.bounds != [4]int32{20, 20, 30, 30} {
		t.Fatalf("fully clipped ellipse update=%+v state=%+v err=%v", update, state, err)
	}
}

func FuzzReadRDPPrimaryBounds(f *testing.F) {
	f.Add([]byte{0x0f, 0, 0, 0, 0, 7, 0, 7, 0})
	f.Add([]byte{0x11, 0xff})
	f.Add([]byte{0xff, 0x7f, 0x7f, 0x7f, 0x7f})
	f.Fuzz(func(t *testing.T, data []byte) {
		previous := [4]int32{1, 1, 6, 6}
		got, _, err := readRDPPrimaryBounds(data, previous)
		if err != nil {
			if got != previous {
				t.Fatalf("failed decode changed prior bounds: got=%v want=%v", got, previous)
			}
			return
		}
		for _, edge := range got {
			if edge < math.MinInt16 || edge > math.MaxInt16 {
				t.Fatalf("decoded edge outside int16: %v", got)
			}
		}
		if got[0] > got[2] || got[1] > got[3] {
			t.Fatalf("decoded inverted bounds: %v", got)
		}
	})
}

func mcsTestSCBoundsBlock(left, top, right, bottom int16) []byte {
	out := []byte{0x0f} // Four absolute inclusive edges.
	for _, value := range []int16{left, top, right, bottom} {
		var encoded [2]byte
		binary.LittleEndian.PutUint16(encoded[:], uint16(value))
		out = append(out, encoded[:]...)
	}
	return out
}

func mcsTestSCOrderWithBounds(order []byte, bounds []byte) []byte {
	// Both SC builders emit control, type-change, then the one-byte field mask.
	if len(order) < 3 {
		return nil
	}
	out := append([]byte(nil), order[:3]...)
	out = append(out, bounds...)
	return append(out, order[3:]...)
}

func TestParseRDPOrdersUpdateClipsPolygonSCEllipseSC(t *testing.T) {
	for _, test := range []struct {
		name  string
		order []byte
	}{
		{name: "polygon", order: mcsTestPolygonSCOrder(0x0d, true, 1, 1, 0x0d, 0x01, [3]byte{0x12, 0x34, 0x56}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})},
		{name: "ellipse", order: mcsTestEllipseSCOrder(0x0d, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{0x12, 0x34, 0x56})},
	} {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestSCOrderWithBounds(test.order, mcsTestSCBoundsBlock(2, 2, 2, 2))
			update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if err != nil {
				t.Fatal(err)
			}
			if len(update.Rectangles) != 1 || !update.Rectangles[0].hasClipBounds ||
				update.Rectangles[0].clipBounds != [4]uint16{2, 2, 2, 2} {
				t.Fatalf("clipped update = %+v", update)
			}
			if test.name == "polygon" && !state.polygonSCUsed || test.name == "ellipse" && !state.ellipseSCUsed {
				t.Fatalf("SC order use not committed: %+v", state)
			}
			fb, err := NewRDPFramebuffer(8, 8)
			if err != nil {
				t.Fatal(err)
			}
			frame, err := fb.Apply(update, time.Unix(160, 0))
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(frame.PNG))
			if err != nil {
				t.Fatal(err)
			}
			for y := 0; y < 8; y++ {
				for x := 0; x < 8; x++ {
					got := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
					if x == 2 && y == 2 {
						if got != (color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}) {
							t.Fatalf("visible pixel = %#v", got)
						}
					} else if got != (color.RGBA{A: 0xff}) {
						t.Fatalf("pixel outside clipping bounds (%d,%d) = %#v", x, y, got)
					}
				}
			}
		})
	}
}

func TestParseRDPOrdersUpdateSCBoundsDeltaZeroReuseAndNoInheritance(t *testing.T) {
	polygon := mcsTestSCOrderWithBounds(
		mcsTestPolygonSCOrder(0x0d, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}),
		mcsTestSCBoundsBlock(1, 1, 6, 6),
	)
	ellipseDelta := mcsTestSCOrderWithBounds(
		mcsTestEllipseSCOrder(0x0d, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{4, 5, 6}),
		[]byte{0xf0, 1, 1, 0xff, 0xff}, // +1,+1,-1,-1 from the previous edges.
	)
	ellipseZero := mcsTestEllipseSCOrder(0x2d, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{7, 8, 9})
	ellipseNoBounds := mcsTestEllipseSCOrder(0x09, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{10, 11, 12})
	orders := append(append(append(append([]byte{}, polygon...), ellipseDelta...), ellipseZero...), ellipseNoBounds...)
	update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(4, orders, 0, 0), 8, 8, rdpPrimaryOrderState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(update.Rectangles) != 4 {
		t.Fatalf("expected four visible SC operations, got %+v", update)
	}
	want := [][4]uint16{{1, 1, 6, 6}, {2, 2, 5, 5}, {2, 2, 5, 5}, {0, 0, 0, 0}}
	for i, rect := range update.Rectangles {
		if i < 3 && (!rect.hasClipBounds || rect.clipBounds != want[i]) {
			t.Fatalf("order %d bounds = %+v, want %v", i, rect, want[i])
		}
		if i == 3 && rect.hasClipBounds {
			t.Fatalf("bounds leaked into order without TS_BOUNDS: %+v", rect)
		}
	}
	if state.bounds != [4]int32{2, 2, 5, 5} {
		t.Fatalf("session bounds = %v", state.bounds)
	}
}

func TestParseRDPOrdersUpdateSCRejectsInvalidBoundsControlsAndRollsBack(t *testing.T) {
	base := mcsTestPolygonSCOrder(0x0d, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})
	cases := []struct {
		name  string
		order []byte
	}{
		{name: "zero bounds without bounds flag", order: mcsTestPolygonSCOrder(0x29, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})},
		{name: "delta geometry coordinates", order: mcsTestPolygonSCOrder(0x1d, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})},
		{name: "unknown control bit", order: mcsTestPolygonSCOrder(0x4d, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0})},
		{name: "inverted bounds", order: mcsTestSCOrderWithBounds(base, []byte{0x0f, 4, 0, 4, 0, 2, 0, 2, 0})},
		{name: "truncated bounds", order: mcsTestSCOrderWithBounds(base, []byte{0x0f, 1, 0})},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			initial := rdpPrimaryOrderState{bounds: [4]int32{1, 1, 5, 5}}
			update, next, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, test.order, 0, 0), 8, 8, initial)
			if err == nil || len(update.Rectangles) != 0 || next.bounds != initial.bounds {
				t.Fatalf("malformed SC accepted: update=%+v next=%+v err=%v", update, next, err)
			}
		})
	}
	malformedSecond := mcsTestEllipseSCOrder(0x0d, true, 1, 1, 5, 5, 0x0d, 0x01, [3]byte{4, 5, 6})
	first := mcsTestSCOrderWithBounds(base, mcsTestSCBoundsBlock(1, 1, 5, 5))
	orders := append(append([]byte{}, first...), malformedSecond[:len(malformedSecond)-2]...)
	initial := rdpPrimaryOrderState{bounds: [4]int32{0, 0, 7, 7}}
	update, next, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(2, orders, 0, 0), 8, 8, initial)
	if err == nil || len(update.Rectangles) != 0 || next.bounds != initial.bounds {
		t.Fatalf("late SC failure was not atomic: update=%+v next=%+v err=%v", update, next, err)
	}
}

func TestParseRDPOrdersUpdateSCFullyClippedIsNoop(t *testing.T) {
	for _, test := range []struct {
		name  string
		block []byte
	}{
		{name: "bounds do not intersect shape", block: mcsTestSCBoundsBlock(6, 6, 7, 7)},
		{name: "bounds outside desktop", block: mcsTestSCBoundsBlock(20, 20, 21, 21)},
	} {
		t.Run(test.name, func(t *testing.T) {
			order := mcsTestSCOrderWithBounds(
				mcsTestPolygonSCOrder(0x0d, true, 1, 1, 0x0d, 0x01, [3]byte{1, 2, 3}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}), test.block)
			update, state, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if err != nil || len(update.Rectangles) != 0 || !state.polygonSCUsed {
				t.Fatalf("fully clipped polygon = %+v state=%+v err=%v", update, state, err)
			}
		})
	}
}

func TestParseRDPOrdersUpdateSCClippingPreservesAllROP2Operations(t *testing.T) {
	for rop := byte(rdpROP2Black); rop <= rdpROP2White; rop++ {
		t.Run(fmt.Sprintf("ROP2_%02x", rop), func(t *testing.T) {
			fb, err := NewRDPFramebuffer(8, 8)
			if err != nil {
				t.Fatal(err)
			}
			basePixel := [4]byte{0x55, 0xaa, 0x33, 0xff}
			initialPixels := make([]byte, 8*8*4)
			for i := 0; i < len(initialPixels); i += 4 {
				copy(initialPixels[i:i+4], basePixel[:])
			}
			if _, err := fb.Apply(RDPBitmapUpdate{Rectangles: []RDPBitmapRectangle{{Width: 8, Height: 8, Pixels: initialPixels}}}, time.Unix(161, 0)); err != nil {
				t.Fatal(err)
			}
			order := mcsTestSCOrderWithBounds(
				mcsTestPolygonSCOrder(0x0d, true, 1, 1, rop, 0x01, [3]byte{0x12, 0x34, 0x56}, 3, []byte{0x00, 3, 0, 0, 3, 0x7d, 0}),
				mcsTestSCBoundsBlock(2, 2, 2, 2),
			)
			update, _, err := parseRDPOrdersUpdateData(mcsTestOrdersUpdateData(1, order, 0, 0), 8, 8, rdpPrimaryOrderState{})
			if err != nil {
				t.Fatal(err)
			}
			frame, err := fb.Apply(update, time.Unix(162, 0))
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(frame.PNG))
			if err != nil {
				t.Fatal(err)
			}
			want := append([]byte(nil), basePixel[:]...)
			applyRDPROP2(want, [4]byte{0x12, 0x34, 0x56, 0xff}, rop)
			for y := 0; y < 8; y++ {
				for x := 0; x < 8; x++ {
					got := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
					expected := color.RGBA{R: basePixel[0], G: basePixel[1], B: basePixel[2], A: basePixel[3]}
					if x == 2 && y == 2 {
						expected = color.RGBA{R: want[0], G: want[1], B: want[2], A: want[3]}
					}
					if got != expected {
						t.Fatalf("pixel (%d,%d) = %#v, want %#v", x, y, got, expected)
					}
				}
			}
		})
	}
}
