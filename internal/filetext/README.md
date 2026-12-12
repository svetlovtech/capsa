# `internal/filetext`: its fixtures, their licences and the PDF's reader

The package reads a document's text without a model; its tests read the files
under `testdata/`. The first table says where each comes from and under what
licence it stands here; the last section says why a PDF is read by a command.

| File | What it is | Where it comes from | Licence |
| --- | --- | --- | --- |
| `note.txt` | Two lines of plain text, CRLF and Cyrillic | Written for the package | Apache-2.0, as the repository's [`LICENSE`](../../LICENSE) |
| `notes.md` | A Markdown note: a heading, emphasis, a link, a list | Written for the package | Apache-2.0 |
| `empty.txt`, `blank.txt` | No character, and whitespace alone | Written for the package | Apache-2.0 |
| `page.html` | A page of a few elements | Written for the package | Apache-2.0 |
| `document.md`, `document.docx` | A document of five headings, emphasis, a link, two lists, a quote, a table and a code block; the DOCX is pandoc 3.1.11.1's writer's, run as `pandoc testdata/document.md -o testdata/document.docx` | Written for the package | Apache-2.0 |
| `book.xlsx` | A workbook of three sheets — one of three rows with a shared string, an inline string, a number, a boolean, an error, a formula's result and a cell of 250 characters; one empty; one of 53 rows — its XML written for the package and zipped | Written for the package | Apache-2.0 |
| `hello.pdf`, `blank.pdf` | A page of one line of text, «Hello, PDF»; and a page of none — a scan to a reader of text. The PDF's bytes written for the package | Written for the package | Apache-2.0 |
| `red-3x2.png` | A plain colour, 3 × 2 pixels | ImageMagick's `convert`, from a colour | Apache-2.0 |
| `blue-4x2.jpg` | A plain colour, 4 × 2 pixels | ImageMagick's `convert`, from a colour | Apache-2.0 |
| `yellow-2x5.gif` | A plain colour, 2 × 5 pixels | ImageMagick's `convert`, from a colour | Apache-2.0 |
| `green-6x3.webp` | A plain colour, 6 × 3 pixels, lossless | `cwebp`, from a plain colour | Apache-2.0 |
| `dom-spec.html.gz` | The DOM Standard, one real page of 94 headings — 2,689,339 bytes, packed in gzip with no name and no timestamp, so the file is the page byte for byte | <https://dom.spec.whatwg.org/>, read on 2026-12-12 | CC BY 4.0: «Copyright © WHATWG (Apple, Google, Mozilla, Microsoft). This work is licensed under a Creative Commons Attribution 4.0 International License» (<https://creativecommons.org/licenses/by/4.0/>); the code in it is BSD-3-Clause. Reproduced as it stands, changed nowhere; the test reads it packed and never rewrites it |

A public document is added to the table the day it is added to the directory,
with its licence and where it was read. A large one is packed in gzip as it was
read, so the copy is byte for byte the document.

## Why a PDF is read by a command

A PDF's text is read by the command the administrator names — `pdftotext` when
it is on the path — and not in pure Go. The two pure-Go readers were measured
against it on 2026-12-12: two RFCs with a text layer (RFC 9110, 194 pages, and
RFC 9113, 78 pages), a scan of five pages made of the first's pages, Go 1.27.5
without CGO, `pdftotext` 25.03.0, one loaded host. A figure of the time is the
range of three samples for `pdftotext` and of five for a reader.

| | `pdftotext -layout` | `rsc.io/pdf` v0.1.1 | `github.com/ledongthuc/pdf` |
| --- | --- | --- | --- |
| The characters that are not whitespace | 388,752 and 151,671 | 389,887 and 151,861 | 386,227 and 150,514 |
| The title whole, «HTTP Semantics» and «HTTP/2» | 194 and 244 times | 0 and 0 | 194 and 246 |
| The body's headings as a line of their own, in order, of 300 and of 95 | 300 and 94 | 0 and 0 | 1 and 0 |
| The time of the two RFCs | 4,345–4,511 and 1,752–1,862 ms | 1,878–3,104 and 506–664 ms | 1,177–1,992 and 241–344 ms |
| The binary's growth | — | 897,654 bytes | 1,163,845 bytes |
| The scan of five pages | no text, 17–62 ms | a panic | no text, 5–10 ms |

`rsc.io/pdf` answers a glyph a piece and no text of its own: the words run
together and the title is never whole. Joined into lines by code written for the
measurement — a space where the gap between two pieces is a fifth of the font's
size — it keeps the title (194 and 244 times) and 216 of 300 headings and 80 of
95 as lines in order. `github.com/ledongthuc/pdf` answers the words — every
heading's in order, 99.3 % and 99.2 % of
the characters that are not whitespace, 86.5 % and 88.0 % of `pdftotext
-layout`'s with its spaces — but a heading follows the paragraph before it on
the same line, a ligature stays one character (2,235 of «ﬁ» and «ﬂ» in the 194
pages) and a no-break space stays. It is faster and needs no other binary; it
is not in `go.mod`. A reader in pure Go takes the command's place when one is
measured that holds: 90 % of the characters on both RFCs, the title and the
headings in order as lines, under 3 MB, no CGO.
