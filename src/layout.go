package main

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// How messages are laid out. Windows and newspapers of the game centre every line and cannot scroll.
// Lines that belong to the left or right are therefore broken here and filled up with spaces to the
// same width, and a text that is too tall goes to several windows.

const (
	// The text of a window is at least 300 wide and of a newspaper 400. Sizes of the interface that
	// are not whole make letters up to 7 % wider.
	windowWidth = 278
	newsWidth   = 372
	pageHeight  = 400
	maxPages    = 6
	nbsp        = '\u00a0'
)

var (
	lineHeights = []int{12, 20, 12, 7}
	msgAligns   = []string{"", "left", "right"}
	listItem    = regexp.MustCompile(`^(\d{1,3}\.|[-*•])[ \x{a0}]`)
	fontSizes   = []int{10, 18, 10, 6} // of msgFonts at the scale 100 %
	pcFonts     = newMeasure(fontWidths, fontKerning, allScales()...)
	webFonts    = newMeasure(webWidths, nil, 100)
)

// measure knows how wide letters are. The game rounds every letter to whole pixels and moves some
// pairs of letters together, so at some scales
// of the interface letters and spaces grow differently. The server does not know the scale of a player,
// therefore lines are filled up in a way that suits all of them.
type measure struct {
	fonts  []map[rune]int
	pairs  []map[[2]rune]int // how much a letter changes when another one follows
	scales []int
	usual  []float64 // how wide ordinary text is at a scale, compared with 100 %
}

func allScales() (out []int) {
	for s := 100; s <= 500; s += 5 {
		out = append(out, s)
	}
	return out
}

const usualText = "The owner of a company does not play for days, players are disconnected and build stations or tracks. "

func newMeasure(fonts []map[int]string, kerning []map[string]map[int]string, scales ...int) *measure {
	m := &measure{fonts: letterSizes(fonts), scales: scales}
	for _, f := range kerning {
		pairs := map[[2]rune]int{}
		for first, changes := range f {
			for k, second := range changes {
				for _, a := range first {
					for _, b := range second {
						pairs[[2]rune{a, b}] = k
					}
				}
			}
		}
		m.pairs = append(m.pairs, pairs)
	}
	text := []cell{}
	for _, r := range usualText {
		text = append(text, cell{r: r})
	}
	for _, w := range m.widths(text) {
		m.usual = append(m.usual, w/float64(m.widthOf(text)))
	}
	return m
}

func letterSizes(fonts []map[int]string) (out []map[rune]int) {
	for _, f := range fonts {
		m := map[rune]int{}
		for w, letters := range f {
			for _, r := range letters {
				m[r] = w
			}
		}
		out = append(out, m)
	}
	return out
}

type cell struct {
	r    rune
	c, f int // colour and font
}

type styledRow struct {
	cells []cell
	text  bool // it belongs to the text of the message, not to the look
	next  bool // it continues the row before
}

func (m *measure) width(c cell) int {
	if w, ok := m.fonts[c.f][c.r]; ok {
		return w
	}
	if slices.Index(msgIcons, c.r) > 0 {
		return 10
	}
	return []int{7, 14, 8, 5}[c.f]
}

func (m *measure) widthOf(l []cell) (w int) {
	for i, c := range l {
		w += m.width(c) + m.closer(l, i)
	}
	return w
}

// closer says how much the width of a letter changes because of the next one.
func (m *measure) closer(l []cell, i int) int {
	if i+1 == len(l) || l[i].f >= len(m.pairs) || l[i].f != l[i+1].f || l[i].c != l[i+1].c {
		return 0
	}
	return m.pairs[l[i].f][[2]rune{l[i].r, l[i+1].r}]
}

// widths says how wide letters are at every scale.
func (m *measure) widths(l []cell) []float64 {
	out := make([]float64, len(m.scales))
	for n, c := range l {
		w, k, base := m.width(c), m.closer(l, n), fontSizes[c.f]
		icon := slices.Index(msgIcons, c.r) > 0
		for i, s := range m.scales {
			if icon {
				out[i] += float64(w*s) / 100
			} else {
				size := float64(base * s / 100)
				out[i] += math.Floor(float64(w)*size/float64(base)+0.5) + math.Round(float64(k)*size/float64(base))
			}
		}
	}
	return out
}

