# 011. A landing page that demonstrates, with values from a discarded key (2026-12-03)

## Context

The owner asked for two things about the landing page: a layout people
remember, and the product shown rather than told, "with animations and so
on". The page of 2026-12-03 (`site/`, journal 006) was a register that said
the right things and moved nothing. Four agents worked in parallel that day;
this one owned `site/` and this entry. The house rules did not change with
the brief: no content, token or key on the page; every number measured or
gone; the page complete without JavaScript and under reduced motion.

## Decision

**Motion only where it explains a sequence, and never as the default state.**
Five sequences run on the page: a concept's fields seal themselves as the
seam is drawn (the hero), a copied ciphertext is refused by its row binding,
a query walks the retrieval path past an absent LLM, two workers race for
one claim and a lease runs out, and three agents learn of one write from the
feed. Each is a figure whose final frame is in the markup. The script adds a
`motion` class only when the user has not asked for reduced motion, arms a
figure only while it is still below the viewport (an observer with a 30 %
margin), and then moves one attribute, `data-step`; CSS does the rest with
transform and opacity. Two observers, not one: a fast scroll can bring a
figure into both regions in the same frame, and the arming callback ran
after the playing one in the first drive, leaving an empty terminal. Nothing
loops, nothing blinks, every sequence ends within seven seconds and has a
Replay button and the same sequence in words.

**Real values, sealed with a key that no longer exists.** The page shows the
`enc1:38c2a197:…` forms of `concepts/harbor-lighthouse` as PostgreSQL held
them in a scratch run: a database on the test server, `capsa keygen`, the
key in a chmod 600 file, `capsa import --dir testdata/smoke --slug smoke`, a
search, then the key file deleted and the database dropped. The scratch
database was seeded with plaintext, not with the sealed form: the sealing is
the product's. The search answer on the page is trimmed to the fields that
are right on a sealed instance (path, heading, text, score); `title` and
`description` were left out because on main@1d05c58 they come back as
ciphertext (the case of journal 006, still open). The retrieval numbers are
the run's: the cosine order put `deploys` first by 0.003, the key-term boost
moved `harbor-lighthouse` to the top, and the page says so.

**Eighteen tools, ten of them not yet on main.** The orchestrator's count
for the MCP branch in flight: the seven tools of 0.1.0, `memory_edit`,
`memory_changes`, `okf_lint`, four task tools and four skill tools. The
seven were checked against `internal/mcp/schemas.go`; the others against
`docs/tasks-skills.md` and `docs/lint.md`, which are the contract the branch
implements. Two parameter cells (`memory_edit`, `task_update`) say what the
tool takes rather than names nobody could check. The page must not be
published before that branch is on main.

**Rejected.** A headline that seals itself and opens on hover, the cursor as
the key: touch devices have no hover, and the first screen must be readable
to everyone. A reranker toggle on the retrieval figure: the cross-encoder
numbers are not published (design.md, §7), so an "on" state would have had
to invent scores. Plates across the whole width with the index above them:
the sticky rail keeps the four choices in view while a plate scrolls, which
is the layout's one move. Fetching the README's badges: the page makes no
external request, so the badges are text.

## Consequence

The page is a sequence of figures a reader can follow, and a document that
stands without the script. Every animation has a replay and a text version;
every number is from `docs/eval` or from the scratch run recorded in
`site/DESIGN.md`. The sealed values on the page open nothing: the key was
discarded before the page was committed. The ten unverified tool rows are a
debt the merge pays.

## Case

**Six code blocks had no `</pre>`, and became thirteen.** The previous page
closed six commands (the compose commands, two install panels, three client
entries) with `</code></div>`, the button inside the same `.code` div; this
pass copied the pattern into six more before it counted them. The
HTML parser recovered by popping the open `pre` *and* the `.code` div at the
first `</div>`, so the button landed in the parent and every following
`</div>` closed one level too high: the three tab panels of the quick start
ended up as children of the section, and the terminal, a grid item without a
column, rendered 384 px wide in a 768 px column. Nothing in the previous
drive looked at nesting, and the page read fine, so nobody saw it. Fix: the
thirteen `</pre>`, the buttons back inside `.code`, two `</div>` the client
entries lacked; the drive now runs a stack-based nesting check and a check
that the quick start has exactly two children.

## Evidence

- The scratch run: `sealed.json` of the run (not committed; the values are
  in the page), the search's three scores 0.613495, 0.5965346, 0.4657294,
  the cosine order deploys 0.5565, harbor-lighthouse 0.5535, telemetry
  0.4257, the query log's sealed query with the same key id.
- `capsa lint --dir testdata/lint/messy`: `7 files checked: 3 errors, 11
  warnings, 5 info`; `capsa lint --rules`: 46 rules.
- `git show 1d05c58:site/index.html | grep -c '</code></div>'`: 6; the
  first draft of this page: 13.
- The drive and its checks: `site/DESIGN.md`, "The method".
