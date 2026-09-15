package tui

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// colorCapable reports whether the terminal renders color at all. On a
// monochrome one the art would come out as a solid block of ▀, so we skip it.
// lipgloss strips the escape codes itself when the profile has no color, which
// is what this probes — as a call rather than a package var, since the profile
// isn't settled until bubbletea has set up its output.
func colorCapable() bool {
	return lipgloss.NewStyle().Foreground(lipgloss.Color("#ff0000")).Render("x") != "x"
}

// halfBlockArt renders img as cols×rows terminal cells. Each cell is a "▀"
// whose foreground is the upper pixel and background the lower one, so a cell
// carries two vertically stacked pixels — which also makes those pixels
// roughly square, given terminal cells are about twice as tall as they're wide.
func halfBlockArt(img image.Image, cols, rows int) string {
	if img == nil || cols < 1 || rows < 1 || !colorCapable() {
		return ""
	}
	px := downsample(img, cols, rows*2)

	var b strings.Builder
	for r := range rows {
		top, bottom := px[2*r], px[2*r+1]
		// Coalesce neighbouring cells that share both colors into one styled
		// run, so a frame isn't one escape sequence per cell.
		for x := 0; x < cols; {
			end := x + 1
			for end < cols && top[end] == top[x] && bottom[end] == bottom[x] {
				end++
			}
			style := lipgloss.NewStyle().
				Foreground(lipgloss.Color(hex(top[x]))).
				Background(lipgloss.Color(hex(bottom[x])))
			b.WriteString(style.Render(strings.Repeat("▀", end-x)))
			x = end
		}
		if r < rows-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// downsample box-filters img down to a w×h grid, returned row-major.
func downsample(img image.Image, w, h int) [][]color.RGBA {
	bounds := img.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw < 1 || sh < 1 {
		return nil
	}
	var sumR, sumG, sumB, n [][]uint64
	for range h {
		sumR = append(sumR, make([]uint64, w))
		sumG = append(sumG, make([]uint64, w))
		sumB = append(sumB, make([]uint64, w))
		n = append(n, make([]uint64, w))
	}
	for y := range sh {
		ty := y * h / sh
		for x := range sw {
			tx := x * w / sw
			r, g, bl, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			sumR[ty][tx] += uint64(r >> 8)
			sumG[ty][tx] += uint64(g >> 8)
			sumB[ty][tx] += uint64(bl >> 8)
			n[ty][tx]++
		}
	}
	grid := make([][]color.RGBA, h)
	for y := range h {
		grid[y] = make([]color.RGBA, w)
		for x := range w {
			if n[y][x] == 0 {
				continue
			}
			grid[y][x] = color.RGBA{
				R: uint8(sumR[y][x] / n[y][x]),
				G: uint8(sumG[y][x] / n[y][x]),
				B: uint8(sumB[y][x] / n[y][x]),
				A: 0xff,
			}
		}
	}
	return grid
}

func hex(c color.RGBA) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}
