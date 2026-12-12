# The fixtures of `internal/filetext` and their licences

The package reads a document's text without a model; its tests read the files
under `testdata/`. This table says where each comes from and under what licence
it stands here.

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
