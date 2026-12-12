---
type: Service
title: Harbor Lighthouse
description: "The beacon service of the Harbor stack that keeps the registry of every deployed instance."
status: stable
tags:
  - harbor
  - beacon
generated:
  by: process:smoke-fixture
  at: 2026-11-01T10:00:00Z
verified:
  - by: human:alice
    at: 2026-11-02T10:00:00Z
---

# Harbor Lighthouse

The lighthouse is the beacon service of the Harbor monitoring stack. Every
deployed instance registers with the lighthouse once a minute, and the
lighthouse keeps the fleet registry that the
[telemetry pipeline](telemetry-pipeline.md) reads to enrich its samples.

## Registration

An instance sends a `beacon` request with its name, region and build. The
lighthouse answers with the current fleet snapshot so the instance learns
about its peers.

## Failure modes

When the lighthouse is unreachable, instances keep retrying with a jittered
backoff and the registry goes stale after five minutes.
