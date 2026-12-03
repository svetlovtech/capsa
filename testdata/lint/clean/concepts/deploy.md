---
type: Convention
title: Deploy
description: "The rollout convention of the Harbor stack: canary first, then the fleet."
tags: [harbor, rollout]
generated: { by: process:fixture, at: "2026-11-01T10:00:00Z" }
verified: { by: "human:alice", at: "2026-11-02T10:00:00Z" }
---

# Deploy

Every Harbor component ships as a canary first. A deploy is promoted to the
whole fleet when the canary's error budget survives an hour; otherwise the
[rollback](rollback.md) runs.
