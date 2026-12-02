---
type: Convention
title: Deploys
description: "The rollout convention of the Harbor stack: canary first, then the fleet."
status: stable
tags:
  - harbor
  - rollout
generated:
  by: process:smoke-fixture
  at: 2026-11-01T10:00:00Z
---

# Deploys

Every Harbor component ships as a canary first. A deploy is promoted to the
whole fleet when the canary's error budget survives an hour.

## Rollback

A rollback is a deploy of the previous build; the registry keeps the last
five builds. See [the lighthouse](harbor-lighthouse.md) for how instances
pick up a new build.
