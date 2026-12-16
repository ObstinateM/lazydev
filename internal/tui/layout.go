package tui

// The smallest terminal in which every panel still shows something.
const minWidth, minHeight = 50, 12

func (m *model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

// zoom is how much room the focused box takes. "+" and "_" change it.
type zoom int

const (
	zoomNone zoom = iota
	zoomHalf
	zoomFull
	zoomCount
)

// layout places the boxes. An empty rect means that the box is hidden. Drawing
// and the mouse both use it, so they always agree.
type layout struct {
	side []rect
	main rect
	// hints is the last line of the screen.
	hints rect
}

func (m *model) layout() layout {
	height := m.height - 1
	l := layout{side: make([]rect, len(m.panels)), hints: rect{0, height, m.width, 1}}
	left := (m.width + 1) / 3
	switch {
	case m.zoom != zoomNone && m.focus.main:
		left = 0
	case m.zoom == zoomFull:
		left = m.width
	case m.zoom == zoomHalf:
		left = m.width / 2
	}
	if left < m.width {
		l.main = rect{left, 0, m.width - left, height}
	}
	if m.zoom != zoomNone {
		if left > 0 {
			l.side[m.focus.side] = rect{0, 0, left, height}
		}
		return l
	}

	// The panels share the height by weight. The heaviest takes what the
	// division leaves.
	total, heaviest := 0, 0
	for i, p := range m.panels {
		total += p.weight
		if p.weight > m.panels[heaviest].weight {
			heaviest = i
		}
	}
	heights, rest := make([]int, len(m.panels)), height
	for i, p := range m.panels {
		heights[i] = max(3, height*p.weight/total)
		rest -= heights[i]
	}
	heights[heaviest] += rest
	y := 0
	for i, h := range heights {
		l.side[i] = rect{0, y, left, h}
		y += h
	}
	return l
}
