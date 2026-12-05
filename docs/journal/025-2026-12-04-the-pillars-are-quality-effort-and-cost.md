# 025. The pillars are quality, minimum effort and minimum cost (2026-12-04)

## Context

Until this entry capsa stood on three pillars, and the README said so: search
by meaning and by words, the tools an agent works with (tasks, skills,
consolidation), and "plaintext, and as safe as your PostgreSQL".

On 2026-12-04 the owner asked for a store that carries vectors, a graph and
BM25 together, and a comparison of stores named HelixDB. The case against it
rested on the database's safety, not on its search: a self-hosted server with
no authentication and no TLS, a storage format that moves one way between
point releases, and no built-in backup. The owner did not take the last point
on trust — «Посмотри в инете наверно бэкапы есть» — and it was checked again
the same day in five places: the live roadmap lists "Backups and
point-in-time recovery" under *In progress*; the CLI's latest release, 3.9.0
of 2026-12-02, has 22 commands and none for backup, restore, snapshot or
export; the release notes say "take a backup before you upgrade" three times
and never how; the repository's tree, 3,511 paths, holds no backup code; the
local server's page says the same as the notes. Backups by hand are possible
— a copy of the data directory or S3 versioning — and nothing in the product
does them.

The owner then changed the concept: «Так нет. Меняем концепцию. Что защита на
уровне postgres. Качественный поиск с минимум усилий и минимально возможной
стоимостью».

## Decision

**capsa stands on three pillars: the quality of its search, minimum effort
and minimum cost.** Quality is what an agent finds, measured through the
product on the benchmark corpus ([eval](../eval/agentops_okf.md)). Effort is
what it takes to install, to connect an agent and to use it. Cost is what it
takes to run, in money and in parts.

**"As safe as your PostgreSQL" is not a pillar.** Backups and the database's
own protection are the operator's trade-off: capsa documents what it does
(tokens, scopes, the admin console's login) and what it leaves to the
operator (the database's port, the copies), and promises nothing about a
database's safety.

**Rejected.** Keeping safety as a pillar and choosing the store under it: a
store would then be picked for what it cannot promise, and the owner's
question — the best search for the least — would go unanswered. Calling the
product safe in a weaker form: a claim nobody measures is a claim nobody can
check.

## Consequence

**What it makes easier.** A store is chosen on quality, effort and cost
alone: one image carrying vectors, BM25 and the graph weighs 87.7 MB where
PostgreSQL with two extensions weighs 1.13 GB, and a second store to
synchronise is not a virtue ([journal 026](026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)).

**What it makes harder.** No text can lean on PostgreSQL any more. Every
claim of quality carries a measurement and the report that made it; every
claim of cost carries its price and where the price was read.

**What it commits us to.** The paragraphs that promised the database's safety
— README ("Why capsa", "Security"), SECURITY.md, the landing page, the setup
skill and design.md — are rewritten under these three pillars before a
release that carries this entry. A reader of the 0.2.0 texts is right about
0.2.0 and wrong about what follows.

## Evidence

This entry and [journal 026](026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md),
the first store chosen under the three pillars. The texts that carry the
decision are rewritten with the documentation pass of that release; until its
commit they say what they said.
