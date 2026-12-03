---
type: Skill
name: deploy
description: Roll a release of the Harbor stack out, canary first. Use when a release has to go out, or when a rollout has to be undone.
license: Apache-2.0
compatibility: Requires harbor-cli and access to the fleet.
metadata:
  author: harbor-ops
  version: "1.0"
allowed-tools: Bash(harbor:*) Read
---

# Deploy a release

1. Tag the commit and push the tag.
2. Run `scripts/rollout.sh <version>`: it canaries one host and waits for
   the lighthouse to report it healthy.
3. Read [the rollback guide](references/rollback.md) before you touch a
   canary that went wrong.

A canary that stays unhealthy for ten minutes is rolled back, not watched.
