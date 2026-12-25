// Written by AgentReady; 'agentready adapter update opencode' rewrites it and 'agentready adapter remove opencode'
// takes it out. Do not edit it.
// SPDX-License-Identifier: 0BSD
// For OpenCode 1.x. It sends OpenCode's events to `agentready hook agent --tool opencode`:
//   - every tool call goes through the AgentReady guard first; when the engine cannot answer, the call is blocked.
//     OpenCode 1.x plugins cannot ask you, so a call the guard would ask you about is blocked with the reason;
//   - each model request carries the AgentReady orientation, and a compaction keeps it;
//   - the AgentReady commands (/agentready-lazy, /agentready-approve and the others) are run here, by you: the plugin
//     hands them to AgentReady and shows its answer, and the agent never decides one. Text sent to the session, by you or
//     by a program, decides nothing;
//   - when the agent ends its turn, the stop gates (gate_profiles.stop) run and their failures go back to the agent,
//     at most limits.stop_rounds times in a row.
import { spawn } from "node:child_process";

const ENGINE: string = __AGENTREADY_ENGINE__;
const HOME: string = __AGENTREADY_HOME__; // the user folder AgentReady had when it wrote this file
const COMMANDS: { name: string; description: string }[] = __AGENTREADY_COMMANDS__;
const TIMEOUT_MS = 15_000; // a tool call, a prompt, the orientation
const COMMAND_TIMEOUT_MS = 30_000; // a command you typed
const STOP_TIMEOUT_MS = 600_000; // the stop gates may run builds and tests
const ORIENTATION_TTL_MS = 30_000;
const RUNNING_MS = 600_000; // how long a tool call counts as running when its end is never reported

/** What starts the engine: nothing in OpenCode's own environment, such as a project's .env, picks another engine, vault,
 *  key folder or repository. */
function engineEnv(): Record<string, string | undefined> {
  const env: Record<string, string | undefined> = { ...process.env };
  for (const key of Object.keys(env)) {
    const k = key.toUpperCase();
    if (k.startsWith("AGENTREADY_") && k !== "AGENTREADY_LANG" && k !== "AGENTREADY_SESSION") delete env[key];
    if (/^GIT_(DIR|WORK_TREE|COMMON_DIR|INDEX_FILE|OBJECT_DIRECTORY|ALTERNATE_OBJECT_DIRECTORIES|NAMESPACE|EXEC_PATH)$/.test(k)) delete env[key];
  }
  if (HOME) env.AGENTREADY_PIN_HOME = HOME;
  env.AGENTREADY_AGENT = "opencode";
  return env;
}

/** Why no person may be behind this OpenCode: an agent's shell carries these marks, and OpenCode started from it too. */
const STARTED_BY_AGENT: string = ["AGENTREADY_AGENT", "AGENTREADY_SESSION", "CLAUDECODE", "GEMINI_CLI", "CURSOR_AGENT", "CODEX_SANDBOX", "CODEX_THREAD_ID", "CLINE_ACTIVE"]
  .some((k) => process.env[k]) ? "an agent started this OpenCode; close it and start it yourself, in a terminal no agent uses" : "";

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
        env: engineEnv(),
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

/** The tool calls that can start a program and have not ended: while one runs, a command could come from that program. */
const running = new Map<string, { session: string; root: string; at: number }>();
/** The tools that start no program and send nothing to a session; a subagent's own calls are counted one by one. */
const QUIET_TOOL = /^(read|grep|glob|list|ls|edit|write|multiedit|patch|apply_patch|todowrite|todoread|task|question|webfetch|websearch|skill|lsp\w*|plan_\w+)$/i;
function callStarted(tool: unknown, id: unknown, session: unknown, root: unknown) {
  if (id && !QUIET_TOOL.test(String(tool))) running.set(String(id), { session: String(session ?? ""), root: String(root ?? ""), at: Date.now() });
}
/** A session went idle: its calls are over, and so are those of its subagents, also the ones that were cut off. */
function callsEnded(session: unknown) {
  const s = String(session ?? "");
  for (const [id, call] of running) if (call.session === s || call.root === s) running.delete(id);
}
function programRunning(): boolean {
  for (const [id, call] of running) if (Date.now() - call.at > RUNNING_MS) running.delete(id);
  return running.size > 0;
}

