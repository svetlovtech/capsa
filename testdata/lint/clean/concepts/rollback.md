---
type: Playbook
title: Rollback
description: How a deploy of the Harbor stack is undone.
tags: [harbor, rollout]
generated: { by: process:fixture, at: "2026-11-01T10:00:00Z" }
sources:
  - id: registry
    resource: https://registry.example.com/harbor
    title: The Harbor registry
---

# Rollback

A rollback is a deploy of the previous build.[^registry]

[^registry]: The Harbor registry
