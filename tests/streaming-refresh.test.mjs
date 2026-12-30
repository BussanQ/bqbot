import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";

function loadAppRefreshHarness() {
  const src = fs.readFileSync(new URL("../web/app.js", import.meta.url), "utf8");
  const scheduleSrc = src.match(/function scheduleRefresh\(\)\s*\{[\s\S]*?\n\}/)?.[0];
  const refreshSrc = src.match(/async function refresh\(replace = false\)\s*\{[\s\S]*?\n\}/)?.[0];
  assert.ok(scheduleSrc, "scheduleRefresh must exist in web/app.js");
  assert.ok(refreshSrc, "refresh must exist in web/app.js");
  return { scheduleSrc, refreshSrc };
}

test("web/app.js scheduleRefresh throttles rapid streaming events instead of starving", async (t) => {
  const { scheduleSrc } = loadAppRefreshHarness();
  let refreshTimer = null;
  let iv = null;
  let endTimer = null;
  t.after(() => {
    clearInterval(iv);
    clearTimeout(endTimer);
    clearTimeout(refreshTimer);
  });
  const ticks = [];
  const start = Date.now();
  const refresh = async () => { ticks.push(Date.now() - start); };
  const showError = (e) => { throw e; };
  const scheduleRefresh = eval(`(${scheduleSrc})`);

  let count = 0;
  await new Promise((resolve) => {
    iv = setInterval(() => {
      scheduleRefresh();
      if (++count >= 14) {
        clearInterval(iv);
        iv = null;
        endTimer = setTimeout(resolve, 90);
      }
    }, 15);
  });

  assert.ok(ticks.length >= 3, `expected at least 3 intermediate refreshes, got ${ticks.length} (${ticks})`);
});

test("web/app.js refresh coalesces in-flight updates and delivers final done state", async (t) => {
  const { scheduleSrc, refreshSrc } = loadAppRefreshHarness();
  let refreshTimer = null;
  let refreshJob = null;
  let state = null;
  t.after(() => {
    clearTimeout(refreshTimer);
  });
  const client = null;
  const voiceUI = { onConversation: async () => {} };
  const rendered = [];
  const errors = [];
  const firstReply = Promise.withResolvers();
  let version = 0;
  const bridge = async (method) => {
    assert.equal(method, "State");
    version++;
    if (version === 1) return firstReply.promise;
    return { conversation: { busy: false, text: "done" } };
  };
  const render = () => rendered.push(state.conversation);
  const showError = (e) => errors.push(e);
  const refresh = eval(`(${refreshSrc})`);
  const scheduleRefresh = eval(`(${scheduleSrc})`);

  const first = refresh();
  // Simulate a final done event arriving while the first State() call is still in flight.
  scheduleRefresh();
  await new Promise((r) => setTimeout(r, 70));
  firstReply.resolve({ conversation: { busy: true, text: "partial" } });
  await first;
  await new Promise((r) => setTimeout(r, 20));

  assert.deepEqual(errors, []);
  assert.deepEqual(rendered, [
    { busy: true, text: "partial" },
    { busy: false, text: "done" },
  ]);
});

test("web/app.js refresh recovers after a transient bridge error", async (t) => {
  const { scheduleSrc, refreshSrc } = loadAppRefreshHarness();
  let refreshTimer = null;
  let refreshJob = null;
  let state = null;
  t.after(() => {
    clearTimeout(refreshTimer);
  });
  const client = null;
  const voiceUI = { onConversation: async () => {} };
  const rendered = [];
  const errors = [];
  let attempt = 0;
  const bridge = async () => {
    attempt++;
    if (attempt === 1) throw new Error("network blip");
    return { conversation: { busy: false, text: "recovered" } };
  };
  const render = () => rendered.push(state.conversation);
  const showError = (e) => errors.push(e.message);
  const refresh = eval(`(${refreshSrc})`);
  const scheduleRefresh = eval(`(${scheduleSrc})`);

  await assert.rejects(() => refresh(), /network blip/);
  assert.equal(refreshJob, null, "refreshJob must be cleared after error");
  scheduleRefresh();
  await new Promise((r) => setTimeout(r, 70));

  assert.deepEqual(errors, []);
  assert.deepEqual(rendered, [{ busy: false, text: "recovered" }]);
});

