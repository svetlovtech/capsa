# Licence texts that travel with the tree

capsa is Apache-2.0 ([`LICENSE`](../../LICENSE), the [journal's entry 007](../journal/007-2026-12-02-license-apache-2.0.md)).
This directory holds the texts of the other licences under which parts of the
tree are distributed, so that a copy of the repository is a copy of every
licence it needs.

## Fonts: Source Serif 4 and Source Sans 3

The landing page under `site/` self-hosts two families of Adobe as `.woff2`:
`site/fonts/SourceSerif4-latin.woff2` and
`site/fonts/SourceSans3-latin-cyrillic.woff2`. Both are licensed under the SIL
Open Font License 1.1, which asks (condition 2) that every copy carries the
copyright notice and the licence. They do, twice: next to the fonts
(`site/fonts/OFL-SourceSerif4.txt`, `site/fonts/OFL-SourceSans3.txt`, which the
Pages workflow publishes with them) and here, as the repository's record.

| File | What | Source, read on 2026-12-03 |
| --- | --- | --- |
| [`OFL-1.1.txt`](OFL-1.1.txt) | The official SIL Open Font License 1.1, with SIL's example header | <https://openfontlicense.org/documents/OFL.txt> (4,599 bytes) |
| [`OFL-SourceSerif4.txt`](OFL-SourceSerif4.txt) | The notice and licence that travel with `SourceSerif4-latin.woff2`; a byte-for-byte copy of `site/fonts/OFL-SourceSerif4.txt` | <https://github.com/adobe-fonts/source-serif>, `release` branch, `LICENSE.md` |
| [`OFL-SourceSans3.txt`](OFL-SourceSans3.txt) | The same for `SourceSans3-latin-cyrillic.woff2`; a byte-for-byte copy (CRLF line endings) of `site/fonts/OFL-SourceSans3.txt` | <https://github.com/adobe-fonts/source-sans>, `release` branch, `LICENSE.md` |

What the verification on 2026-12-03 found:

- The licence **body** of both files is the official text: the serif file
  equals the body of the upstream `LICENSE.md` byte for byte; the sans file
  carries the same words with CRLF line endings.
- The **copyright line** of each file is the one embedded in the font binary,
  as Google Fonts distributes it — "Copyright 2014 The Source Serif 4 Project
  Authors (https://github.com/adobe-fonts/source-serif)" and "Copyright
  2010-2020 Adobe (http://www.adobe.com/), with Reserved Font Name 'Source'."
  The upstream repositories' `LICENSE.md` files open with Adobe's own line,
  "Copyright 2014 - 2023 Adobe (http://www.adobe.com/), with Reserved Font
  Name 'Source'. All Rights Reserved. Source is a trademark of Adobe in the
  United States and/or other countries." for the serif and the same with
  2010-2024 for the sans. Both are Adobe's statements for the same fonts.
- Both licences carry the **Reserved Font Name 'Source'**. The `.woff2` files
  are subsets (Latin; Latin and Cyrillic), which the OFL FAQ calls a
  modification (2.6: subsetting "is considered modification … permitted by the
  OFL but would not normally allow the use of RFNs"); a WOFF2 that only
  compresses unchanged data is not one (2.2). The family names in the files
  and in `site/style.css` still carry "Source". This is a question for the
  owner of `site/`, recorded here so it is not lost: either rename the families
  (CSS and the name table, with the copyright and licence metadata kept), ship
  unmodified conversions, or obtain Adobe's permission.

## The dependencies in the binaries

[`scripts/thirdparty.sh`](../../scripts/thirdparty.sh) lists every module the
binary bundles — the direct requirements of `go.mod` and the modules that
provide a package to the build of any of the six release targets — with the
licence read from the file at each module's root, and every `NOTICE` file found
under a module. It exits non-zero on a licence it does not recognise and on a
`NOTICE` file that is not reproduced byte for byte under
[`notices/`](notices/); CI runs it on every push and pull request (the
`thirdparty` job of `.github/workflows/ci.yml`). Apache-2.0 §4(d) asks that a
`NOTICE` file be reproduced with a derivative work when there is one; the
script is how the repository knows when there is.

What it found on 2026-12-03, on the tree of `main` after the MCP server moved
to the official SDK (22 modules):

| Bundled | Modules | Licences | NOTICE |
| --- | --- | --- | --- |
| direct | `github.com/golang-migrate/migrate/v4`, `github.com/jackc/pgx/v5`, `github.com/joho/godotenv` | MIT | none |
| direct | `github.com/spf13/cobra` | Apache-2.0 | none |
| direct | `github.com/modelcontextprotocol/go-sdk` (the MCP SDK) | Apache-2.0 and MIT | none |
| direct | `go.yaml.in/yaml/v3` | MIT and Apache-2.0, by file | one |
| direct, tests only | `github.com/stretchr/testify` | MIT | — |
| direct, not yet linked | `github.com/helixdb/helix-db/sdks/go` (the HelixDB client) | Apache-2.0 | none |
| indirect | 15 modules (`golang.org/x/sync`, `golang.org/x/text`, `golang.org/x/oauth2`, `github.com/spf13/pflag`, `github.com/google/jsonschema-go`, `github.com/segmentio/encoding`, …) | MIT, BSD-3-Clause, Apache-2.0 | none |

The HelixDB client came with `internal/helixdb` on 2026-12-04 ([journal 026](../journal/026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)),
v0.5.0, zero dependencies of its own. The table above is what the script
found on 2026-12-03, the day before the port. Read again on 2026-12-05, on
the tree of `feat/helix-wiring` with the store on the graph, it lists
**16 modules**: the client linked (Apache-2.0, no NOTICE), the database
driver and the migration tool of the store before it gone with their
indirect modules, every licence known and the one NOTICE reproduced.

The one NOTICE file is `go.yaml.in/yaml/v3`'s. That module is not a dual
licence: its `LICENSE` splits by file — the files ported from libyaml are under
MIT (Copyright © 2006–2011 Kirill Simonov), the rest under Apache-2.0
(Copyright © 2011–2019 Canonical Ltd) — and it ships a `NOTICE` with the
Canonical line. capsa distributes the whole package, so both apply. The NOTICE
is reproduced at [`notices/go.yaml.in/yaml/v3/NOTICE`](notices/go.yaml.in/yaml/v3/NOTICE),
and a release carries it twice: the file itself in every archive, and inside
`THIRD-PARTY.md` in the archives, the Linux packages and the image.

`THIRD-PARTY.md` is not committed. GoReleaser's `before` hook and the image
job of `release.yml` generate it (`scripts/thirdparty.sh --notices`) for the
tree they build: for every bundled module, its copyright statements, its
licence file in full unless the licence is only Apache-2.0 (capsa's own
`LICENSE` is in the same archive), and every NOTICE file in full — which is
what the MIT and BSD terms ask of a binary distribution.
