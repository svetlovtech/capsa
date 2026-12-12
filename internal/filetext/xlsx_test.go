package filetext

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// xlsxMediaType is the media type of a workbook.
const xlsxMediaType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// A workbook is read sheet by sheet: each under its heading, a table of its
// header and its first rows, a cell's value as it is stored, the rows and the
// characters left out said by a count.
func TestXLSXReadsAWorkbook(t *testing.T) {
	res := fixture(t, "book.xlsx", xlsxMediaType)
	assert.Equal(t, "xlsx", res.Reader)
	assert.Equal(t, "zip", res.Facts.Format)
	assert.False(t, res.NoText)
	assert.Equal(t, []Sheet{{Name: "Prices", Rows: 3}, {Name: "Empty", Rows: 0}, {Name: "Long", Rows: 53}}, res.Facts.Sheets)
	assert.Equal(t, []string{"1 cell(s) are cut at 200 characters"}, res.Warnings)
	assert.Contains(t, res.Text, "# Prices\n\n| name | count |\n| --- | --- |\n| a\\|b c | 2 | 1 | #DIV/0! | 5 | result |\n|  |  | "+strings.Repeat("x", 200)+" |\n")
	assert.Contains(t, res.Text, "\n# Empty\n\n# Long\n\n| h |\n| --- |\n")
	assert.True(t, strings.HasPrefix(res.Text, "# Prices\n"), "the first sheet comes first")
	assert.True(t, strings.HasSuffix(res.Text, "| 50 |\n\n2 more rows"), "the last rows are said by a count")
	assert.Equal(t, 56, strings.Count(res.Text, "\n| "), "three lines for the first sheet's table and fifty-three for the long one's")
}

// A sheet is named by the part that opens it, and an archive that is neither a
// DOCX nor a workbook is refused by name with both among what is taken.
func TestXLSXIsNamedByItsPart(t *testing.T) {
	assert.Equal(t, "xlsx", sniff("book.bin", "", zipOf(t, "xl/workbook.xml", "<workbook/>")))
	_, err := readRaw(t, zipOf(t, "content.xml", "<x/>"))
	var unsupported *UnsupportedError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, []string{"txt", "html", "docx", "xlsx", "pdf", "image"}, unsupported.Taken)
}
