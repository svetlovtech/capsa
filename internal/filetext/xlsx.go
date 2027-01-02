package filetext

import (
	"archive/zip"
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// sheetRowsKept is how many rows of a sheet are read after its header, and
// sheetCellChars is the longest cell read. A sheet is a table to look at, not a
// text to find a word in: the rest of its rows are said by a count, and a cell
// that holds a document is cut at a character's end.
const (
	sheetRowsKept  = 50
	sheetCellChars = 200
)

// readXLSX reads a workbook: every sheet of the book under its heading, as a
// Markdown table of its header and its first rows — the rows left out are said
// by a count — and each cell's value as it is stored.
func readXLSX(ctx context.Context, _ *Reader, src *source) (*draft, error) {
	zr, err := openArchive(src.data)
	if err != nil {
		return nil, err
	}
	shared, err := sharedStrings(ctx, zr)
	if err != nil {
		return nil, err
	}
	rels, err := relationships(ctx, zr, "xl/_rels/workbook.xml.rels")
	if err != nil {
		return nil, err
	}
	data, err := part(zr, "xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	book, err := parseXML(ctx, data)
	if err != nil {
		return nil, err
	}
	w := &xlsxWriter{shared: shared}
	for _, s := range book.find("sheets").all("sheet") {
		if err := w.sheet(ctx, zr, s.attr("name"), "xl/"+strings.TrimPrefix(strings.TrimPrefix(rels[s.attr("id")], "/"), "xl/")); err != nil {
			return nil, err
		}
	}
	d := &draft{
		reader: "xlsx",
		text:   strings.TrimRight(w.sb.String(), "\n"),
		facts:  facts{Sheets: w.sheets},
	}
	if w.cut > 0 {
		d.warnings = append(d.warnings, fmt.Sprintf("%d cell(s) are cut at %d characters", w.cut, sheetCellChars))
	}
	return d, nil
}

// sharedStrings reads the strings a workbook shares, by their index. A phonetic
// guide beside a string is not the string.
func sharedStrings(ctx context.Context, zr *zip.Reader) ([]string, error) {
	data, err := optionalPart(zr, "xl/sharedStrings.xml")
	if err != nil || data == nil {
		return nil, err
	}
	root, err := parseXML(ctx, data)
	if err != nil {
		return nil, fmt.Errorf("the workbook's strings cannot be read: %w", err)
	}
	items := root.find("sst").all("si")
	out := make([]string, 0, len(items))
	for _, si := range items {
		out = append(out, si.words())
	}
	return out, nil
}

// xlsxWriter writes a workbook, sheet by sheet.
type xlsxWriter struct {
	sb     strings.Builder
	shared []string
	sheets []sheet
	// cut counts the cells that were over sheetCellChars.
	cut int
}

// sheet writes one sheet: its heading, the table of its header and its first
// rows, and the count of the rows left out.
func (w *xlsxWriter) sheet(ctx context.Context, zr *zip.Reader, name, target string) error {
	data, err := part(zr, target)
	if err != nil {
		return err
	}
	root, err := parseXML(ctx, data)
	if err != nil {
		return err
	}
	// rows holds the header and the first rows kept; count is every row that holds a value.
	rows := make([][]string, 0, sheetRowsKept+1)
	count := 0
	for _, row := range root.find("sheetData").all("row") {
		cells := w.row(row)
		if len(cells) == 0 {
			continue
		}
		count++
		if len(rows) <= sheetRowsKept {
			rows = append(rows, cells)
		}
	}
	w.sheets = append(w.sheets, sheet{Name: name, Rows: count})
	fmt.Fprintf(&w.sb, "# %s\n\n", escapeText(name))
	if count == 0 {
		return nil
	}
	w.sb.WriteString(mdTable(rows) + "\n\n")
	if more := count - sheetRowsKept - 1; more > 0 {
		fmt.Fprintf(&w.sb, "%d more rows\n\n", more)
	}
	return nil
}

// row is a sheet's row by the cells that hold a value: from the first column to
// the last with one, in the sheet's order; nil when no cell holds a value.
func (w *xlsxWriter) row(row *xnode) []string {
	cells := map[int]string{}
	last := 0
	for pos, c := range row.all("c") {
		if i := column(c.attr("r")); i > 0 {
			pos = i - 1
		}
		if value := w.clip(w.value(c)); value != "" {
			cells[pos] = value
			last = max(last, pos)
		}
	}
	if len(cells) == 0 {
		return nil
	}
	out := make([]string, last+1)
	for i, v := range cells {
		out[i] = v
	}
	return out
}

// column is the number of a cell's column by its reference — A1 is 1, AA27 is
// 27 — and 0 when the reference names none.
func column(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = min(n*26+int(r-'A')+1, 16384)
	}
	return n
}

// value is a cell's value as it is stored: a shared string by what it says, an
// inline string, the text of a formula's result, of a number, of a boolean — 1
// or 0 — and of an error; "" for a cell that holds none.
func (w *xlsxWriter) value(c *xnode) string {
	switch c.attr("t") {
	case "s":
		i, err := strconv.Atoi(c.child("v").text.String())
		if err != nil || i < 0 || i >= len(w.shared) {
			return ""
		}
		return w.shared[i]
	case "inlineStr":
		return c.child("is").words()
	}
	return c.child("v").text.String()
}

// clip is a value as a table's cell, cut at sheetCellChars — a character is never cut.
func (w *xlsxWriter) clip(value string) string {
	value = cell(value)
	if utf8.RuneCountInString(value) <= sheetCellChars {
		return value
	}
	w.cut++
	return string([]rune(value)[:sheetCellChars])
}
