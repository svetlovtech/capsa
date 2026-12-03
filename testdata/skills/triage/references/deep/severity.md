# How severity is decided

Severity is the blast radius, not the number of red things.

1. **Page** — a user cannot do what they came to do: the registry answers
   errors, the beacon is dark for the whole fleet.
2. **Ticket** — one host, one shard, one tenant: degraded, not down.
3. **Note** — it will fix itself or it happened twice in a week.

An alert with no user behind it is a note, however red it is.
