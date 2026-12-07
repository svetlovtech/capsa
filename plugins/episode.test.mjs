import { test } from "node:test";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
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

test("Claude and both OpenCode APIs deliver only at compaction", async (t) => {
  const state = await mkdtemp(join(tmpdir(), "capsa-clients-"));
  t.after(() => rm(state, { recursive: true, force: true }));
  const bundle = "project-notes";
  const env = { ...process.env, CAPSA_EPISODE_BUNDLE: bundle, XDG_STATE_HOME: state };
  const script = fileURLToPath(new URL("./episode/claude.mjs", import.meta.url));
  function claude(source, bundleValue = bundle) {
    const child = spawnSync(process.execPath, [script], {
      encoding: "utf8", env: { ...env, CAPSA_EPISODE_BUNDLE: bundleValue },
      input: JSON.stringify({ hook_event_name: "SessionStart", session_id: "s", source }),
    });
    assert.equal(child.status, 0, child.stderr);
    return child.stdout.trim();
  }
  assert.equal(claude("startup"), "");
  assert.equal(claude("compact", ""), "");
  assert.match(JSON.parse(claude("compact")).hookSpecificOutput.additionalContext, /project-notes/);
  assert.equal(claude("compact"), "");

  const previous = [process.env.CAPSA_EPISODE_BUNDLE, process.env.XDG_STATE_HOME];
  Object.assign(process.env, { CAPSA_EPISODE_BUNDLE: bundle, XDG_STATE_HOME: state });
  t.after(() => {
    for (const [i, key] of ["CAPSA_EPISODE_BUNDLE", "XDG_STATE_HOME"].entries()) {
      if (previous[i] === undefined) delete process.env[key];
      else process.env[key] = previous[i];
    }
  });
  const deliveries = [];
  const v1 = await legacy({ client: { session: {
    promptAsync: async (args) => deliveries.push(args.path.id),
  } } });
  for (const type of ["session.idle", "session.compacted", "session.compacted"]) {
    await v1.event({ event: { type, properties: { sessionID: "old" } } });
  }
  await modern.setup({ session: {
    hook: async (event, callback) => {
      assert.equal(event, "compaction");
      await callback({ sessionID: "new" });
      await callback({ sessionID: "new" });
    },
    prompt: async ({ sessionID, text }) => {
      assert.match(text, /memory_remember.*"project-notes"/);
      deliveries.push(sessionID);
    },
  } });
  assert.deepEqual(deliveries, ["old", "new"]);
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
