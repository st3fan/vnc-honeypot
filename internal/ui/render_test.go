package ui

import (
	"image"
	"testing"

	"github.com/st3fan/vnc-honeypot/internal/plant"
)

func TestLayoutControlsBoundsAndNoOverlap(t *testing.T) {
	canvas := image.Rect(0, 0, Width, Height)
	ctrls := LayoutControls()
	if len(ctrls) < 15 {
		t.Fatalf("expected at least 15 controls, got %d", len(ctrls))
	}

	seen := make(map[string]bool)
	for i, c := range ctrls {
		if seen[c.ID] {
			t.Fatalf("duplicate control ID: %s", c.ID)
		}
		seen[c.ID] = true

		if !c.Rect.In(canvas) {
			t.Fatalf("control %s rect %v out of canvas bounds %v", c.ID, c.Rect, canvas)
		}
		if c.Rect.Empty() {
			t.Fatalf("control %s has empty rect %v", c.ID, c.Rect)
		}

		// HitTest at center must return this control.
		cx := c.Rect.Min.X + c.Rect.Dx()/2
		cy := c.Rect.Min.Y + c.Rect.Dy()/2
		hit, ok := HitTest(cx, cy)
		if !ok || hit.ID != c.ID {
			t.Fatalf("HitTest(%d, %d) expected %s, got ok=%v hit=%s", cx, cy, c.ID, ok, hit.ID)
		}

		for j := i + 1; j < len(ctrls); j++ {
			if c.Rect.Overlaps(ctrls[j].Rect) {
				t.Fatalf("controls %s (%v) and %s (%v) overlap", c.ID, c.Rect, ctrls[j].ID, ctrls[j].Rect)
			}
		}
	}

	if _, ok := HitTest(5, 5); ok {
		t.Fatal("expected HitTest(5,5) in header background to miss")
	}
}

func TestRenderProducesValidFrame(t *testing.T) {
	p := plant.New()
	snap := p.Snapshot()
	img := Render(snap, -1, -1)
	if img.Bounds().Dx() != Width || img.Bounds().Dy() != Height {
		t.Fatalf("unexpected frame size: %v", img.Bounds())
	}

	// Ensure hover highlight changes pixels on the hovered control.
	ctrls := LayoutControls()
	cx := ctrls[0].Rect.Min.X + ctrls[0].Rect.Dx()/2
	cy := ctrls[0].Rect.Min.Y + ctrls[0].Rect.Dy()/2
	imgHover := Render(snap, cx, cy)
	diff := 0
	for i := range img.Pix {
		if img.Pix[i] != imgHover.Pix[i] {
			diff++
		}
	}
	if diff == 0 {
		t.Fatal("expected hover rendering to change border pixels")
	}
}
