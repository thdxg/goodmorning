package tui

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

func testImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 0, 255})
		}
	}
	return img
}

func TestHalfBlockArtDimensions(t *testing.T) {
	if !colorCapable() {
		t.Skip("no color profile under `go test`; art is intentionally empty")
	}
	art := halfBlockArt(testImage(320, 180), 48, 13)
	lines := strings.Split(art, "\n")
	if len(lines) != 13 {
		t.Fatalf("got %d lines, want 13", len(lines))
	}
	for i, l := range lines {
		if n := strings.Count(l, "▀"); n != 48 {
			t.Errorf("line %d: %d cells, want 48", i, n)
		}
	}
}

func TestHalfBlockArtDegenerate(t *testing.T) {
	for _, tc := range []struct {
		name       string
		img        image.Image
		cols, rows int
	}{
		{"nil image", nil, 48, 13},
		{"zero cols", testImage(320, 180), 0, 13},
		{"zero rows", testImage(320, 180), 48, 0},
	} {
		if got := halfBlockArt(tc.img, tc.cols, tc.rows); got != "" {
			t.Errorf("%s: want empty art, got %d bytes", tc.name, len(got))
		}
	}
}

func TestThumbSize(t *testing.T) {
	for _, tc := range []struct {
		w, h               int
		wantCols, wantRows int
	}{
		{100, 40, 48, 13}, // capped at maxThumbCols
		{80, 24, 48, 13},
		// Narrow or short windows shrink it, keeping the 16:9 aspect rather
		// than letterboxing.
		{40, 20, 35, 10},
		{100, 16, 21, 6},
		{0, 0, 48, 13}, // before the first WindowSizeMsg
		{30, 12, 0, 0}, // too small to bother
		{10, 8, 0, 0},
	} {
		m := Model{width: tc.w, height: tc.h}
		cols, rows := m.thumbSize()
		if cols != tc.wantCols || rows != tc.wantRows {
			t.Errorf("thumbSize for %dx%d = %dx%d, want %dx%d",
				tc.w, tc.h, cols, rows, tc.wantCols, tc.wantRows)
		}
	}
}

// A terminal that reports its cell size should be believed over the 1:2
// fallback: these cells are 16x40, so a 16:9 cover needs fewer rows.
func TestThumbSizeUsesReportedCellSize(t *testing.T) {
	m := Model{width: 90, height: 30, caps: termCaps{cellW: 16, cellH: 40}}
	cols, rows := m.thumbSize()
	if cols != 48 || rows != 10 {
		t.Errorf("thumbSize = %dx%d, want 48x10", cols, rows)
	}
	// These cells are shorter relative to their width than the 1:2 fallback
	// assumes, so the same cover needs fewer rows than the fallback would give.
	_, dRows := (Model{width: 90, height: 30}).thumbSize()
	if dRows <= rows {
		t.Errorf("reported cell size gave %d rows, fallback %d: expected fewer", rows, dRows)
	}
}

func TestParseCellSize(t *testing.T) {
	for _, tc := range []struct {
		in   string
		h, w int
	}{
		{"\x1b[6;40;16t", 40, 16},
		{"\x1b_Gi=31;OK\x1b\\\x1b[6;34;14t\x1b[?62;22;52c", 34, 14},
		{"\x1b[?62;22;52c", 0, 0}, // terminal declined to answer
		{"\x1b[6;40t", 0, 0},      // malformed
		{"", 0, 0},
	} {
		h, w := parseCellSize([]byte(tc.in))
		if h != tc.h || w != tc.w {
			t.Errorf("parseCellSize(%q) = %d,%d want %d,%d", tc.in, h, w, tc.h, tc.w)
		}
	}
}
