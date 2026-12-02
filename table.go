package main

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// tableCellSep joins cells in the width-independent form produced by HTMLToText.
// Search, yank, and notifications keep this one-line-per-row text. The message
// pane splits on it and realigns the columns to the panel width.
const tableCellSep = " | "

// flattenTableCell collapses block breaks inside a table cell to single spaces
// without eating characters that belong to ANSI or OSC 8 sequences.
func flattenTableCell(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\t", " ")

	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true
	inEsc := false
	osc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inEsc {
			b.WriteByte(c)
			if osc {
				if c == '\\' && i > 0 && s[i-1] == 0x1b {
					inEsc = false
					osc = false
				} else if c == 0x07 {
					inEsc = false
					osc = false
				}
			} else if c >= 0x40 && c <= 0x7e {
				inEsc = false
			}
			continue
		}
		if c == 0x1b {
			inEsc = true
			osc = i+1 < len(s) && s[i+1] == ']'
			prevSpace = false
			b.WriteByte(c)
			continue
		}
		if c == ' ' {
			if prevSpace {
				continue
			}
			prevSpace = true
			b.WriteByte(' ')
			continue
		}
		prevSpace = false
		b.WriteByte(c)
	}
	return strings.TrimRight(b.String(), " ")
}

// sanitizeTableCell makes a cell safe to join with tableCellSep.
func sanitizeTableCell(s string) string {
	return strings.ReplaceAll(flattenTableCell(s), tableCellSep, " │ ")
}

// formatPipeTable renders rows as one line each. Short rows are padded so every
// line has the same number of cells. A single-column table stays plain lines.
func formatPipeTable(rows [][]string) string {
	cols := 0
	var kept [][]string
	for _, row := range rows {
		if tableRowEmpty(row) {
			continue
		}
		if len(row) > cols {
			cols = len(row)
		}
		kept = append(kept, row)
	}
	if len(kept) == 0 {
		return ""
	}
	var b strings.Builder
	for i, row := range kept {
		if i > 0 {
			b.WriteByte('\n')
		}
		if cols < 2 {
			if len(row) > 0 {
				b.WriteString(row[0])
			}
			continue
		}
		for len(row) < cols {
			row = append(row, "")
		}
		b.WriteString(strings.Join(row[:cols], tableCellSep))
	}
	return b.String()
}

func tableRowEmpty(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(stripANSI(cell)) != "" {
			return false
		}
	}
	return true
}

func splitTableRow(line string) ([]string, bool) {
	if !strings.Contains(line, tableCellSep) {
		return nil, false
	}
	parts := strings.Split(line, tableCellSep)
	if len(parts) < 2 {
		return nil, false
	}
	return parts, true
}

// takeTableRun returns a run of consecutive pipe-rows that share a column count.
// A single line, or a run whose columns disagree, is left for normal wrapping.
func takeTableRun(lines []string, start int) ([][]string, int) {
	if start >= len(lines) {
		return nil, 0
	}
	first, ok := splitTableRow(lines[start])
	if !ok {
		return nil, 0
	}
	cols := len(first)
	var rows [][]string
	j := start
	for j < len(lines) {
		cells, ok := splitTableRow(lines[j])
		if !ok || len(cells) != cols {
			break
		}
		rows = append(rows, cells)
		j++
	}
	if len(rows) < 2 || cols < 2 {
		return nil, 0
	}
	return rows, len(rows)
}

// layoutMessageBody wraps prose to maxW and realigns pipe-separated table rows
// so columns stay lined up. Messages with no table match wordWrap.
func layoutMessageBody(body string, maxW int) []string {
	if maxW <= 0 || !strings.Contains(body, tableCellSep) {
		return wordWrap(body, maxW)
	}
	raw := strings.Split(body, "\n")
	var out []string
	var prose []string
	flushProse := func() {
		if len(prose) == 0 {
			return
		}
		out = append(out, wordWrap(strings.Join(prose, "\n"), maxW)...)
		prose = nil
	}
	for i := 0; i < len(raw); {
		rows, n := takeTableRun(raw, i)
		if n > 0 {
			flushProse()
			out = append(out, renderAlignedTable(rows, maxW)...)
			i += n
			continue
		}
		prose = append(prose, raw[i])
		i++
	}
	flushProse()
	return out
}

