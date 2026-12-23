package engine

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
)

// clipboardAgainstWindows runs only in the Windows CI: how it decides that Notepad took a key is
// proven here, on screens with the geometry measured on the captures of 23 December 2026.

var notepadText = image.Rect(1, 128, 783, 579)

func notepadScreen(marks ...image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	fill := func(r image.Rectangle, c color.Color) {
		draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(img.Bounds(), color.RGBA{0, 90, 200, 255})
	fill(image.Rect(1, 79, 799, 126), color.White)                     // title and menu
	fill(image.Rect(1, 126, 799, 618), color.RGBA{247, 243, 247, 255}) // rule, scroll bars and status bar, at 16 bpp
	fill(notepadText, color.White)
	for _, r := range marks {
		fill(r, color.Black)
	}
	return img
}

func whiteMark(img *image.RGBA, r image.Rectangle) *image.RGBA {
	draw.Draw(img, r, image.White, image.Point{}, draw.Src)
	return img
}

func TestTextAreaAround_IsNotepadsTextAloneWithOrWithoutText(t *testing.T) {
	for name, img := range map[string]image.Image{
		"empty": notepadScreen(), "with a line": notepadScreen(image.Rect(5, 131, 200, 143)),
		"with the caret on the point's row": notepadScreen(image.Rect(5, 128, 6, 146)),
	} {
		x, y, ok := whiteSquareCentre(img, 120)
		if !ok {
			t.Fatalf("%s: no text area found", name)
		}
		if got := textAreaAround(img, int(x), int(y)); got != notepadText {
			t.Fatalf("%s: area %v, want %v", name, got, notepadText)
		}
	}
	if got := textAreaAround(notepadScreen(), 1000, 700); !got.Empty() {
		t.Fatalf("a point of the desktop has the text area %v", got)
	}
}

func TestLetterTyped_OnlyALetterInTheTextArea(t *testing.T) {
	letter, caret := image.Rect(5, 135, 12, 142), image.Rect(5, 128, 6, 146)
	for name, c := range map[string]struct {
		before, after image.Image
		want          bool
	}{
		"nothing changed (the CI failure)":       {notepadScreen(), notepadScreen(), false},
		"the caret appeared":                     {notepadScreen(), notepadScreen(caret), false},
		"the caret went away":                    {notepadScreen(caret), notepadScreen(), false},
		"a two-pixel caret appeared":             {notepadScreen(), notepadScreen(image.Rect(5, 128, 7, 146)), false},
		"a two-pixel caret moved along its line": {notepadScreen(image.Rect(5, 128, 7, 146)), notepadScreen(image.Rect(20, 128, 22, 146)), false},
		"the title changed":                      {notepadScreen(), notepadScreen(image.Rect(30, 88, 60, 98)), false},
		"the status bar changed":                 {notepadScreen(), whiteMark(notepadScreen(), image.Rect(379, 602, 440, 612)), false},
		"a white mark beside Notepad appeared":   {notepadScreen(), whiteMark(notepadScreen(), image.Rect(900, 140, 920, 160)), false},
		"a window opened over the text":          {notepadScreen(), notepadScreen(image.Rect(300, 200, 700, 500)), false},
		"no screen":                              {notepadScreen(), nil, false},
		"a letter":                               {notepadScreen(), notepadScreen(letter), true},
		"a letter, the caret moved after it":     {notepadScreen(caret), notepadScreen(letter, image.Rect(13, 128, 14, 146)), true},
		"a letter, with the late ones before":    {notepadScreen(), notepadScreen(image.Rect(5, 135, 45, 142)), true},
		"a letter after a text already present":  {notepadScreen(image.Rect(5, 135, 100, 142)), notepadScreen(image.Rect(5, 135, 108, 142)), true},
	} {
		if got := letterTyped(c.before, c.after, notepadText); got != c.want {
			t.Errorf("%s: typed %v, want %v", name, got, c.want)
		}
	}
}

func TestTypeUntilSeen_StopsAtTheFirstSeenAndCountsTheAttempts(t *testing.T) {
	for _, seenOn := range []int{1, 3, 5} {
		calls := 0
		attempts, err := typeUntilSeen(5, func(attempt int) (bool, error) {
			calls++
			if attempt != calls {
				t.Fatalf("call %d told attempt %d", calls, attempt)
			}
			return attempt == seenOn, nil
		})
		if err != nil || attempts != seenOn || calls != seenOn {
			t.Fatalf("seen on attempt %d: %d attempt(s), %d call(s), %v", seenOn, attempts, calls, err)
		}
	}
}

func TestTypeUntilSeen_FailsAfterTheLastAttemptSayingHowMany(t *testing.T) {
	calls := 0
	attempts, err := typeUntilSeen(5, func(int) (bool, error) { calls++; return false, nil })
	if err == nil || calls != 5 || attempts != 5 || !strings.Contains(err.Error(), "after 5 attempt(s)") {
		t.Fatalf("never seen: %d attempt(s), %d call(s), %v", attempts, calls, err)
	}
}

// A session that ended is not a lost click: no other attempt hides it.
func TestTypeUntilSeen_AnErrorEndsItAtOnce(t *testing.T) {
	ended, calls := errors.New("ended"), 0
	_, err := typeUntilSeen(5, func(int) (bool, error) { calls++; return false, ended })
	if !errors.Is(err, ended) || calls != 1 || !strings.Contains(err.Error(), "attempt 1 of 5") {
		t.Fatalf("%d call(s), %v", calls, err)
	}
}
