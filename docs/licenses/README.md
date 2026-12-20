# Licence texts that travel with the tree

capsa is Apache-2.0 ([`LICENSE`](../../LICENSE)).
This directory holds the texts of the other licences under which parts of the
tree are distributed, so that a copy of the repository is a copy of every
licence it needs.

## Fonts: Source Serif 4 and Source Sans 3

The landing page under `site/` self-hosts two families of Adobe as `.woff2`:
`site/fonts/SourceSerif4-latin.woff2` and
`site/fonts/SourceSans3-latin-cyrillic.woff2`. Both are licensed under the SIL
Open Font License 1.1, which asks (condition 2) that every copy carries the
copyright notice and the licence. They do: next to the fonts
(`site/fonts/OFL.txt`, one file carrying both families' copyright lines and the
licence text, which the Pages workflow publishes with them) and here, as the
repository's record.

| File | What | Source, read on 2026-12-03 |
| --- | --- | --- |
| [`OFL-1.1.txt`](OFL-1.1.txt) | The official SIL Open Font License 1.1, with SIL's example header | <https://openfontlicense.org/documents/OFL.txt> (4,599 bytes) |
| [`OFL-SourceSerif4.txt`](OFL-SourceSerif4.txt) | Adobe's upstream `LICENSE.md` for Source Serif 4 — the repository's record of the licence the family ships under | <https://github.com/adobe-fonts/source-serif>, `release` branch, `LICENSE.md` |
| [`OFL-SourceSans3.txt`](OFL-SourceSans3.txt) | The same for Source Sans 3 (CRLF line endings) | <https://github.com/adobe-fonts/source-sans>, `release` branch, `LICENSE.md` |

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

## The database image's NOTICE

`Dockerfile.db` builds an image of PostgreSQL with pgvector and pg_textsearch,
all three under the PostgreSQL Licence, which asks that the copyright notice
travel with a copy. [`CAPSA-DB-NOTICE.txt`](CAPSA-DB-NOTICE.txt) holds the
three copyright lines and the licence's text, and the image carries it at
`/usr/share/doc/capsa-db/NOTICE`. The texts were read on 2026-12-10:
postgres.org/about/licence, pgvector's `LICENSE` at v0.8.7, and pg_textsearch's
copyright file in Debian (Tiger Data, 2025-2026; its upstream `LICENSE` at
v1.6.1 carries no copyright line). [postgresql.md](../postgresql.md) §1 names
the image and its versions.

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

What it finds today, on this tree (2026-12-20, 36 modules):

