# 007. License: why Apache-2.0 stays (2026-12-02)

## Context

capsa was published under Apache-2.0. The owner then asked the question a
public project should ask once, early, while the copyright is one person's:
which license is best for this? The candidates were the five a self-hosted
developer tool is released under: MIT, Apache-2.0, BSD-2-Clause and
BSD-3-Clause, MPL-2.0 and AGPL-3.0. The question was taken against what capsa
is — an encrypted memory that agents talk to over MCP, run by a developer on
their own machine or by a team on their own PostgreSQL — and not against a
general preference.

## Decision

Apache-2.0 stays.

The patent grant is why. capsa's selling point is a security property:
content sealed with AES-256-GCM, bound to its row and column, a database dump
that is not a knowledge leak. A security product is exactly the kind of
software that attracts patent claims, and exactly the kind whose adopters
ask first "what happens to us if someone sues". Apache-2.0 §3 grants every
user an express, irrevocable, royalty-free patent license for the claims the
contributions necessarily infringe, and §3's second half terminates it for
anyone who sues the project or its users for patent infringement — the
retaliation clause that makes a patent pool think twice. MIT and the BSD
licenses grant no express patent rights at all; a user relies on an implied
license, which holds in the United States by case law and nowhere by text.

The alternatives, and why they lost:

- **MIT, BSD-2-Clause, BSD-3-Clause.** As permissive as Apache-2.0 in
  practice, shorter, and with no patent grant and no retaliation clause. For
  a library of pure functions that is a fine trade. For a security tool it is
  the one thing that matters left out.
- **MPL-2.0.** Has the patent grant and the retaliation clause, and adds
  file-level copyleft: a modified file must stay under the MPL. For a server
  application nobody modifies file-by-file, the copyleft protects nothing
  that matters and costs the one thing a small project cannot buy — the
  familiarity of a reviewer who has seen the license before.
- **AGPL-3.0.** The strongest for a commercial dual-licensing play: §13 makes
  anyone offering capsa as a network service release their modifications,
  which is what a vendor selling a hosted version would buy a commercial
  license to avoid. It is also on the prohibited list of most large
  engineering organisations, it makes an agent that embeds capsa a legal
  question, and it contradicts the product: a self-hosted tool that trusts
  the operator to hold the keys does not need to defend its source from them.
  basic-memory is released under it and is the exception among capsa's peers,
  not the rule.

What an enterprise legal review does with each: MIT and BSD are approved in
minutes; Apache-2.0 is on every approved list and asks for three things — a
copy of the license with the work, a note on modified files, and the NOTICE
file when there is one (capsa has none) — and one thing more, that no
trademark is granted (§6), which is a feature for the owner: a fork cannot
call itself capsa. MPL-2.0 passes with a question about the copyleft. AGPL-3.0
is often refused outright.

The Go ecosystem norm is permissive, and Apache-2.0 is the permissive license
of infrastructure written in Go: Kubernetes, gRPC, Prometheus, etcd, Moby.
capsa's direct peers chose it too: mem0, letta and zep/graphiti are
Apache-2.0.

Compatibility with every dependency is a condition, not a tie-breaker: all
eighteen modules linked into the binary are MIT (ten), Apache-2.0 (cobra,
google/jsonschema-go, santhosh-tekuri/jsonschema) or BSD-3-Clause (uuid,
pflag, uritemplate, x/sync, x/text). A permissive dependency can be combined
into a work under any of the five candidates, so the choice was free.

Selling a commercial edition later: Apache-2.0 permits it. The owner may
build features on code that is not published, and may offer the owner's own
code under other terms to those who ask. A contribution arrives under
Apache-2.0 (§5) with its author's copyright, so the right to offer it under
other terms is the author's to give: a dual-license business on contributed
code needs each contributor's permission, and on the owner's code needs none.
What no permissive license permits is stopping anyone else from offering the
published code as a service; that is the price of the adoption the peers
measured.

## Consequence

The license is a promise the owner can keep alone: no contributor agreement
to administer, no clause to defend, and a patent grant that means what it
says. A fork has to keep the LICENSE and the notice, mark its changes, and
find another name. A commercial edition stays possible, on new code.

If a hosted service by the owner ever becomes the business, the question
returns: AGPL-3.0 with a commercial exception is the model for that, and
relicensing then needs the consent of every copyright holder — which is one
person today, and one more for every outside contribution accepted under the
current terms. That is the cost of waiting, and it is accepted knowingly.

## Evidence

Verified on 2026-12-02, against the repository and the published sources:

- `LICENSE` is the canonical text of Apache-2.0 (apache.org,
  `LICENSE-2.0.txt`, 201 lines): the terms and conditions byte-identical;
  the two differences are the absent leading blank line and the appendix's
  boilerplate filled in as "Copyright 2026 Aleksei Svetlov", as the appendix
  instructs.
- The GoReleaser archives carry it: `.goreleaser.yml`, `archives.files` lists
  `LICENSE` and `README.md`.
- The image on GHCR carries the Open Containers labels, `licenses` included:
  `release.yml` builds it through docker/metadata-action, which emits
  `org.opencontainers.image.{title,description,source,url,version,revision,
  created,licenses}`. The Dockerfile declares the same five static labels
  itself, so a plain `docker build` (README, `make image`) describes the
  image too; the workflow's labels win where both set a key (checked on
  Docker 29.1.1: a `--label` overrides the Dockerfile's value).
- README "License", CONTRIBUTING.md "License", the LICENSE references in the
  headers of `.goreleaser.yml` and `Dockerfile`.
- The licenses of the linked modules: `go version -m` on the binary lists
  the eighteen; each `LICENSE` file was read in the module cache.
- The peers' licenses: the `LICENSE` file at the main branch of mem0
  (mem0ai/mem0), letta (letta-ai/letta), graphiti (getzep/graphiti) — all
  Apache-2.0 — and basic-memory (basicmachines-co/basic-memory), AGPL-3.0.
