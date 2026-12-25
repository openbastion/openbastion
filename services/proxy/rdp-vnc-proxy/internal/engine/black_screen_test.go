package engine

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

// blackLit: below, the screen is black. The pointer, drawn or not, is far under it.
const blackLit = 0.005

// litShare is the share of a screen's pixels, one in 16, that are not black. A black desktop is 0;
// Windows' own desktop, its logon screen and "Please wait" are not.
func litShare(img image.Image) float64 {
	b := img.Bounds()
	lit, seen := 0, 0
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			seen++
			if r, g, bl, _ := img.At(x, y).RGBA(); r>>8 > 8 || g>>8 > 8 || bl>>8 > 8 {
				lit++
			}
		}
	}
	return float64(lit) / float64(max(seen, 1))
}

func litFraction(m screenstream.Message) (float64, error) {
	img, err := png.Decode(bytes.NewReader(m.PNG))
	if err != nil {
		return 0, err
	}
	return litShare(img), nil
}

// withoutNotepad says what a screen on which Notepad was awaited shows instead. Two failures looked
// the same in CI ("Notepad's text area did not appear within 60 s", 25 December 2026): a session
// Windows leaves black, for which it never says the user's session is open, and a desktop on which
// Notepad is not. img is nil when nothing was drawn.
func withoutNotepad(img image.Image, logonNotified bool) string {
	said := "Windows never said the user's session is open"
	if logonNotified {
		said = "Windows said the user's session is open"
	}
	if img == nil {
		return "nothing was drawn, " + said
	}
	lit := litShare(img)
	if lit <= blackLit {
		return fmt.Sprintf("BLACK SCREEN (%.2f%% of the pixels lit), %s: the session shows no desktop at all, Notepad is not the question", 100*lit, said)
	}
	return fmt.Sprintf("a screen is shown (%.0f%% of the pixels lit), %s: Notepad is what is missing", 100*lit, said)
}

func TestLitFraction_TellsABlackScreenFromADesktop(t *testing.T) {
	message := func(img image.Image) screenstream.Message {
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			t.Fatal(err)
		}
		return screenstream.Message{PNG: out.Bytes()}
	}
	black := blackScreen()
	if lit, err := litFraction(message(black)); err != nil || lit != 0 {
		t.Fatalf("a black screen: %.3f lit, %v", lit, err)
	}
	// The pointer alone is not a desktop.
	if lit, err := litFraction(message(whiteMark(black, image.Rect(600, 400, 632, 432)))); err != nil || lit == 0 || lit > blackLit {
		t.Fatalf("a pointer on a black screen: %.4f lit, %v", lit, err)
	}
	if lit, err := litFraction(message(notepadScreen())); err != nil || lit <= blackLit {
		t.Fatalf("Notepad on the desktop: %.3f lit, %v", lit, err)
	}
	if _, err := litFraction(screenstream.Message{}); err == nil {
		t.Fatal("no PNG: no error")
	}
}

func TestWithoutNotepad_TellsABlackSessionFromADesktopWithoutNotepad(t *testing.T) {
	desktop := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	draw.Draw(desktop, desktop.Bounds(), image.White, image.Point{}, draw.Src)
	for _, c := range []struct {
		name     string
		img      image.Image
		notified bool
		want     []string
		not      string
	}{
		{"nothing drawn", nil, false, []string{"nothing was drawn", "never said"}, "BLACK SCREEN"},
		{"a black session", blackScreen(), false, []string{"BLACK SCREEN", "never said"}, "Notepad is what is missing"},
		{"black, yet open", blackScreen(), true, []string{"BLACK SCREEN", "Windows said"}, "never said"},
		{"a desktop", desktop, true, []string{"Notepad is what is missing", "Windows said"}, "BLACK SCREEN"},
	} {
		got := withoutNotepad(c.img, c.notified)
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q does not say %q", c.name, got, want)
			}
		}
		if strings.Contains(got, c.not) {
			t.Errorf("%s: %q says %q", c.name, got, c.not)
		}
	}
}

func blackScreen() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	draw.Draw(img, img.Bounds(), image.Black, image.Point{}, draw.Src)
	return img
}
