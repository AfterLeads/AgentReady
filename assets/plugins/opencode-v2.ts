// Written by AgentReady; 'agentready adapter update opencode' rewrites it and 'agentready adapter remove opencode'
// takes it out. Do not edit it.
// For OpenCode 2.x. It sends OpenCode's events to `agentready hook agent --tool opencode`:
//   - every tool call goes through the AgentReady guard first; when the engine cannot answer, the call is blocked;
//   - a call the guard asks you about shows OpenCode's own permission prompt, where this OpenCode has one;
//   - each model request carries the AgentReady orientation;
//   - "approve AR-APR-n" or "deny AR-APR-n" typed as a whole message records your decision, where approval.channels
//     lists prompt-hook (a subagent's prompt, which an agent writes, never does);
//   - when the agent ends its turn, the stop gates (gate_profiles.stop) run and their failures go back to the agent,
//     at most limits.stop_rounds times in a row.
// Set AGENTREADY_BIN to use another engine binary. The plugin is a plain object of the shape `Plugin.define` takes,
// so it needs no package installed.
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

/** One short line for the permission prompt: what the agent wants to do. */
function summary(tool: string, input: any): string {
  const detail = input?.command ?? input?.action?.command ?? input?.action?.code ?? input?.filePath ?? input?.file_path ?? input?.path ?? input?.directory ?? input?.url ?? input?.code ?? "";
  const text = `${tool}${detail ? `: ${String(detail)}` : ""}`.replace(/\s+/g, " ");
  return text.length > 200 ? `${text.slice(0, 199)}…` : text;
}

function promptText(event: any): string {
  if (typeof event?.text === "string") return event.text;
  if (typeof event?.prompt === "string") return event.prompt;
  if (typeof event?.prompt?.text === "string") return event.prompt.text; // 2.6: { prompt: { text, files } }
  return (event?.parts ?? event?.message?.parts ?? [])
    .filter((p: any) => p?.type === "text")
    .map((p: any) => String(p.text ?? ""))
    .join("\n");
}

export default {
  id: "agentready",
  async setup(ctx: any) {
    const directory: string = ctx?.location?.directory ?? process.cwd();
    const controller = new AbortController();

    // A subagent works in a child session; its calls count for the session that started it.
    const roots = new Map<string, string>();
    async function rootOf(id: string | undefined): Promise<string | undefined> {
      if (!id) return undefined;
      const known = roots.get(id);
      if (known) return known;
      let cur = id;
      try {
        for (let i = 0; i < 8; i++) {
          const info = await ctx.session.get({ sessionID: cur });
          if (!info?.parentID) break;
          cur = info.parentID;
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

    // "ask": OpenCode's own permission prompt, where this OpenCode has one; otherwise the call is blocked with the
    // reason and the agent asks you.
    let canAsk = false;
    if (typeof ctx.permission?.assert === "function" && typeof ctx.permission?.hook === "function") {
      try {
        await ctx.permission.hook("evaluate", (event: any) => {
          if (event?.action !== "agentready" || !event?.metadata?.agentready) return;
          if (event.effect !== "deny") event.effect = "ask"; // a saved "always" never skips an AgentReady question
          if (event.metadata.reason) event.message = `AgentReady: ${String(event.metadata.reason)}`;
        });
        canAsk = true;
      } catch {
        canAsk = false;
      }
    }

    await ctx.tool.hook("execute.before", async (event: any) => {
      const session = await rootOf(event?.sessionID);
      const a = await ask("pre-tool", { tool: event?.tool, args: event?.input, cwd: directory, session_id: session, agent_name: event?.agent });
      if (a.decision === "allow") return;
      if (a.decision === "ask" && canAsk) {
        const source = event?.messageID && event?.id ? { type: "tool", messageID: event.messageID, id: event.id } : undefined;
        // resolves when you allow it; your rejection stops the call
        await ctx.permission.assert({
          sessionID: event.sessionID,
          ...(event?.agent ? { agent: event.agent } : {}),
          action: "agentready",
          resources: [summary(String(event?.tool ?? "tool"), event?.input)],
          metadata: { agentready: true, rule: a.rule, reason: a.reason, alternative: a.alternative },
          ...(source ? { source } : {}),
        });
        return;
      }
      throw new Error(blocked(a));
    });

    await ctx.shell.hook("create.before", (event: any) => {
      event.env.AGENTREADY_AGENT = "opencode";
    });

    await ctx.session.hook("context", async (event: any) => {
      const text = await orientation(await rootOf(event?.sessionID));
      if (text && Array.isArray(event?.system)) event.system.push({ type: "text", text });
    });

    const ours = new Set<string>(); // the feedback this plugin sent, so it is not taken for your message
    await ctx.session.hook("prompt", async (event: any) => {
      const text = promptText(event);
      if (ours.delete(text)) return;
      // A child session's prompt is the one an agent gave its subagent, never yours: it records no decision.
      const session = await rootOf(event?.sessionID);
      if (session !== event?.sessionID) return;
      await ask("user-prompt", { cwd: directory, session_id: session, prompt: text }, TIMEOUT_MS, true);
    });

    /** The stop gates' failures to give the agent, or "" when there is nothing to say. */
    async function stop(sessionID: string): Promise<string> {
      if ((await rootOf(sessionID)) !== sessionID) return ""; // a subagent reports to its parent
      const a = await ask("stop", { cwd: directory, session_id: sessionID }, STOP_TIMEOUT_MS, true);
      orientations.clear(); // the orientation may change after the checks
      return a.decision === "feedback" && a.reason ? a.reason : "";
    }

    let idleHook = false;
    try {
      await ctx.session.hook("experimental.idle", async (event: any) => {
        // the session's own shell or subagent is still running: the hook runs again when it finishes
        if ((event?.background ?? []).some((b: any) => b?.sessionID === event.sessionID)) return;
        const text = await stop(event.sessionID);
        if (!text) return;
        ours.add(text);
        await ctx.session.synthetic({ sessionID: event.sessionID, text, description: "AgentReady stop gates" });
      });
      idleHook = true;
    } catch {
      idleHook = false;
    }

    const watch = async (types: string[], on: (event: any) => Promise<void> | void) => {
      try {
        for await (const event of ctx.event.subscribe({ types, signal: controller.signal })) await on(event);
      } catch {
        // the stream ends when OpenCode stops the plugin
      }
    };
    void watch(["vcs.branch.updated", "worktree.updated"], () => orientations.clear());
    if (!idleHook) {
      // a 2.x without the idle hook: the session wakes up again with the results
      void watch(["session.idle"], async (event: any) => {
        const sessionID = event?.data?.sessionID ?? event?.properties?.sessionID;
        if (!sessionID) return;
        const text = await stop(sessionID);
        if (!text) return;
        ours.add(text);
        try {
          await ctx.session.synthetic({ sessionID, text, description: "AgentReady stop gates", resume: true });
        } catch {
          ours.delete(text);
        }
      });
    }

    return () => controller.abort();
  },
};
