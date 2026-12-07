import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { configuredBundle, reminder } from "./episode/reminder.mjs";
import modern, { legacy } from "./episode/opencode.mjs";

test("disabled clients register no prompts and unsafe bundle names are rejected", async () => {
  delete process.env.CAPSA_EPISODE_BUNDLE;
  assert.deepEqual(await legacy({}), {});
  await modern.setup({});
  for (const bundle of ["", "a\nb", "project\n", "a".repeat(101)]) {
    assert.equal(configuredBundle({ CAPSA_EPISODE_BUNDLE: bundle }), undefined);
  }
});

test("one delivery across concurrent compactions and client restarts", async () => {
  const state = await mkdtemp(join(tmpdir(), "capsa-hooks-"));
  try {
    const calls = await Promise.all(Array.from({ length: 5 }, () => reminder("test", "s", "demo", state)));
    assert.equal(calls.filter(Boolean).length, 1);
    assert.match(calls.find(Boolean), /memory_remember.*"demo"/);
    assert.equal(await reminder("test", "s", "demo", state), undefined);
    assert.ok(await reminder("test", "s2", "demo", state));
  } finally {
    await rm(state, { recursive: true, force: true });
  }
});
