import { createHash } from "node:crypto";
import { mkdir, open } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";

export function configuredBundle(env = process.env) {
  const bundle = env.CAPSA_EPISODE_BUNDLE;
  return typeof bundle === "string" && bundle.length <= 100 && bundle.length > 0 &&
    !/[^a-z0-9_-]/.test(bundle) ? bundle : undefined;
}

export async function reminder(client, session, bundle, state = process.env.XDG_STATE_HOME ||
  join(homedir(), ".local", "state")) {
  if (!bundle || typeof session !== "string" || !session.length) return;
  const directory = join(state, "capsa", "episode-hooks", client);
  await mkdir(directory, { recursive: true, mode: 0o700 });
  const key = createHash("sha256").update(session).digest("hex");
  try {
    const mark = await open(join(directory, key), "wx", 0o600);
    await mark.close();
  } catch (err) {
    if (err.code === "EEXIST") return;
    throw err;
  }
  return `Did this session leave a project decision, lesson, or unfinished task worth remembering? If so, call the connected capsa server's memory_remember once with bundle "${bundle}" and a short note in your own words. Omit transcripts, secrets, keys and personal data. If nothing qualifies or the tool is unavailable, skip it.`;
}