test("web/client.js uses 1500ms interval when idle and serial 180ms timeout only during active streaming", async (t) => {
  const elements = new Map();
  const docListeners = new Map();
  const winListeners = new Map();
  const get = (id) => {
    if (!elements.has(id)) {
      elements.set(id, { querySelector: get, setAttribute() {}, removeAttribute() {}, hidden: false, textContent: "" });
    }
    return elements.get(id);
  };
  const timeouts = [];
  const intervals = [];
  let nextTimerId = 1;
  t.mock.method(globalThis, "setTimeout", (fn, delay) => {
    const id = nextTimerId++;
    timeouts.push({ id, fn, delay, cleared: false });
    return id;
  });
  t.mock.method(globalThis, "clearTimeout", (id) => {
    const entry = timeouts.find((x) => x.id === id);
    if (entry) entry.cleared = true;
  });
  t.mock.method(globalThis, "setInterval", (fn, delay) => {
    const id = nextTimerId++;
    intervals.push({ id, fn, delay, cleared: false });
    return id;
  });
  t.mock.method(globalThis, "clearInterval", (id) => {
    const entry = intervals.find((x) => x.id === id);
    if (entry) entry.cleared = true;
  });

  let conversation = { id: "a", bot_id: "a", busy: false, messages: [{ id: "m1", text: "hi" }], active_replies: [] };
  let slowPoll = null;
  let conversationRequests = 0;
  const pinned = {
    readPairing: async () => ({
      record: JSON.stringify({
        origin: "https://mock.test",
        trust: "sha256/" + Buffer.alloc(32).toString("base64"),
        token: "a".repeat(64),
        tailcat: "tcTest",
      }),
    }),
    savePairing: async () => {},
    async request({ path }) {
      if (path === "/api/directory") {
        return { status: 200, text: JSON.stringify({ bots: [{ id: "a" }, { id: "b" }], rooms: [] }) };
      }
      if (path.startsWith("/api/messages")) {
        return { status: 200, text: JSON.stringify({ id: "u1" }) };
      }
      if (path === "/logout") {
        return { status: 200, text: JSON.stringify({}) };
      }
      conversationRequests++;
      if (slowPoll) {
        const pending = slowPoll;
        slowPoll = null;
        return pending.promise;
      }
      return { status: 200, text: JSON.stringify(conversation), etag: JSON.stringify(conversation) };
    },
  };

  globalThis.window = {
    addEventListener(type, fn) {
      winListeners.set(type, fn);
    },
    Capacitor: { isNativePlatform: () => true, Plugins: { PinnedHttp: pinned } },
  };
  globalThis.document = {
    hidden: false,
    documentElement: { dataset: {}, toggleAttribute() {}, removeAttribute() {} },
    getElementById: get,
    querySelector: get,
    addEventListener(type, fn) {
      docListeners.set(type, fn);
    },
  };
  const locationDesc = Object.getOwnPropertyDescriptor(globalThis, "location");
  Object.defineProperty(globalThis, "location", {
    configurable: true,
    value: { origin: "https://mock.test", reload() {} },
  });
  const storage = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    value: { getItem: () => null, removeItem() {} },
  });
  t.after(() => {
    for (const entry of timeouts) entry.cleared = true;
    for (const entry of intervals) entry.cleared = true;
    delete globalThis.window;
    delete globalThis.document;
    if (locationDesc) Object.defineProperty(globalThis, "location", locationDesc);
    else delete globalThis.location;
    if (storage) Object.defineProperty(globalThis, "localStorage", storage);
    else delete globalThis.localStorage;
  });

  const { startClient, clientCall } = await import("../web/client.js?adaptivePoll");
  const activeTimeouts = () => timeouts.filter((x) => !x.cleared);
  const lastTimeout = () => activeTimeouts().at(-1);

  await startClient(() => clientCall("State"));
  assert.equal(intervals.length, 1, "should register one base setInterval");
  assert.equal(intervals[0].delay, 1500, "idle base polling interval should be 1500ms");
  assert.equal(activeTimeouts().length, 0, "idle conversation should schedule no fast setTimeout");

  // Sending a message immediately activates fast polling at 180ms.
  await clientCall("Action", { kind: "send", scope: "thread", id: "a", text: "hello" });
  assert.equal(activeTimeouts().length, 1, "sending should schedule exactly one fast timeout");
  assert.equal(lastTimeout().delay, 180, "fast polling should use 180ms delay");

  // While a fast timeout is already scheduled during active streaming, base setInterval tick is skipped.
  const beforeInterval = conversationRequests;
  intervals[0].fn();
  assert.equal(conversationRequests, beforeInterval, "base interval tick must be skipped when fast poll is active");

  // While a fast poll is in flight, neither another timeout nor base interval causes overlap.
  const deferred = Promise.withResolvers();
  slowPoll = deferred;
  const inflight = lastTimeout();
  inflight.cleared = true;
  const runPromise = inflight.fn();
  await Promise.resolve();
  assert.equal(activeTimeouts().length, 0, "no overlapping fast timeout while a poll is in flight");
  const reqCountDuringInflight = conversationRequests;
  intervals[0].fn();
  assert.equal(conversationRequests, reqCountDuringInflight, "base interval tick must be skipped while poll is in flight");
  conversation = { id: "a", bot_id: "a", busy: true, messages: [{ id: "m1" }], active_replies: ["r1"] };
  deferred.resolve({ status: 200, text: JSON.stringify(conversation), etag: JSON.stringify(conversation) });
  await runPromise;
  assert.equal(activeTimeouts().length, 1, "busy conversation reschedules one fast timeout");
  assert.equal(lastTimeout().delay, 180, "busy conversation stays on 180ms polling");

  // Hiding the document clears the pending fast timeout; showing it resumes fast polling.
  document.hidden = true;
  docListeners.get("visibilitychange")?.();
  assert.equal(activeTimeouts().length, 0, "hidden document should clear fast timeout");
  document.hidden = false;
  docListeners.get("visibilitychange")?.();
  assert.equal(activeTimeouts().length, 1, "visible document resumes fast polling when still active");
  assert.equal(lastTimeout().delay, 180);

  // pagehide clears the pending fast timeout.
  winListeners.get("pagehide")?.();
  assert.equal(activeTimeouts().length, 0, "pagehide should clear fast timeout");

  // Re-activating via a poll and completing returns to idle with zero fast timeouts.
  intervals[0].fn();
  await new Promise((r) => setImmediate(r));
  assert.equal(activeTimeouts().length, 1, "busy poll via base interval re-enables fast timeout");
  conversation = { id: "a", bot_id: "a", busy: false, messages: [{ id: "m1" }], active_replies: [] };
  const finishTick = lastTimeout();
  finishTick.cleared = true;
  await finishTick.fn();
  assert.equal(activeTimeouts().length, 0, "idle conversation stops fast timeout completely");

  // Logout immediately stops fast polling even if previously active.
  await clientCall("Action", { kind: "send", scope: "thread", id: "a", text: "bye" });
  assert.equal(activeTimeouts().length, 1);
  await get("client-logout").onclick();
  assert.equal(activeTimeouts().length, 0, "logout should stop fast timeout immediately");
});

