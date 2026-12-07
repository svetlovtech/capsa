import { mkdir, readFile, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { spawnSync } from "node:child_process";

const version = spawnSync("opencode", ["--version"], {
  encoding: "utf8", shell: process.platform === "win32",
});
const major = /^([12])\./m.exec(version.stdout || "")?.[1];
if (version.status !== 0 || !major) throw new Error("An installed OpenCode 1.x or 2.x is required.");
const config = process.env.OPENCODE_CONFIG_DIR ||
  join(process.env.XDG_CONFIG_HOME || join(homedir(), ".config"), "opencode");
const directory = join(config, "plugins");
const target = join(directory, "capsa-episode.js");
const entry = JSON.stringify(new URL("./episode/opencode.mjs", import.meta.url).href);
const content = major === "1" ? `export { legacy as CapsaEpisode } from ${entry};\n` :
  `export { default } from ${entry};\n`;
await mkdir(directory, { recursive: true });
try {
  await writeFile(target, content, { flag: "wx" });
} catch (err) {
  if (err.code !== "EEXIST" || await readFile(target, "utf8") !== content) throw err;
}
console.log("Installed capsa-episode. Restart OpenCode to load it.");
