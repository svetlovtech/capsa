import { configuredBundle, reminder } from "./reminder.mjs";

export async function legacy({ client }) {
  const bundle = configuredBundle();
  if (!bundle) return {};
  return {
    async event({ event }) {
      if (event.type !== "session.compacted") return;
      const id = event.properties.sessionID;
      const text = await reminder("opencode", id, bundle);
      if (text) await client.session.promptAsync({
        path: { id }, body: { parts: [{ type: "text", text }] }, throwOnError: true,
      });
    },
  };
}

export default {
  id: "capsa-episode",
  async setup(ctx) {
    const bundle = configuredBundle();
    if (!bundle) return;
    await ctx.session.hook("compaction", async ({ sessionID }) => {
      const text = await reminder("opencode", sessionID, bundle);
      if (text) await ctx.session.prompt({ sessionID, text });
    });
  },
};
