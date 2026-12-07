import { configuredBundle, reminder } from "./reminder.mjs";

const bundle = configuredBundle();
if (bundle) {
  let input = "";
  process.stdin.setEncoding("utf8");
  for await (const chunk of process.stdin) input += chunk;
  const { hook_event_name, source, session_id } = JSON.parse(input);
  if (hook_event_name === "SessionStart" && source === "compact") {
    const text = await reminder("claude", session_id, bundle);
    if (text) console.log(JSON.stringify({
      hookSpecificOutput: { hookEventName: "SessionStart", additionalContext: text },
    }));
  }
}