// styledRows fills the values into a template.
func styledRows(lines [][]msgPiece, vars map[string]string) (rows []styledRow) {
	for _, l := range lines {
		row := []cell{}
		text := slices.ContainsFunc(l, func(p msgPiece) bool { return strings.Contains(p.Text, "{text}") })
		for _, p := range l {
			own, f := max(0, slices.Index(msgColours, p.Colour)), max(0, slices.Index(msgFonts, p.Font))
			for _, r := range fill(p.Text, vars) {
				if r == '\n' {
					rows, row = append(rows, styledRow{cells: row, text: text}), []cell{}
					continue
				}
				c := own
				if isSpace(r) && len(row) > 0 && row[len(row)-1].f == f {
					c = row[len(row)-1].c // the colour of a space cannot be seen
				}
				row = append(row, cell{r, c, f})
			}
		}
		rows = append(rows, styledRow{cells: row, text: text})
	}
	// Without this the game would drop spaces that keep pictures in shape.
	for _, row := range rows {
		l := row.cells
		for i := range l {
			if l[i].r == ' ' && (i == 0 || i == len(l)-1 || isSpace(l[i-1].r) || isSpace(l[i+1].r)) {
				l[i].r = nbsp
			}
		}
	}
	return rows
}

// rowPieces turns rows into what the game script understands: a style and a text.
func rowPieces(rows []styledRow) ([][2]any, error) {
	out := [][2]any{}
	for n, x := range rows {
		row, last := x.cells, n == len(rows)-1
		if len(row) == 0 {
			if !last {
				out = append(out, [2]any{1, ""})
			}
			continue
		}
		for i := 0; i < len(row); {
			style, icon := row[i], max(0, slices.Index(msgIcons, row[i].r))
			var text strings.Builder
			if icon > 0 {
				i++
			}
			for i < len(row) && row[i].c == style.c && row[i].f == style.f && slices.Index(msgIcons, row[i].r) < 0 {
				text.WriteRune(row[i].r)
				i++
			}
			id := ((style.f*len(msgColours)+style.c)*len(msgIcons) + icon) * 2
			if i == len(row) && !last {
				id++
			}
			out = append(out, [2]any{id, text.String()})
		}
	}
	if len(out) == 0 {
		return nil, codeError("msg_empty")
	}
	if len(out) > maxPieces {
		return nil, codeError("msg_pieces")
	}
	if b, err := json.Marshal(out); err != nil || len(b) > maxMessageJSON-300 {
		return nil, codeError("msg_long")
	}
	return out, nil
}

// messagePieces lays a template out as the game does it.
func messagePieces(lines [][]msgPiece, vars map[string]string) ([][2]any, error) {
	return rowPieces(styledRows(lines, vars))
}

// item says how many letters the sign of a list has at the start of a row and whether it is a number.
func (r styledRow) item() (n int, numbered bool) {
	var s strings.Builder
	for _, c := range r.cells[:min(6, len(r.cells))] {
		s.WriteRune(c.r)
	}
	sign := listItem.FindString(s.String())
	return utf8.RuneCountInString(sign), sign != "" && sign[0] >= '0' && sign[0] <= '9'
}

func (r styledRow) height() int {
	if len(r.cells) == 0 {
		return lineHeights[0]
	}
	h := 0
	for _, c := range r.cells {
		h = max(h, lineHeights[c.f])
	}
	return h
}

func rowsHeight(rows []styledRow) (h int) {
	for _, r := range rows {
		h += r.height()
	}
	return h
}

// broken cuts a row into lines that fit. Lines after the first one of a list are indented.
// Numbers of a list are moved to the right, so that all of its texts start below each other.
func (m *measure) broken(row styledRow, width int, align string, numbers []float64) (out []styledRow) {
	if len(row.cells) == 0 {
		return []styledRow{row}
	}
	indent := []cell{}
	if align == "left" {
		if n, numbered := row.item(); n > 0 {
			own := m.widths(row.cells[:n])
			if numbered {
				gap := make([]float64, len(own))
				for i := range own {
					gap[i] = numbers[i] - own[i]
				}
				row.cells = append(m.blanks(row.cells[0], gap), row.cells...)
				own = numbers
			}
			indent = m.blanks(row.cells[0], own)
		}
	}
	add := func(l []cell) {
		if len(out) > 0 {
			l = append(slices.Clone(indent), l...)
		}
		out = append(out, styledRow{cells: slices.Clone(l), text: row.text, next: len(out) > 0})
	}
	for rest := row.cells; len(rest) > 0; {
		room := width
		if len(out) > 0 {
			room -= m.widthOf(indent)
		}
		end, space, w := 0, -1, 0
		for end < len(rest) {
			if rest[end].r == ' ' {
				space = end
			}
			if w += m.width(rest[end]); w > room && rest[end].r != ' ' {
				break
			}
			end++
		}
		switch {
		case end == len(rest):
			add(rest)
			rest = nil
		case space > 0:
			add(rest[:space])
			rest = rest[space+1:]
		default: // a word that is wider than the window
			end = max(1, end)
			add(rest[:end])
			rest = rest[end:]
		}
	}
	return out
}

