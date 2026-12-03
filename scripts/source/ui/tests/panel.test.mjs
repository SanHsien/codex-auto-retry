import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";
import ts from "typescript";

// Only the DOM operations used by the panel are needed; no browser or server runs.
class Element extends EventTarget {
  set innerHTML(_value) { throw new Error("HTML rendering is forbidden"); }
  set outerHTML(_value) { throw new Error("HTML rendering is forbidden"); }
  insertAdjacentHTML() { throw new Error("HTML rendering is forbidden"); }
  constructor(tagName = "div") {
    super();
    this.tagName = tagName;
    this.children = [];
    this.dataset = {};
    this.attributes = {};
    this.style = {};
    this.classList = { add() {}, toggle() {} };
    this.value = "";
    this.textContent = "";
    this.open = false;
  }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; }
  setAttribute(name, value) { this.attributes[name] = value; }
  getAttribute(name) { return this.attributes[name] ?? null; }
  querySelectorAll(selector) {
    const descendants = this.children.flatMap((child) => [child, ...child.querySelectorAll("*")]);
    if (selector === "*") return descendants;
    if (selector === "details[data-thread-id]") {
      return descendants.filter((child) => child.tagName === "details" && child.dataset.threadId);
    }
    if (selector === "details") return descendants.filter((child) => child.tagName === "details");
    return [];
  }
}

function panel() {
  const html = readFileSync(new URL("../panel.html", import.meta.url), "utf8");
  const elements = new Map([...html.matchAll(/id="([^"]+)"/g)].map(([, id]) => [id, new Element()]));
  const strategies = ["fixed", "exponential", "linear"].map((value) => Object.assign(new Element("input"), { value }));
  let app;
  let toolResponse;
  const intervals = [];
  const timeouts = new Map();
  let nextTimeout = 0;
  class App {
    constructor() { app = this; }
    connect() { return new Promise(() => {}); }
    async callServerTool() { return toolResponse ?? { structuredContent: next }; }
  }
  const context = vm.createContext({
    exports: {},
    require(name) {
      if (name === "@modelcontextprotocol/ext-apps") return { App };
      if (name === "lucide") return { createIcons() {} };
      if (name === "./panel.css") return {};
      throw new Error(`Unexpected import: ${name}`);
    },
    document: {
      documentElement: new Element("html"),
      getElementById: (id) => elements.get(id),
      createElement: (tag) => new Element(tag),
      createTextNode: (text) => Object.assign(new Element("#text"), { textContent: text }),
      querySelectorAll: (selector) => selector === 'input[name="delay-strategy"]' ? strategies : [],
    },
    window: {
      location: { search: "" },
      setInterval: (callback, delay) => intervals.push({ callback, delay }),
      setTimeout(callback, delay) {
        const id = ++nextTimeout;
        timeouts.set(id, { callback, delay });
        return id;
      },
      clearTimeout(id) { timeouts.delete(id); },
    },
    URLSearchParams,
  });
  const source = readFileSync(new URL("../src/panel.ts", import.meta.url), "utf8");
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  });
  vm.runInContext(outputText, context);
  let next = vm.runInContext("previewSnapshot()", context);
  // All preview IDs share a prefix, so these tests also reject shortened ID keys.
  next.retries = next.retries.slice(0, 2);
  app.ontoolresult({ structuredContent: next });
  return {
    elements,
    timeouts,
    response(value) { toolResponse = value; },
    run(code) { return vm.runInContext(code, context); },
    details: () => elements.get("queue-list").querySelectorAll("details"),
    async refresh(retries = next.retries) {
      next = { ...next, retries, last_scan_at: new Date().toISOString() };
      // Exercise the actual status polling callback and response rendering path.
      intervals.find(({ delay }) => delay > 1000).callback();
      await new Promise(setImmediate);
    },
    retries: next.retries,
  };
}

test("pending account status refreshes at the saved deadline", async () => {
  const ui = panel();
  const attemptTime = new Date().toISOString();
  const deadline = new Date(Date.now() + 2000).toISOString();
  ui.response({ structuredContent: { outcome: "unknown", updated_at: attemptTime, deadline } });
  await ui.run("loadAccountSwitchStatus()");
  const status = ui.elements.get("account-switch-status");
  assert.match(status.textContent, /可能仍在等待登入|may still be waiting/);
  const refresh = [...ui.timeouts.values()].find(({ delay }) => delay >= 1000 && delay <= 2050);
  assert.ok(refresh, "status must schedule a deadline refresh");

  ui.response({ structuredContent: { outcome: "unknown_historical", updated_at: attemptTime, deadline } });
  refresh.callback();
  await new Promise(setImmediate);
  assert.match(status.textContent, /先前的切換結果未確認|Previous switch outcome was unconfirmed/);
});

