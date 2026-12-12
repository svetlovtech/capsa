---
type: Playbook
title: Telemetry pipeline
description: "How metrics flow from the Harbor agents through the collector into the warehouse."
status: draft
tags:
  - harbor
  - telemetry
generated:
  by: process:smoke-fixture
  at: 2026-11-01T10:00:00Z
sources:
  - resource: /concepts/harbor-lighthouse
    id: harbor-lighthouse
    title: Harbor Lighthouse
---

# Telemetry pipeline

Metrics travel from the agents to the collector over UDP, are batched there
for ten seconds, and land in the warehouse through the bulk loader. The
collector reads the fleet registry from the
[lighthouse](harbor-lighthouse.md) to tag every sample with its region.

## Batching window

Ten seconds, or four thousand samples, whichever comes first. A batch that
is cut by the window boundary is flushed as is.
