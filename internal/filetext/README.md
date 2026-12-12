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
| `red-3x2.png` | A plain colour, 3 × 2 pixels | ImageMagick's `convert`, from a colour | Apache-2.0 |
| `blue-4x2.jpg` | A plain colour, 4 × 2 pixels | ImageMagick's `convert`, from a colour | Apache-2.0 |
| `yellow-2x5.gif` | A plain colour, 2 × 5 pixels | ImageMagick's `convert`, from a colour | Apache-2.0 |
| `green-6x3.webp` | A plain colour, 6 × 3 pixels, lossless | `cwebp`, from a plain colour | Apache-2.0 |

A public document is added to the table the day it is added to the directory,
with its licence and where it was read.