test("account switches require explicit success evidence", async () => {
  for (const response of [{}, { structuredContent: null }, { structuredContent: { switched: false } }]) {
    const ui = panel();
    ui.response(response);
    await ui.run('switchAccountWorkspace("opaque", "test")');
    assert.match(ui.elements.get("notice").textContent, /未確認|unconfirmed/);
  }
});

test("deadline re-query stops showing waiting when the panel clock is ahead", async () => {
  const ui = panel();
  const backendNow = Date.parse("2026-12-03T10:00:00Z");
  ui.run(`Date.now = () => ${backendNow + 60_000}`);
  const updated_at = new Date(backendNow).toISOString();
  const deadline = new Date(backendNow + 10_000).toISOString();
  ui.response({ structuredContent: { outcome: "unknown", updated_at, deadline } });
  await ui.run("loadAccountSwitchStatus()");
  const refresh = [...ui.timeouts.values()].find(({ delay }) => delay === 50);
  assert.ok(refresh, "ahead clock must trigger an early re-query");
  refresh.callback();
  await new Promise(setImmediate);
  assert.match(ui.elements.get("account-switch-status").textContent, /先前的切換結果未確認|Previous switch outcome was unconfirmed/);
});

test("account names and notices are literal text, including hostile HTML", async () => {
  const ui = panel();
  const hostile = '<img src=x onerror="alert(1)">';
  ui.run(`accountSessions = {available:true,sessions:[{label:"帳號 / Account 1",workspaces:[{target:"opaque",label:${JSON.stringify(hostile)},kind:"workspace",active:false}]}]}; renderAccountSessions()`);
  assert.ok(ui.elements.get("account-workspace-list").children[0].textContent.includes(hostile));
  ui.response({ structuredContent: { switched: false, notice: hostile } });
  await ui.run('switchAccountWorkspace("opaque", "test")');
  assert.equal(ui.elements.get("notice").textContent, hostile);
  const source = readFileSync(new URL("../src/panel.ts", import.meta.url), "utf8");
  assert.doesNotMatch(source, /innerHTML|outerHTML|insertAdjacentHTML|document\.write/);
});

test("status refresh preserves only the expanded task using its full thread ID", async () => {
  const ui = panel();
  const oldDetails = ui.details();
  oldDetails[0].open = true;
  // A refresh may arrive before the browser dispatches the queued toggle event.
  await ui.refresh([...ui.retries].reverse());
  const details = ui.details();
  assert.notEqual(details[1], oldDetails[0], "the queue must actually be redrawn");
  assert.equal(details[1].open, true, "the expanded task must survive a refresh and reorder");
  assert.equal(details[0].open, false, "another task with the same ID prefix must stay collapsed");
});

test("status refresh respects a task collapsed after an earlier refresh", async () => {
  const ui = panel();
  ui.details()[0].open = true;
  ui.details()[0].dispatchEvent(new Event("toggle"));
  await ui.refresh();
  ui.details()[0].open = false;
  ui.details()[0].dispatchEvent(new Event("toggle"));
  await ui.refresh();
  assert.equal(ui.details()[0].open, false);
});

for (const emptyQueue of [false, true]) {
  test(`removed task loses its expanded state (${emptyQueue ? "empty queue" : "other task remains"})`, async () => {
    const ui = panel();
    ui.details()[0].open = true;
    ui.details()[0].dispatchEvent(new Event("toggle"));
    await ui.refresh();
    await ui.refresh(emptyQueue ? [] : [ui.retries[1]]);
    await ui.refresh(ui.retries);
    assert.equal(ui.details()[0].open, false, "a returning task must start collapsed");
    assert.equal(ui.details()[1].open, false);
  });
}

test("failed account list clears choices and requires manual refresh", async () => {
  const ui = panel();
  ui.response({ isError: true });
  ui.run('accountSessions = {available:true,sessions:[]}; accountSessionsLoaded = false');
  await ui.run('loadAccountSessions(false)');
  assert.equal(ui.run('accountSessions'), null);
  assert.equal(ui.run('accountSessionsLoaded'), true);
  assert.equal(ui.run('accountSessionsLoading'), false);
});

test("account list arriving after shared mode was disabled is discarded", async () => {
  const ui = panel();
  ui.response({ structuredContent: { available: true, sessions: [] } });
  const pending = ui.run('loadAccountSessions(false)');
  ui.run('accountSessionsGeneration++; accountSessions = null');
  await pending;
  assert.equal(ui.run('accountSessions'), null);
});


test("the persisted unknown outcome is available after reconnect", async () => {
  const ui = panel();
  ui.response({ structuredContent: { outcome: "unknown", updated_at: "2026-12-03T10:00:00Z" } });
  await ui.run("loadAccountSwitchStatus()");
  assert.match(ui.elements.get("account-switch-status").textContent, /切換結果未知|outcome unknown/);
});
