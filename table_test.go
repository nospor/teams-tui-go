package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestHTMLToTextTableKeepsSurroundingText(t *testing.T) {
	html := `<p>Summary of Outstanding Issues:</p><p>&nbsp;</p>` +
		`<table><tbody>` +
		`<tr><th>Issue Id</th><th>Summary</th><th>State</th><th>Assignee</th></tr>` +
		`<tr><td><p>SRDS-126</p></td><td><p>Auth: Purchase an access license online</p></td><td><p>Submitted</p></td><td><p>peter.howe</p></td></tr>` +
		`<tr><td><p>SRDS-96</p></td><td><p>API Applications</p></td><td><p>Submitted</p></td><td><p>Unassigned</p></td></tr>` +
		`</tbody></table>` +
		`<p>tagged as Post_Closure</p>`
	got := stripANSI(HTMLToText(html, nil, nil, nil))
	want := "Summary of Outstanding Issues:\n" +
		"\u00a0\n" +
		"Issue Id | Summary | State | Assignee\n" +
		"SRDS-126 | Auth: Purchase an access license online | Submitted | peter.howe\n" +
		"SRDS-96 | API Applications | Submitted | Unassigned\n" +
		"tagged as Post_Closure"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestHTMLToTextTableCellFormatting(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)

	html := `<table>` +
		`<tr><td><b>Issue Id</b></td><td><a href="https://example.com/SRDS-126">SRDS-126</a></td></tr>` +
		`<tr><td><p>foo</p><p>bar</p></td><td>Done</td></tr>` +
		`</table>`
	raw := HTMLToText(html, nil, nil, nil)
	got := stripANSI(raw)
	want := "Issue Id | SRDS-126\nfoo bar | Done"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if !strings.Contains(raw, "\x1b]8;;https://example.com/SRDS-126") {
		t.Errorf("expected the ticket link to stay clickable, got %q", raw)
	}
	if strings.Contains(got, "https://example.com/SRDS-126") {
		t.Errorf("table cell repeated the URL beside the link text: %q", got)
	}
	if !strings.Contains(raw, "\x1b[1m") {
		t.Errorf("expected bold inside the cell, got %q", raw)
	}
}

func TestHTMLToTextTableEmptyCellsAndColspan(t *testing.T) {
	html := `<table>` +
		`<tr><td colspan="2">Wide</td><td>End</td></tr>` +
		`<tr><td>A</td><td></td><td>C</td></tr>` +
		`<tr><td>1</td><td>2</td><td>3</td></tr>` +
		`</table>`
	got := stripANSI(HTMLToText(html, nil, nil, nil))
	want := "Wide |  | End\nA |  | C\n1 | 2 | 3"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestHTMLToTextOutsideTableUnchanged(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)

	list := stripANSI(HTMLToText(`<ul><li>one</li><li>two</li></ul>`, nil, nil, nil))
	if list != "• one\n• two" {
		t.Errorf("list got %q", list)
	}
	paras := stripANSI(HTMLToText(`<p>one</p><p>two</p>`, nil, nil, nil))
	if paras != "one\ntwo" {
		t.Errorf("paragraphs got %q", paras)
	}
	link := stripANSI(HTMLToText(`<p>see <a href="https://example.com/items/42">thing</a> now</p>`, nil, nil, nil))
	if link != "see thing (https://example.com/items/42) now" {
		t.Errorf("link got %q", link)
	}
}

func TestLayoutMessageBodyAlignsTable(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)

	body := "Summary of Outstanding Issues:\n" +
		"\n" +
		"Issue Id | Summary | State | Assignee\n" +
		"SRDS-126 | Auth: Purchase an access license online (OUAS feature) | Submitted | peter.howe\n" +
		"SRDS-96 | API Applications to allow for white label and partner DSP integrations | Submitted | Unassigned\n" +
		"\n" +
		"tagged as Post_Closure"
	lines := layoutMessageBody(body, 72)
	plain := stripANSI(strings.Join(lines, "\n"))
	if !strings.HasPrefix(plain, "Summary of Outstanding Issues:\n\n") {
		t.Fatalf("title was not left alone:\n%s", plain)
	}
	if !strings.HasSuffix(plain, "tagged as Post_Closure") {
		t.Fatalf("trailing sentence missing:\n%s", plain)
	}

	var data string
	for _, line := range lines {
		p := stripANSI(line)
		if strings.Contains(p, "SRDS-126") {
			data = p
			break
		}
	}
	if data == "" || !strings.Contains(data, "peter.howe") || !strings.Contains(data, "Submitted") {
		t.Fatalf("expected one aligned data row, got %q\nfull:\n%s", data, plain)
	}
	if strings.Contains(data, " | ") {
		t.Fatalf("data row still uses the raw pipe form: %q", data)
	}
	for _, line := range lines {
		if w := lipgloss.Width(line); w > 72 {
			t.Errorf("line wider than 72 (%d): %q", w, stripANSI(line))
		}
	}

	idCol := strings.Index(stripANSI(lines[2]), "Issue Id")
	sumCol := strings.Index(stripANSI(lines[2]), "Summary")
	if idCol < 0 || sumCol < 0 {
		t.Fatalf("header row missing: %q", stripANSI(lines[2]))
	}
	if strings.Index(data, "SRDS-126") != idCol {
		t.Errorf("issue id column = %d, header = %d (%q)", strings.Index(data, "SRDS-126"), idCol, data)
	}
	if strings.Index(data, "Auth:") != sumCol {
		t.Errorf("summary column = %d, header = %d (%q)", strings.Index(data, "Auth:"), sumCol, data)
	}
}

func TestLayoutMessageBodyWrapsWideColumn(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)

	body := "Issue Id | Summary | Assignee\n" +
		"SRDS-126 | Auth: Purchase an access license online (OUAS feature) | peter.howe"
	lines := layoutMessageBody(body, 40)
	var sawID, sawWrap bool
	for _, line := range lines {
		if w := lipgloss.Width(line); w > 40 {
			t.Errorf("line wider than 40 (%d): %q", w, stripANSI(line))
		}
		p := stripANSI(line)
		if strings.Contains(p, "SRDS-126") {
			sawID = true
			if !strings.Contains(p, "peter.howe") {
				t.Errorf("assignee left the issue row: %q", p)
			}
		}
		if strings.Contains(p, "online") && !strings.Contains(p, "SRDS-126") {
			sawWrap = true
		}
	}
	if !sawID || !sawWrap {
		t.Fatalf("summary did not wrap inside its column:\n%s", stripANSI(strings.Join(lines, "\n")))
	}
}

func TestLayoutMessageBodyLeavesProseAlone(t *testing.T) {
	prose := "Hello\n\n- one item\n- two items"
	if got, want := strings.Join(layoutMessageBody(prose, 24), "\n"), strings.Join(wordWrap(prose, 24), "\n"); got != want {
		t.Errorf("prose layout changed\ngot  %q\nwant %q", got, want)
	}
	single := "choose a | b today"
	if got, want := strings.Join(layoutMessageBody(single, 80), "\n"), strings.Join(wordWrap(single, 80), "\n"); got != want {
		t.Errorf("single pipe line was treated as a table\ngot  %q\nwant %q", got, want)
	}
}