func renderAlignedTable(rows [][]string, maxW int) []string {
	if len(rows) == 0 || len(rows[0]) == 0 {
		return nil
	}
	cols := len(rows[0])
	sepPlain := " │ "
	sepW := lipgloss.Width(sepPlain)
	gaps := 0
	if cols > 1 {
		gaps = sepW * (cols - 1)
	}
	fallback := func() []string {
		return wordWrap(formatPipeTable(rows), maxW)
	}
	if maxW <= gaps || maxW < cols {
		return fallback()
	}
	budget := maxW - gaps
	natural := make([]int, cols)
	for c := 0; c < cols; c++ {
		natural[c] = 1
		for _, row := range rows {
			if c >= len(row) {
				continue
			}
			if w := lipgloss.Width(row[c]); w > natural[c] {
				natural[c] = w
			}
		}
	}
	widths := fitColumnWidths(natural, budget)
	sum := 0
	for _, w := range widths {
		sum += w
	}
	if sum > budget {
		return fallback()
	}

	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("#888888"))
	sep := dim.Render(sepPlain)
	bold := lipgloss.NewStyle().Bold(true)

	var lines []string
	for ri, row := range rows {
		wrapped := make([][]string, cols)
		height := 1
		for c := 0; c < cols; c++ {
			content := ""
			if c < len(row) {
				content = row[c]
			}
			if ri == 0 && content != "" && !strings.Contains(content, "\x1b") {
				content = bold.Render(content)
			}
			cellLines := wrapCell(content, widths[c])
			wrapped[c] = cellLines
			if len(cellLines) > height {
				height = len(cellLines)
			}
		}
		for h := 0; h < height; h++ {
			var b strings.Builder
			for c := 0; c < cols; c++ {
				piece := ""
				if h < len(wrapped[c]) {
					piece = wrapped[c][h]
				}
				if c > 0 {
					b.WriteString(sep)
				}
				b.WriteString(padRightVisible(piece, widths[c]))
			}
			lines = append(lines, strings.TrimRight(b.String(), " "))
		}
		if ri == 0 {
			lines = append(lines, tableRule(widths, dim))
		}
	}
	return lines
}

func wrapCell(content string, width int) []string {
	if width < 1 {
		width = 1
	}
	if strings.TrimSpace(stripANSI(content)) == "" {
		return []string{""}
	}
	lines := wordWrap(content, width)
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

func padRightVisible(s string, w int) string {
	vis := lipgloss.Width(s)
	if vis >= w {
		return s
	}
	return s + strings.Repeat(" ", w-vis)
}

// fitColumnWidths shrinks the widest columns until they fit in budget.
func fitColumnWidths(natural []int, budget int) []int {
	widths := append([]int(nil), natural...)
	sum := 0
	for i := range widths {
		if widths[i] < 1 {
			widths[i] = 1
		}
		sum += widths[i]
	}
	if sum <= budget {
		return widths
	}
	for sum > budget {
		idx := -1
		best := 0
		for i, w := range widths {
			if w <= 1 {
				continue
			}
			if w > best || (w == best && i > idx) {
				best = w
				idx = i
			}
		}
		if idx < 0 {
			break
		}
		widths[idx]--
		sum--
	}
	return widths
}

func tableRule(widths []int, dim lipgloss.Style) string {
	var b strings.Builder
	for i, w := range widths {
		if i > 0 {
			b.WriteString(dim.Render("─┼─"))
		}
		if w > 0 {
			b.WriteString(dim.Render(strings.Repeat("─", w)))
		}
	}
	return b.String()
}