// blanks makes a gap that is as wide as wanted at every scale. Every kind of space is rounded in its own
// way, so a mixture of them can follow letters. The monospaced font has no part in
// it: the game loads it only when it is needed, so its size on the screen of a player is not known.
func (m *measure) blanks(like cell, want []float64) (out []cell) {
	hard, soft := like, like
	hard.r, soft.r = nbsp, ' '
	h, w := m.widths([]cell{hard}), m.widths([]cell{soft})
	best, a, b := math.Inf(1), 0, 0
	for y := 0; y == 0 || float64(y)*w[0] < want[0]; y++ {
		middle := int((want[0] - float64(y)*w[0]) / h[0])
		for x := max(0, middle-4); x <= middle+5; x++ {
			if y > 0 && x < 2 {
				continue // the game drops soft spaces at the ends of a line
			}
			off := 0.0
			for i, s := range m.scales {
				d := (float64(x)*h[i] + float64(y)*w[i] - want[i]) * 100 / float64(s)
				if s%25 == 0 {
					d *= 2 // the game offers these
				}
				off += d * d
			}
			if off < best {
				best, a, b = off, x, y
			}
		}
	}
	if a > 0 {
		out = append(out, hard)
		out = append(out, slices.Repeat([]cell{soft}, b)...)
		out = append(out, slices.Repeat([]cell{hard}, a-1)...)
	}
	return out
}

func (m *measure) aligned(row styledRow, width int, align string) styledRow {
	if len(row.cells) == 0 || align == "" {
		return row
	}
	// The last letter is measured as it is when a space follows.
	space := row.cells[len(row.cells)-1]
	space.r = nbsp
	left, one := m.widths(append(slices.Clone(row.cells), space)), m.widths([]cell{space})
	for i := range left {
		left[i] = float64(width)*m.usual[i] - left[i] + one[i]
	}
	if align == "left" {
		gap := m.blanks(row.cells[len(row.cells)-1], left)
		slices.Reverse(gap)
		row.cells = append(slices.Clone(row.cells), gap...)
	} else {
		row.cells = append(m.blanks(row.cells[0], left), row.cells...)
	}
	return row
}

// brokenText breaks and aligns the rows of the text, the look stays as it is.
func (m *measure) brokenText(rows []styledRow, width int, align string) (out []styledRow) {
	numbers := make([]float64, len(m.scales)) // the widest number of a list
	for _, r := range rows {
		if n, numbered := r.item(); r.text && numbered {
			for i, w := range m.widths(r.cells[:n]) {
				numbers[i] = max(numbers[i], w)
			}
		}
	}
	for _, r := range rows {
		if !r.text {
			out = append(out, r)
			continue
		}
		for _, l := range m.broken(r, width, align, numbers) {
			out = append(out, m.aligned(l, width, align))
		}
	}
	return out
}

// smallText shows the text of a message in the normal font.
func smallText(lines [][]msgPiece) (out [][]msgPiece) {
	for _, l := range lines {
		l = slices.Clone(l)
		for i := range l {
			if strings.Contains(l[i].Text, "{text}") && l[i].Font == "b" {
				l[i].Font = ""
			}
		}
		out = append(out, l)
	}
	return out
}

// layout returns the rows of a newspaper or of one or more windows.
func (m *measure) layout(lines [][]msgPiece, vars map[string]string, via, align string) ([][]styledRow, error) {
	if via != "window" {
		rows := styledRows(compact(lines, vars["text"]), vars)
		if align != "" {
			rows = m.brokenText(rows, newsWidth, align)
		}
		_, err := rowPieces(rows)
		return [][]styledRow{rows}, err
	}
	plain := narrow(styledRows(lines, vars))
	rows := m.brokenText(plain, windowWidth, align)
	if rowsHeight(rows) > pageHeight {
		plain = narrow(styledRows(smallText(lines), vars))
		rows = m.brokenText(plain, windowWidth, align)
	}
	if rowsHeight(rows) <= pageHeight {
		if align == "" {
			rows = plain // the game breaks lines itself and knows better how much room there is
		}
		if _, err := rowPieces(rows); err == nil || err == codeError("msg_empty") {
			return [][]styledRow{rows}, err
		}
	}
	return pages(rows)
}