/** Hand a command you ran to AgentReady. `text` is its answer for you; `note` is what the agent may carry on with. */
async function command(name: string, typed: string, cwd: string, session: string | undefined, notYou: string): Promise<{ text: string; note: string }> {
  const args = typed.trim().toLowerCase().startsWith(`/${name}`) ? typed.trim().slice(name.length + 1).trim() : typed.trim();
  const why = notYou || STARTED_BY_AGENT || (programRunning() ? "a command of the agent is running right now, and a program it started could send this; wait until it ends, then type it again" : "");
  const a = await ask("user-prompt", { cwd, session_id: session, prompt: `/${name} ${args}`.trim(), command: true, ...(why ? { not_person: why } : {}) }, COMMAND_TIMEOUT_MS, true);
  if (a.decision !== "answered" || !a.reason) return { text: "AgentReady did not answer, so nothing changed. Run 'agentready doctor' in a terminal to see why.", note: "" };
  return { text: a.reason, note: a.context ?? "" };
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
  async function rootOf(id: string | undefined, sure = false): Promise<string | undefined> {
    if (!id) return undefined;
    const known = roots.get(id);
    if (known) return known;
    let cur = id;
    try {
      for (let i = 0; i < 8; i++) {
        const res = await client?.session?.get({ path: { id: cur } });
        if (!res?.data) throw new Error("OpenCode does not know the session");
        const parent = res.data.parentID;
        if (!parent) break;
        cur = parent;
      }
    } catch (e) {
      if (sure) throw e;
      return cur; // an unknown session keeps its own id, until OpenCode answers
    }
    roots.set(id, cur);
    return cur;
  }
  /** Why a command in this session may not be yours, "" when it is your own session. */
  async function notYours(id: string | undefined): Promise<string> {
    try {
      return (await rootOf(id, true)) === id ? "" : "this is a session of a subagent";
    } catch {
      return "OpenCode did not say whose session this is; type it again";
    }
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

  const ours = new Set<string>(); // what this plugin sent itself, so it is not taken for your message
  const headless = process.argv.includes("run") ? "'opencode run' has no person at it; type the command in OpenCode itself" : "";

  return {
    // Your own commands: OpenCode 1.x sends every command to the agent, so its text is replaced with AgentReady's answer.
    config: async (config: any) => {
      config.command = { ...(config.command ?? {}) };
      for (const c of COMMANDS) config.command[c.name] = { description: c.description, template: `/${c.name} $ARGUMENTS` };
    },
    "command.execute.before": async (input: any, output: any) => {
      if (!COMMANDS.some((c) => c.name === input?.command)) return;
      const session = await rootOf(input?.sessionID);
      const answer = await command(input.command, String(input?.arguments ?? ""), directory, session, (await notYours(input?.sessionID)) || headless);
      orientations.clear(); // what the agent is told may have changed
      const text = answer.note
        ? `${answer.text}\n\n(${answer.note})`
        : `${answer.text}\n\n(AgentReady answered this command of the user itself, and this text is the answer. Reply with "OK" and do nothing.)`;
      ours.add(text);
      output.parts.length = 0;
      output.parts.push({ type: "text", text });
    },
    "tool.execute.before": async (input: any, output: any) => {
      const session = await rootOf(input?.sessionID);
      const a = await ask("pre-tool", { tool: input?.tool, args: output?.args, cwd: directory, session_id: session, agent_name: input?.agent });
      if (a.decision !== "allow") throw new Error(blocked(a));
      callStarted(input?.tool, input?.callID, input?.sessionID, session);
    },
    "tool.execute.after": async (input: any) => {
      running.delete(String(input?.callID));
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
      const a = await ask("user-prompt", { cwd: directory, session_id: session, prompt: text }, TIMEOUT_MS, true);
      // A command sent as text decides nothing; the answer that says so goes with the message.
      const part = (output?.parts ?? []).find((p: any) => p?.type === "text");
      if (a.decision === "answered" && a.reason && part) part.text = `${part.text}\n\n(AgentReady: ${a.reason})`;
    },
    event: async ({ event }: { event: any }) => {
      if (event?.type === "vcs.branch.updated") orientations.clear();
      if (event?.type !== "session.idle") return;
      const sessionID = event?.properties?.sessionID;
      callsEnded(sessionID);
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