| Bundled | Module | Version | Licence | NOTICE |
| --- | --- | --- | --- | --- |
| direct | `github.com/aws/aws-sdk-go-v2` (the AWS SDK's core) | v1.51.1 | Apache-2.0 | one (reproduced) |
| direct | `github.com/aws/aws-sdk-go-v2/service/s3` (the file store of a bucket) | v1.119.2 | Apache-2.0 | none |
| direct | `github.com/aws/smithy-go` | v1.31.2 | Apache-2.0 | one (reproduced) |
| direct | `github.com/fsnotify/fsnotify` | v1.10.1 | BSD-3-Clause | none |
| direct | `github.com/google/jsonschema-go` | v0.4.3 | MIT | none |
| direct | `github.com/jackc/pgx/v5` (the PostgreSQL driver) | v5.13.0 | MIT | none |
| direct | `github.com/joho/godotenv` | v1.5.1 | MIT | none |
| direct | `github.com/modelcontextprotocol/go-sdk` (the MCP SDK) | v1.9.0 | Apache-2.0 and MIT | none |
| direct | `github.com/pgvector/pgvector-go` (the vector type) | v0.4.1 | MIT | none |
| direct | `github.com/spf13/cobra` | v1.10.2 | Apache-2.0 | none |
| direct, tests only | `github.com/stretchr/testify` | v1.12.1 | MIT | — |
| direct | `go.yaml.in/yaml/v3` | v3.0.6 | Apache-2.0 and MIT, by file | one (reproduced) |
| direct | `golang.org/x/image` | v0.48.0 | BSD-3-Clause | none |
| direct | `golang.org/x/net` | v0.65.0 | BSD-3-Clause | none |
| direct | `golang.org/x/term` | v0.49.0 | BSD-3-Clause | none |
| indirect | `github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream` | v1.8.1 | Apache-2.0 | none |
| indirect | `github.com/aws/aws-sdk-go-v2/internal/configsources` | v1.5.19 | Apache-2.0 | none |
| indirect | `github.com/aws/aws-sdk-go-v2/internal/endpoints/v2` | v2.8.19 | Apache-2.0 | none |
| indirect | `github.com/aws/aws-sdk-go-v2/internal/v4a` | v1.5.19 | Apache-2.0 | none |
| indirect | `github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding` | v1.13.31 | Apache-2.0 | none |
| indirect | `github.com/aws/aws-sdk-go-v2/service/internal/checksum` | v1.11.20 | Apache-2.0 | none |
| indirect | `github.com/aws/aws-sdk-go-v2/service/internal/presigned-url` | v1.14.19 | Apache-2.0 | none |
| indirect | `github.com/aws/aws-sdk-go-v2/service/internal/s3shared` | v1.21.1 | Apache-2.0 | none |
| indirect | `github.com/inconshreveable/mousetrap` | v1.1.0 | Apache-2.0 | none |
| indirect | `github.com/jackc/pgpassfile` | v1.0.0 | MIT | none |
| indirect | `github.com/jackc/pgservicefile` | v0.0.0-20240606120523-5a60cdf6a761 | MIT | none |
| indirect | `github.com/jackc/puddle/v2` | v2.2.3 | MIT | none |
| indirect | `github.com/segmentio/asm` | v1.1.3 | MIT | none |
| indirect | `github.com/segmentio/encoding` | v0.5.4 | MIT | none |
| indirect | `github.com/spf13/pflag` | v1.0.9 | BSD-3-Clause | none |
| indirect | `github.com/yosida95/uritemplate/v3` | v3.0.2 | BSD-3-Clause | none |
| indirect | `golang.org/x/oauth2` | v0.36.0 | BSD-3-Clause | none |
| indirect | `golang.org/x/sync` | v0.25.0 | BSD-3-Clause | none |
| indirect | `golang.org/x/sys` | v0.51.0 | BSD-3-Clause | none |
| indirect | `golang.org/x/text` | v0.45.0 | BSD-3-Clause | none |
| indirect | `golang.org/x/time` | v0.15.0 | BSD-3-Clause | none |

The PostgreSQL driver serves the store on PostgreSQL:
`github.com/jackc/pgx/v5` v5.13.0, MIT (`Copyright (c) 2013-2021 Jack
Christensen`, the module's `LICENSE`; no `NOTICE`), read on 2026-12-10; its
indirect modules `pgpassfile`, `pgservicefile` and `puddle` ride with it, MIT.

Three NOTICE files travel with the tree, each reproduced under `notices/`
and, in a release, twice: the file itself in every archive, and inside
`THIRD-PARTY.md` in the archives, the Linux packages and the image.

- `go.yaml.in/yaml/v3`'s `NOTICE`. That module is not a dual licence: its
  `LICENSE` splits by file — the files ported from libyaml are under MIT
  (Copyright © 2006–2011 Kirill Simonov), the rest under Apache-2.0
  (Copyright © 2011–2019 Canonical Ltd) — and it ships a `NOTICE` with the
  Canonical line. capsa distributes the whole package, so both apply. Reproduced
  at [`notices/go.yaml.in/yaml/v3/NOTICE`](notices/go.yaml.in/yaml/v3/NOTICE).
- The AWS SDK for Go v2's — the file store of a bucket
  ([files.md](../files.md) §2): the core module's `NOTICE.txt`, with Amazon's
  line and Stripe's, at
  [`notices/github.com/aws/aws-sdk-go-v2/NOTICE.txt`](notices/github.com/aws/aws-sdk-go-v2/NOTICE.txt),
  and `smithy-go`'s `NOTICE`, with Amazon's line, at
  [`notices/github.com/aws/smithy-go/NOTICE`](notices/github.com/aws/smithy-go/NOTICE).
  capsa requires the SDK's `service/s3` module, and the core and `smithy-go`
  with it; eight modules more ride with them. Every one is Apache-2.0, read on
  its own licence file on 2026-12-20; the script knows the licence by the words
  of the Apache License, Version 2.0, which each file carries, so no signature
  was added for them.

`THIRD-PARTY.md` is not committed. GoReleaser's `before` hook and the image
job of `release.yml` generate it (`scripts/thirdparty.sh --notices`) for the
tree they build: for every bundled module, its copyright statements, its
licence file in full unless the licence is only Apache-2.0 (capsa's own
`LICENSE` is in the same archive), and every NOTICE file in full — which is
what the MIT and BSD terms ask of a binary distribution.