test("web/client.js falls back to 1500ms polling on non-401 error and resumes 180ms on recovery", async (t) => {
  const elements = new Map();
  const get = (id) => {
    if (!elements.has(id)) {
      elements.set(id, { querySelector: get, setAttribute() {}, removeAttribute() {}, hidden: false, textContent: "" });
    }
    return elements.get(id);
  };
  const timeouts = [];
  const intervals = [];
  let nextTimerId = 1;
  t.mock.method(globalThis, "setTimeout", (fn, delay) => {
    const id = nextTimerId++;
    timeouts.push({ id, fn, delay, cleared: false });
    return id;
  });
  t.mock.method(globalThis, "clearTimeout", (id) => {
    const entry = timeouts.find((x) => x.id === id);
    if (entry) entry.cleared = true;
  });
  t.mock.method(globalThis, "setInterval", (fn, delay) => {
    const id = nextTimerId++;
    intervals.push({ id, fn, delay, cleared: false });
    return id;
  });
  t.mock.method(globalThis, "clearInterval", (id) => {
    const entry = intervals.find((x) => x.id === id);
    if (entry) entry.cleared = true;
  });

  let conversation = { id: "a", bot_id: "a", busy: true, messages: [{ id: "m1" }], active_replies: ["r1"] };
  let failConversation = false;
  const pinned = {
    readPairing: async () => ({
      record: JSON.stringify({
        origin: "https://mock.test",
        trust: "sha256/" + Buffer.alloc(32).toString("base64"),
        token: "a".repeat(64),
        tailcat: "tcTest",
      }),
    }),
    async request({ path }) {
      if (path === "/api/directory") {
        return { status: 200, text: JSON.stringify({ bots: [{ id: "a" }], rooms: [] }) };
      }
      if (failConversation) {
        return { status: 502, text: JSON.stringify({ error: "bad gateway" }) };
      }
      return { status: 200, text: JSON.stringify(conversation), etag: JSON.stringify(conversation) };
    },
  };

  globalThis.window = {
    addEventListener() {},
    Capacitor: { isNativePlatform: () => true, Plugins: { PinnedHttp: pinned } },
  };
  globalThis.document = {
    hidden: false,
    documentElement: { dataset: {}, toggleAttribute() {}, removeAttribute() {} },
    getElementById: get,
    querySelector: get,
    addEventListener() {},
  };
  const storage = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    value: { getItem: () => null, removeItem() {} },
  });
  t.after(() => {
    for (const entry of timeouts) entry.cleared = true;
    for (const entry of intervals) entry.cleared = true;
    delete globalThis.window;
    delete globalThis.document;
    if (storage) Object.defineProperty(globalThis, "localStorage", storage);
    else delete globalThis.localStorage;
  });

  const { startClient, clientCall } = await import("../web/client.js?non401Fallback");
  const activeTimeouts = () => timeouts.filter((x) => !x.cleared);
  const lastTimeout = () => activeTimeouts().at(-1);

  await startClient(() => clientCall("State"));
  assert.equal(activeTimeouts().length, 1, "active conversation starts on 180ms fast poll");
  assert.equal(lastTimeout().delay, 180);

  // A 502 during active streaming must stop fast polling and fall back to the 1500ms interval.
  failConversation = true;
  const errTick = lastTimeout();
  errTick.cleared = true;
  await errTick.fn();
  assert.equal(activeTimeouts().length, 0, "non-401 error must stop 180ms fast polling");
  assert.equal(get("status").hidden, false);
  assert.equal(get("status").textContent, "bad gateway");

  // When the base 1500ms interval recovers and receives an active conversation, fast polling resumes.
  failConversation = false;
  intervals[0].fn();
  await new Promise((r) => setImmediate(r));
  assert.equal(activeTimeouts().length, 1, "recovery via base interval must resume 180ms fast polling");
  assert.equal(lastTimeout().delay, 180);
});
