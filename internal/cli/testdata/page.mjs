// Runs the settings page's own script against a running 'agentready ui', in a stand-in for a browser that knows just
// what the page uses. TestTheSettingsPage starts it: node page.mjs <address with token> <scenario>. It prints what
// fails and ends with an error then.
// SPDX-License-Identifier: 0BSD
import vm from "node:vm";

class Node_ {
  constructor(tag) { this.tag = tag; this.attrs = {}; this.kids = []; this.on = {}; this.parent = null; this.value_ = undefined; }
  get id() { return this.attrs.id || ""; }
  get hidden() { return "hidden" in this.attrs; }
  set hidden(v) { if (v) { this.attrs.hidden = ""; } else { delete this.attrs.hidden; } }
  get disabled() { return "disabled" in this.attrs; }
  set disabled(v) { if (v) { this.attrs.disabled = ""; } else { delete this.attrs.disabled; } }
  get className() { return this.attrs.class || ""; }
  set className(v) { this.attrs.class = v; }
  get textContent() { return this.tag === "#text" ? this.data : this.kids.map((k) => k.textContent).join(""); }
  set textContent(v) {
    this.kids.forEach((k) => { k.parent = null; });
    this.kids = [];
    if (this.tag === "#text") { this.data = String(v); } else if (v !== "") { this.appendChild(text(v)); }
  }
  get value() {
    if (this.tag === "select") { const o = this.all((n) => n.tag === "option"); const s = o.find((x) => x.selected) || o[0]; return s ? s.attrs.value : ""; }
    return this.value_ === undefined ? this.attrs.value || "" : this.value_;
  }
  set value(v) {
    if (this.tag === "select") { this.all((n) => n.tag === "option").forEach((o) => { o.selected = o.attrs.value === v; }); } else { this.value_ = String(v); }
  }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  appendChild(n) { n.parent = this; this.kids.push(n); return n; }
  addEventListener(k, f) { (this.on[k] ||= []).push(f); }
  fire(k, e = {}) { (this.on[k] || []).forEach((f) => f.call(this, { target: this, preventDefault() {}, ...e })); }
  click() { if (this.disabled) { throw new Error("pressed a button that is off: " + this.textContent); } this.focus(); this.fire("click"); }
  focus() { if (doc.contains(this)) { doc.activeElement = this; } }
  contains(n) { for (; n; n = n.parent) { if (n === this) { return true; } } return false; }
  all(test) { const out = []; for (const k of this.kids) { if (test(k)) { out.push(k); } out.push(...k.all(test)); } return out; }
  querySelectorAll(sel) {
    const last = sel.trim().split(/\s+/).pop();
    const under = sel.trim().split(/\s+/).slice(0, -1)[0];
    const is = (n, s) => { const m = /^(#[\w-]+)?(\.[\w-]+)?([a-z]+)?(?:\[([\w-]+)\])?$/.exec(s); if (!m) { throw new Error("selector " + s); }
      return n.tag !== "#text" && (!m[1] || n.id === m[1].slice(1)) && (!m[2] || n.className.split(" ").includes(m[2].slice(1))) && (!m[3] || n.tag === m[3]) && (!m[4] || m[4] in n.attrs); };
    return this.all((n) => { if (!is(n, last)) { return false; } if (!under) { return true; } for (let p = n.parent; p; p = p.parent) { if (is(p, under)) { return true; } } return false; });
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}
function text(v) { const n = new Node_("#text"); n.data = String(v); return n; }
const doc = new Node_("html");
Object.assign(doc, { documentElement: doc, activeElement: null, title: "", createElement: (t) => new Node_(t), createTextNode: text,
  getElementById: (id) => doc.all((n) => n.id === id)[0] || null });

// parse reads the page's plain HTML: tags, attributes and texts.
function parse(html, into) {
  const voids = ["meta", "link", "br", "input"];
  const re = /<!--[\s\S]*?-->|<!DOCTYPE[^>]*>|<(style|script)([^>]*)>([\s\S]*?)<\/\1>|<\/([a-z0-9]+)>|<([a-z0-9]+)([^>]*)>|([^<]+)/gi;
  let at = into;
  for (const m of html.matchAll(re)) {
    const attrs = (n, s) => { for (const a of (s || "").matchAll(/([\w-]+)(?:="([^"]*)")?/g)) { n.attrs[a[1]] = a[2] || ""; } return n; };
    if (m[1]) { const n = attrs(new Node_(m[1]), m[2]); n.appendChild(text(m[3])); at.appendChild(n); } else if (m[4]) { at = at.parent || at; } else if (m[5]) {
      const n = attrs(m[5] === "html" ? into : new Node_(m[5]), m[6]);
      if (n !== into) { at.appendChild(n); if (!voids.includes(m[5])) { at = n; } }
    } else if (m[7] && m[7].trim()) { at.appendChild(text(m[7])); }
  }
}

const address = process.argv[2], base = new URL(address).origin;
let sent = 0;
const stored = {};
const win = { localStorage: { getItem: (k) => stored[k] ?? null, setItem: (k, v) => { stored[k] = v; } }, history: { replaceState() {} }, addEventListener() {},
  setTimeout, clearTimeout, fetch: ask };
// ask is the page's fetch. A request counts as under way until the page has dealt with the answer: the body can come
// later than its head, and a look in between would see the page as it was before.
async function ask(path, opt) {
  sent++;
  try {
    const r = await fetch(base + path, { ...opt, headers: { ...opt.headers, Origin: base } });
    const body = await r.text();
    return { status: r.status, json: async () => JSON.parse(body) };
  } finally {
    setTimeout(() => { sent--; }, 0); // what the page does with it are microtasks, which all run before this
  }
}
const html = await (await fetch(address)).text();
parse(html, doc);
const script = doc.all((n) => n.tag === "script" && n.id !== "boot")[0].textContent;
vm.runInNewContext(script, { document: doc, window: win, console, JSON, Object, Array, Math, String, parseInt, isNaN, Promise, encodeURIComponent });

const wait = (ms) => new Promise((r) => { setTimeout(r, ms); });
async function until(what, test) {
  for (let i = 0; i < 2400; i++) { if (!sent && test()) { return; } await wait(50); } // two minutes: one save takes seconds on a busy machine
  throw new Error(failures.join("\n") + "\nstill waiting: " + what + "\n" + id("status").textContent + "\n" + doc.getElementById("main").textContent.slice(0, 1500) + "\n" + doc.getElementById("sheet").textContent);
}
const id = (x) => doc.getElementById(x);
const failures = [];
function check(ok, what) { if (!ok) { failures.push(what); } }
function button(where, label) {
  const b = where.all((n) => n.tag === "button" && n.textContent.trim() === label)[0];
  if (!b) { throw new Error("no button " + label + " in: " + where.textContent.slice(0, 600)); }
  return b;
}
const go = (label) => { const b = id("nav").all((n) => n.tag === "button" && n.kids[0].textContent === label)[0]; b.click(); };
function field(key) { return id("f-" + key.replace(/[^a-z0-9]/gi, "-")); }
function pick(key, v) { const s = field(key); s.focus(); s.value = v; s.fire("change"); }
function tick(key, v, on) { const b = field(key).all((n) => n.tag === "input" && (!v || n.attrs.value === v))[0] || field(key); b.checked = on; b.fire("change"); }
const ticked = (key) => field(key).all((n) => n.tag === "input" && n.checked).map((n) => n.attrs.value);
async function review(discard) {
  await until("the check of the changes", () => !id("review").disabled || id("bar").hidden);
  if (id("bar").hidden) { return []; }
  id("review").click();
  await until("the list of changes", () => !id("sheet").hidden);
  const list = id("sheet-body").all((n) => n.className === "change").map((n) => n.all((x) => x.className === "key")[0].textContent.trim() + ": " + n.all((x) => x.className === "v")[0].textContent);
  if (discard) { button(id("sheet-actions"), "Cancel").click(); }
  return list;
}
async function save() {
  const list = await review(false);
  button(id("sheet-actions"), "Save").click();
  await until("the save", () => id("sheet").hidden || id("sheet-title").textContent === "Not saved");
  if (!id("sheet").hidden) { throw new Error(id("sheet").textContent); }
  return list;
}
const values = () => ["profile", "approval.granularity", "approval.phase_gate"].map((k) => field(k).value).concat(ticked("approval.channels").join("+")).join(" ");

const scenarios = {
  // Lazy mode on and off with the buttons, with a word on what is not saved yet and a way back.
  async lazy() {
    const card = () => id("lazy-switch").textContent;
    check(card().includes("Lazy mode is off"), "off at first: " + card());
    id("lazy-on").focus();
    id("lazy-on").click();
    check(card().includes("Not saved yet: it will be on."), "says that it is not saved: " + card());
    check(doc.activeElement === id("lazy-back"), "the keyboard is on the way back");
    id("lazy-back").click();
    check(id("bar").hidden && card().includes("Lazy mode is off"), "taken back: " + card());
    check(doc.activeElement === id("lazy-on"), "the keyboard is on the switch again");
    // A profile picked and left again leaves nothing behind, and a channel ticked by hand stays.
    go("Profile and approvals");
    const first = values();
    for (const p of ["sandbox", "phase-gated", "lazy", "sandbox", "guarded"]) { pick("profile", p); }
    check(values() === first && id("bar").hidden, "after a round through the profiles: " + values() + ", was " + first);
    check(doc.activeElement === field("profile"), "the keyboard stays on the list of profiles");
    tick("approval.channels", "prompt-hook", true);
    pick("profile", "sandbox");
    pick("profile", "lazy");
    check(values() === "lazy phase human tty+prompt-hook+mandate", "lazy keeps the person's channel: " + values());
    pick("profile", "guarded");
    check(ticked("approval.channels").join("+") === "tty+prompt-hook", "the channel stays: " + values());
    id("discard").click();
    check(values() === first, "discarded: " + values());
    pick("profile", "sandbox"); // what a profile set is no choice of the person's
    go("Overview");
    id("lazy-on").click();
    const on = await save();
    check(!on.some((c) => c.startsWith("guard.network")) && on.some((c) => c.startsWith("planning.min_completeness")), "the changes: " + on.join(" | "));
    await until("Lazy mode", () => id("lazy-switch").textContent.includes("Lazy mode is on"));
    // Leaving it by the list of profiles puts back what it replaced, as the button does.
    go("Profile and approvals");
    pick("profile", "guarded");
    check(values() === first, "back by the list: " + values());
    const off = await save();
    check(off.length === on.length, "as many settings go back as changed: " + off.join(" | "));
    // A setting that the person holds looser under Lazy mode is there again when they take the way out back.
    go("Overview");
    id("lazy-on").click();
    go("Agent guard");
    pick("scope.enforcement", "warn");
    await save();
    await until("Lazy mode", () => field("scope.enforcement").value === "warn" && id("bar").hidden);
    go("Overview");
    id("lazy-off").click();
    check(!id("bar").hidden, "off is a change");
    id("lazy-back").click();
    check(id("bar").hidden, "taken back to what is saved: " + (await review(true)).join(" | "));
    go("Profile and approvals");
    pick("profile", "sandbox");
    pick("profile", "lazy");
    check(id("bar").hidden, "back to the saved profile by the list: " + (await review(true)).join(" | "));
    pick("profile", "guarded");
    await save();
    await until("guarded", () => field("profile").value === "guarded" && id("bar").hidden);
    // A setting switched on and off again is no change.
    tick("approval.lazy_at_terminal", "", true);
    check(!id("bar").hidden, "a change shows the bar");
    tick("approval.lazy_at_terminal", "", false);
    check(id("bar").hidden, "on and off again is no change");
    tick("approval.lazy_at_terminal", "", true);
    const one = await review(true);
    check(one.length === 1, "settings that the file leaves out are no changes: " + one.join(" | "));
    id("discard").click();
  },
  // What the overview says about a project that is half switched, stopped, and whose commands need more.
  async half() {
    const main = id("main").textContent;
    for (const want of ["only half on", "approval.granularity is feature, not phase", "Switch it on fully", "All work is stopped (look <first>)",
      "codex: type them without the slash", "opencode: commands need the option plugin", "Approving here also needs prompt-hook"]) {
      check(main.includes(want), "missing: " + want);
    }
    id("lazy-on").click();
    check(id("lazy-switch").textContent.includes("Not saved yet") && !id("bar").hidden, "completing it is a change");
    id("lazy-back").click();
    check(id("lazy-switch").textContent.includes("only half on") && id("bar").hidden, "taken back to half on: " + id("lazy-switch").textContent);
    doc.querySelectorAll(".lang button")[1].click();
    check(id("main").textContent.includes("\u2066approval.granularity\u2069 هو \u2066feature\u2069"), "the gap in Arabic: " + id("lazy-switch").textContent);
    check(doc.dir === "rtl", "right to left");
  },
  // From sandbox the switch changes what the command changes and no more; an install says what it left out.
  async sandbox() {
    id("lazy-on").click();
    const list = (await review(true)).map((c) => c.split(":")[0]).sort().join(" ");
    check(list === "approval.channels approval.granularity approval.phase_gate budgets.mode guard.network planning.min_completeness profile scope.enforcement", "the changes: " + list);
    id("lazy-back").click();
    go("Agent tools");
    const box = id("main").all((n) => n.className === "tool" && n.textContent.startsWith("opencode"))[0];
    const plugin = box.all((n) => n.tag === "label" && n.textContent === "plugin")[0].all((n) => n.tag === "input")[0];
    plugin.checked = true;
    plugin.fire("change");
    button(box, "Update").click();
    await until("the install", () => !id("sheet").hidden && id("sheet-title").textContent !== "Checking…");
    check(id("sheet").textContent.includes("self-test failed"), "what the install left out: " + id("sheet").textContent);
    button(id("sheet-actions"), "Close").click();
    check(id("main").textContent.includes("the option plugin is on, but its file was not written"), "why the commands do not work: " + id("main").textContent.slice(0, 900));
  },
  // Somebody else saved in between: the page says so and offers to load again.
  async conflict() {
    go("Limits and budgets");
    const f = field("limits.task_attempts");
    f.value = "2";
    f.fire("input");
    await until("the check", () => id("status").textContent !== "Checking…");
    process.stdout.write("ready\n");
    await new Promise((r) => { process.stdin.once("data", r); });
    if (!id("review").disabled) {
      id("review").click();
      await until("an answer", () => !id("sheet").hidden || id("status").className.includes("bad"));
      if (!id("sheet").hidden) { button(id("sheet-actions"), "Save").click(); }
    }
    await until("the refusal", () => id("sheet-title").textContent === "Not saved" || id("status").className.includes("bad"));
    const again = doc.all((n) => n.tag === "button" && n.textContent === "Reload the page")[0];
    check(!!again, "no way to load again: " + id("sheet").textContent + id("status").textContent);
    if (again) { again.click(); }
    await until("the new state", () => id("bar").hidden);
    go("Limits and budgets");
    check(field("limits.task_attempts").value === "7", "the value of the file: " + field("limits.task_attempts").value);
  },
};
await until("the page", () => id("main").kids.length > 0);
await scenarios[process.argv[3]]();
if (failures.length) { console.error(failures.join("\n")); process.exit(1); }
process.exit(0);
