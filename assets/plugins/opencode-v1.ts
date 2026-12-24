// Written by AgentReady; 'agentready adapter update opencode' rewrites it and 'agentready adapter remove opencode'
// takes it out. Do not edit it.
// For OpenCode 1.x. It sends OpenCode's events to `agentready hook agent --tool opencode`:
//   - every tool call goes through the AgentReady guard first; when the engine cannot answer, the call is blocked.
//     OpenCode 1.x plugins cannot ask you, so a call the guard would ask you about is blocked with the reason;
//   - each model request carries the AgentReady orientation, and a compaction keeps it;
//   - "approve AR-APR-n" or "deny AR-APR-n" typed as a whole message records your decision, where approval.channels
//     lists prompt-hook (a subagent's prompt, which an agent writes, never does);
//   - when the agent ends its turn, the stop gates (gate_profiles.stop) run and their failures go back to the agent,
//     at most limits.stop_rounds times in a row.
// Set AGENTREADY_BIN to use another engine binary.
import { spawn } from "node:child_process";

const ENGINE: string = process.env.AGENTREADY_BIN || __AGENTREADY_ENGINE__;
const TIMEOUT_MS = 15_000; // a tool call, a prompt, the orientation
const STOP_TIMEOUT_MS = 600_000; // the stop gates may run builds and tests
const ORIENTATION_TTL_MS = 30_000;

type Answer = { decision?: string; reason?: string; alternative?: string; rule?: string; context?: string };

/** Ask the engine. `failOpen` answers {} instead of a denial when the engine cannot answer. */
function ask(event: string, payload: Record<string, unknown>, timeoutMs = TIMEOUT_MS, failOpen = false): Promise<Answer> {
  const fail = (reason: string): Answer => (failOpen ? {} : { decision: "deny", reason: `${reason}, so the call is blocked; run 'agentready doctor'` });
  return new Promise((resolve) => {
    let done = false;
    const finish = (a: Answer) => {
      if (!done) {
        done = true;
        resolve(a);
      }
    };
    let child: any;
    try {
      // The engine finds the project from its working directory. OpenCode's background service runs in a folder of
      // its own, so the engine is started in the project's folder, not in OpenCode's.
      const cwd = typeof payload.cwd === "string" && payload.cwd !== "" ? payload.cwd : undefined;
      child = spawn(ENGINE, ["hook", "agent", "--tool", "opencode", "--event", event], {
        cwd,
        stdio: ["pipe", "pipe", "ignore"],
        env: { ...process.env, AGENTREADY_AGENT: "opencode" },
        windowsHide: true,
      });
    } catch {
      finish(fail("AgentReady could not be started"));
      return;
    }
    let out = "";
    const timer = setTimeout(() => {
      child.kill();
      finish(fail("AgentReady did not answer in time"));
    }, timeoutMs);
    child.stdout.on("data", (d: Buffer) => (out += d.toString()));
    child.on("error", () => {
      clearTimeout(timer);
      finish(fail("AgentReady could not be started"));
    });
    child.on("close", () => {
      clearTimeout(timer);
      if (out.trim() === "") return finish(fail("AgentReady gave no answer"));
      try {
        finish(JSON.parse(out));
      } catch {
        finish(fail("AgentReady gave an answer that could not be read"));
      }
    });
    child.stdin.on("error", () => {});
    child.stdin.end(JSON.stringify(payload));
  });
}

function blocked(a: Answer): string {
  return `AgentReady: ${a.reason ?? "the guard refused this call"}${a.rule ? ` (${a.rule})` : ""}${a.alternative ? `. Instead: ${a.alternative}` : ""}`;
}

function textOf(parts: any[]): string {
  return (parts ?? [])
    .filter((p: any) => p?.type === "text")
    .map((p: any) => String(p.text ?? ""))
    .join("\n");
}

export const AgentReady = async ({ client, directory }: { client: any; directory: string }) => {
  // A subagent works in a child session; its calls count for the session that started it.
  const roots = new Map<string, string>();
  async function rootOf(id: string | undefined): Promise<string | undefined> {
    if (!id) return undefined;
    const known = roots.get(id);
    if (known) return known;
    let cur = id;
    try {
      for (let i = 0; i < 8; i++) {
        const res = await client?.session?.get({ path: { id: cur } });
        const parent = res?.data?.parentID;
        if (!parent) break;
        cur = parent;
      }
    } catch {
      // an unknown session keeps its own id
    }
    roots.set(id, cur);
    return cur;
  }

  const orientations = new Map<string, { at: number; text: string }>();
  async function orientation(session: string | undefined): Promise<string> {
    const key = session ?? "";
    const cached = orientations.get(key);
    if (cached && Date.now() - cached.at < ORIENTATION_TTL_MS) return cached.text;
    const a = await ask("session-start", { cwd: directory, session_id: session, source: cached ? "resume" : "startup" }, TIMEOUT_MS, true);
    const text = a.context ?? "";
    orientations.set(key, { at: Date.now(), text });
    return text;
  }

  const ours = new Set<string>(); // the feedback this plugin sent, so it is not taken for your message

  return {
    "tool.execute.before": async (input: any, output: any) => {
      const session = await rootOf(input?.sessionID);
      const a = await ask("pre-tool", { tool: input?.tool, args: output?.args, cwd: directory, session_id: session, agent_name: input?.agent });
      if (a.decision !== "allow") throw new Error(blocked(a));
    },
    "experimental.chat.system.transform": async (input: any, output: any) => {
      const text = await orientation(await rootOf(input?.sessionID));
      if (text && Array.isArray(output?.system)) output.system.push(text);
    },
    "chat.message": async (input: any, output: any) => {
      const text = textOf(output?.parts);
      if (ours.delete(text)) return;
      // A child session's message is the prompt an agent gave its subagent, never yours: it records no decision.
      const session = await rootOf(input?.sessionID);
      if (session !== input?.sessionID) return;
      await ask("user-prompt", { cwd: directory, session_id: session, prompt: text }, TIMEOUT_MS, true);
    },
    event: async ({ event }: { event: any }) => {
      if (event?.type === "vcs.branch.updated") orientations.clear();
      if (event?.type !== "session.idle") return;
      const sessionID = event?.properties?.sessionID;
      if (!sessionID || (await rootOf(sessionID)) !== sessionID) return; // a subagent reports to its parent
      const a = await ask("stop", { cwd: directory, session_id: sessionID }, STOP_TIMEOUT_MS, true);
      if (a.decision !== "feedback" || !a.reason || !client?.session?.promptAsync) return;
      ours.add(a.reason);
      try {
        await client.session.promptAsync({ path: { id: sessionID }, body: { parts: [{ type: "text", text: a.reason }] } });
      } catch {
        ours.delete(a.reason);
      }
    },
    "shell.env": async (_input: any, output: any) => {
      output.env.AGENTREADY_AGENT = "opencode";
    },
    "experimental.session.compacting": async (input: any, output: any) => {
      const a = await ask("pre-compact", { cwd: directory, session_id: await rootOf(input?.sessionID) }, TIMEOUT_MS, true);
      if (a.context && Array.isArray(output?.context)) output.context.push(a.context);
    },
  };
};