func pages(rows []styledRow) (out [][]styledRow, err error) {
	footer := 2 * lineHeights[0]
	for len(rows) > 0 {
		if len(rows[0].cells) == 0 && len(out) > 0 {
			rows = rows[1:]
			continue
		}
		n := 1
		for n < len(rows) && rowsHeight(rows[:n+1]) <= pageHeight-footer {
			n++
		}
		// The number of the page takes two pieces more.
		for n > 1 {
			if p, err := rowPieces(rows[:n]); err == nil && len(p) <= maxPieces-2 || err == codeError("msg_empty") {
				if b, _ := json.Marshal(p); len(b) <= maxMessageJSON-400 {
					break
				}
			}
			n--
		}
		// Better to end a page before a paragraph than in the middle of it.
		if n < len(rows) {
			for i := n; i > n*2/3; i-- {
				if !rows[i].next {
					n = i
					break
				}
			}
		}
		out, rows = append(out, rows[:n]), rows[n:]
	}
	if len(out) > maxPages {
		return nil, codeError("msg_long")
	}
	if len(out) > 1 {
		for i := range out {
			number := styledRow{}
			for _, r := range fmt.Sprintf("%d / %d", i+1, len(out)) {
				number.cells = append(number.cells, cell{r, 0, 0})
			}
			out[i] = append(slices.Clone(out[i]), styledRow{}, number)
		}
	}
	for _, p := range out {
		if _, err := rowPieces(p); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// shownRows is a page for the preview in the browser.
func shownRows(rows []styledRow) (out [][]msgPiece) {
	for _, r := range rows {
		l := []msgPiece{}
		for i, c := range r.cells {
			if i == 0 || c.c != r.cells[i-1].c || c.f != r.cells[i-1].f {
				l = append(l, msgPiece{Colour: msgColours[c.c], Font: msgFonts[c.f]})
			}
			l[len(l)-1].Text += string(c.r)
		}
		out = append(out, l)
	}
	return out
}

// Pictures made of letters are as wide as a newspaper, a window has room for fewer letters.
const windowColumns = 37

// narrow cuts pictures so that they fit into a window, if possible between two parts of them.
func narrow(rows []styledRow) (out []styledRow) {
	picture := func(r styledRow) bool {
		return !r.text && len(r.cells) > 0 && !slices.ContainsFunc(r.cells, func(c cell) bool { return c.f != 2 })
	}
	for i := 0; i < len(rows); {
		n := i
		for n < len(rows) && picture(rows[n]) && len(rows[n].cells) == len(rows[i].cells) {
			n++
		}
		if n == i {
			out, i = append(out, rows[i]), i+1
			continue
		}
		block, wide := rows[i:n], len(rows[i].cells)
		i = n
		if wide <= windowColumns {
			out = append(out, block...)
			continue
		}
		if small := smallBanner(block); small != nil {
			out = append(out, small...)
			continue
		}
		// What is just outside of the cut should be empty or a line that goes on.
		harm := func(col int) (h int) {
			for _, r := range block {
				switch {
				case col < 0 || col >= wide || isSpace(r.cells[col].r) || r.cells[col].r == '=':
				case r.cells[col].r == '_':
					h++
				default:
					h += 4
				}
			}
			return h
		}
		from, to, best := 0, windowColumns, 1<<30
		for size := windowColumns; size >= windowColumns*3/4; size-- {
			for a := 0; a+size <= wide; a++ {
				score := 2*(harm(a-1)+harm(a+size)) + windowColumns - size
				if a > 0 {
					score += harm(a-2) + 1
				}
				if a+size < wide {
					score += harm(a + size + 1)
				}
				if score < best {
					from, to, best = a, a+size, score
				}
			}
		}
		for _, r := range block {
			r.cells = slices.Clone(r.cells[from:to])
			for _, k := range []int{0, len(r.cells) - 1} {
				if r.cells[k].r == ' ' {
					r.cells[k].r = nbsp
				}
			}
			out = append(out, r)
		}
	}
	return out
}

// smallBanner replaces the big lettering, which cannot be cut.
func smallBanner(block []styledRow) (out []styledRow) {
	for _, x := range builtinTemplates() {
		if x.Builtin != "banner" {
			continue
		}
		wide := styledRows(x.Lines, nil)
		if len(block) > len(wide) {
			return nil
		}
		for i, r := range block {
			for k, c := range r.cells {
				if k >= len(wide[i].cells) || wide[i].cells[k].r != c.r {
					return nil
				}
			}
			row := styledRow{}
			for _, c := range smallLetters[min(i, len(smallLetters)-1)] {
				if c == ' ' {
					c = nbsp
				}
				row.cells = append(row.cells, cell{c, r.cells[0].c, 2})
			}
			out = append(out, row)
		}
	}
	return out
}

var smallLetters = []string{
	" ##  ###  #### #  # ##### ##### ### ",
	"#  # #  # #    ## #   #     #   #  #",
	"#  # ###  ###  # ##   #     #   #  #",
	"#  # #    #    #  #   #     #   #  #",
	" ##  #    #### #  #   #     #   ### ",
	"====================================",
}
