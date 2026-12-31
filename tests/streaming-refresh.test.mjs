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

test("web/client.js uses native SSE streaming on mobile with 50ms render throttle, lifecycle cleanup, and 404 fallback", async (t) => {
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

  const openedStreams = [];
  const closedStreams = [];
  let restConversationCalls = 0;
  const pinned = {
    readPairing: async () => ({
      record: JSON.stringify({
        origin: "https://mock.test",
        trust: "sha256/" + Buffer.alloc(32).toString("base64"),
        token: "a".repeat(64),
        tailcat: "tcStream",
      }),
    }),
    savePairing: async () => {},
    async request({ path }) {
      if (path === "/api/directory") {
        return { status: 200, text: JSON.stringify({ bots: [{ id: "a", name: "A" }, { id: "b", name: "B" }], rooms: [] }) };
      }
      if (path.startsWith("/api/conversation?")) {
        restConversationCalls++;
        return { status: 200, text: JSON.stringify({ id: "b", bot_id: "b", busy: false, messages: [{ id: "m-rest", text: "fallback" }] }), etag: "fb" };
      }
      return { status: 200, text: JSON.stringify({}) };
    },
    openStream(args, cb) {
      openedStreams.push({ args, cb });
    },
    closeStream({ id }) {
      closedStreams.push(id);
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

  const { startClient, clientCall } = await import("../web/client.js?nativeSSE");
  const states = [];
  const refresh = async () => {
    const s = await clientCall("State");
    if (s) states.push(s);
  };
  const activeTimeouts = () => timeouts.filter((x) => !x.cleared);

  const startPromise = startClient(refresh);
  // Wait for /api/directory and openStream to be invoked.
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(openedStreams.length, 1, "should open one native SSE stream");
  assert.equal(restConversationCalls, 0, "should not poll GET /api/conversation when SSE is active");
  const s1 = openedStreams[0];
  assert.match(s1.args.path, /^\/api\/conversation\/events\?scope=thread&id=a&bot=a$/);

  s1.cb({ id: s1.args.id, kind: "open", status: 200 });
  s1.cb({
    id: s1.args.id,
    kind: "event",
    event: "snapshot",
    data: JSON.stringify({ id: "a", bot_id: "a", busy: false, messages: [{ id: "m0", role: "user", text: "hi" }] }),
  });
  await startPromise;
  assert.equal(states.length, 1);
  assert.equal(states[0].conversation.messages.length, 1);

  // Rapid streaming updates fold phase, timing, and text deltas into one 50ms render timer.
  s1.cb({
    id: s1.args.id,
    kind: "event",
    event: "update",
    data: JSON.stringify({
      run_id: "r1",
      busy: true,
      running: 1,
      queued: 0,
      phase: "tool",
      active_since: "2026-12-31T02:00:00Z",
      elapsed_ms: 1200,
      reply: { id: "r1", bot_id: "a", role: "assistant", text: "" },
    }),
  });
  s1.cb({
    id: s1.args.id,
    kind: "event",
    event: "update",
    data: JSON.stringify({
      run_id: "r1",
      busy: true,
      running: 1,
      queued: 0,
      phase: "responding",
      active_since: "2026-12-31T02:00:00Z",
      elapsed_ms: 2100,
      reply_id: "r1",
      reply_delta: "你",
    }),
  });
  s1.cb({
    id: s1.args.id,
    kind: "event",
    event: "update",
    data: JSON.stringify({ run_id: "r1", busy: true, running: 1, queued: 0, phase: "responding", reply_id: "r1", reply_delta: "好" }),
  });
  s1.cb({
    id: s1.args.id,
    kind: "event",
    event: "update",
    data: JSON.stringify({ run_id: "r1", busy: true, running: 1, queued: 0, phase: "responding", reply_id: "r1", reply_delta: "！" }),
  });
  assert.equal(activeTimeouts().length, 1, "rapid deltas should coalesce into one 50ms render timer");
  assert.equal(activeTimeouts()[0].delay, 50);
  const renderTimer = activeTimeouts()[0];
  renderTimer.cleared = true;
  renderTimer.fn();
  await new Promise((r) => setImmediate(r));
  assert.equal(restConversationCalls, 0, "streaming render reads memory with zero REST polls");
  assert.equal(states.at(-1).conversation.messages.at(-1).text, "你好！");
  assert.deepEqual(states.at(-1).conversation.active_replies, ["r1"]);
  assert.equal(states.at(-1).conversation.phase, "responding");
  assert.equal(states.at(-1).conversation.active_since, "2026-12-31T02:00:00Z");
  assert.equal(states.at(-1).conversation.elapsed_ms, 2100);

  // Base 1500ms interval does not poll /api/conversation while stream is live.
  intervals[0].fn();
  await new Promise((r) => setImmediate(r));
  assert.equal(restConversationCalls, 0);

  // Hiding the document closes the SSE stream; returning to visible reopens it.
  document.hidden = true;
  docListeners.get("visibilitychange")?.();
  assert.ok(closedStreams.includes(s1.args.id), "hiding document must close active stream");
  document.hidden = false;
  docListeners.get("visibilitychange")?.();
  assert.equal(openedStreams.length, 2, "becoming visible reopens SSE stream");
  const s2 = openedStreams[1];
  s2.cb({ id: s2.args.id, kind: "open", status: 200 });
  s2.cb({ id: s2.args.id, kind: "event", event: "snapshot", data: JSON.stringify({ id: "a", bot_id: "a", busy: false, messages: [{ id: "r1", text: "你好！" }] }) });
  await new Promise((r) => setImmediate(r));

  // Transient disconnect schedules exponential backoff reconnect.
  s2.cb({ id: s2.args.id, kind: "close", error: "连接已断开" });
  assert.equal(get("status").hidden, false);
  assert.equal(get("status").textContent, "连接已断开");
  assert.equal(activeTimeouts().length, 1);
  assert.equal(activeTimeouts()[0].delay, 500, "first reconnect uses 500ms backoff");
  const reconnectTimer = activeTimeouts()[0];
  reconnectTimer.cleared = true;
  reconnectTimer.fn();
  assert.equal(openedStreams.length, 3);
  const s3 = openedStreams[2];

  // Selecting chat b closes s3 and ignores any late events from s3; if server returns 404, falls back to REST polling.
  await clientCall("Action", { kind: "select", scope: "thread", id: "b" });
  assert.ok(closedStreams.includes(s3.args.id), "selecting another chat must close previous stream");
  s3.cb({ id: s3.args.id, kind: "event", event: "update", data: JSON.stringify({ reply_id: "r1", reply_delta: "stale" }) });
  const selectRefresh = refresh();
  await new Promise((r) => setImmediate(r));
  assert.equal(openedStreams.length, 4);
  const s4 = openedStreams[3];
  s4.cb({ id: s4.args.id, kind: "open", status: 404 });
  s4.cb({ id: s4.args.id, kind: "close" });
  await selectRefresh;
  assert.equal(restConversationCalls, 1, "404 on SSE endpoint must automatically fall back to REST /api/conversation");
  assert.equal(states.at(-1).conversation.messages[0].text, "fallback");
});

test("web/client.js streams paired browser SSE over fetch ReadableStream with split UTF-8 chunks", async (t) => {
  const elements = new Map();
  const get = (id) => {
    if (!elements.has(id)) {
      elements.set(id, { querySelector: get, setAttribute() {}, removeAttribute() {}, hidden: false, textContent: "" });
    }
    return elements.get(id);
  };
  const timeouts = [];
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
  t.mock.method(globalThis, "setInterval", () => 999);

  let streamController = null;
  let aborted = false;
  const origFetch = globalThis.fetch;
  globalThis.fetch = async (path, init) => {
    if (path === "/api/directory") {
      return {
        status: 200,
        headers: new Headers(),
        json: async () => ({ bots: [{ id: "a", name: "A" }], rooms: [] }),
      };
    }
    if (path === "/logout") {
      return { status: 200, headers: new Headers(), json: async () => ({}) };
    }
    assert.match(path, /^\/api\/conversation\/events\?/);
    init.signal.addEventListener("abort", () => { aborted = true; });
    const body = new ReadableStream({
      start(controller) {
        streamController = controller;
      },
    });
    return {
      status: 200,
      headers: new Headers({ "content-type": "text/event-stream; charset=utf-8" }),
      body,
    };
  };

  globalThis.window = { addEventListener() {} };
  globalThis.document = {
    hidden: false,
    documentElement: { dataset: {}, toggleAttribute() {}, removeAttribute() {} },
    getElementById: get,
    querySelector: get,
    addEventListener() {},
  };
  const locationDesc = Object.getOwnPropertyDescriptor(globalThis, "location");
  Object.defineProperty(globalThis, "location", {
    configurable: true,
    value: { origin: "https://chat.example", reload() {} },
  });
  t.after(() => {
    globalThis.fetch = origFetch;
    for (const entry of timeouts) entry.cleared = true;
    delete globalThis.window;
    delete globalThis.document;
    if (locationDesc) Object.defineProperty(globalThis, "location", locationDesc);
    else delete globalThis.location;
  });

  const { startClient, clientCall } = await import("../web/client.js?browserSSE");
  const states = [];
  const refresh = async () => {
    const s = await clientCall("State");
    if (s) states.push(s);
  };

  const startPromise = startClient(refresh);
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.ok(streamController, "browser client should open fetch SSE stream");

  const enc = new TextEncoder();
  const payload =
    `: heartbeat\r\n` +
    `event: snapshot\r\ndata: ${JSON.stringify({ id: "a", bot_id: "a", busy: true, active_replies: ["r1"], messages: [{ id: "r1", role: "assistant", text: "" }] })}\r\n\r\n` +
    `event: update\ndata: ${JSON.stringify({ run_id: "r1", busy: true, running: 1, queued: 0, reply_id: "r1", reply_delta: "流式输出" })}\n\n`;
  const bytes = enc.encode(payload);
  // Split right inside a 3-byte UTF-8 Chinese character to verify streaming UTF-8 decoding.
  const splitIdx = bytes.length - 7;
  streamController.enqueue(bytes.subarray(0, splitIdx));
  await startPromise;
  streamController.enqueue(bytes.subarray(splitIdx));
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));

  const renderTimer = timeouts.find((x) => !x.cleared && x.delay === 50);
  assert.ok(renderTimer, "browser SSE delta should schedule 50ms render timer");
  renderTimer.cleared = true;
  renderTimer.fn();
  await new Promise((r) => setImmediate(r));
  assert.equal(states.at(-1).conversation.messages[0].text, "流式输出");

  // Dismiss status works cleanly on paired clients without throwing.
  await clientCall("Action", { kind: "dismiss-status" });

  // Logout aborts the browser SSE stream cleanly.
  await get("client-logout").onclick();
  assert.equal(aborted, true, "logout must abort active browser SSE stream");
});

test("web/client.js SSE works without Promise.withResolvers and surfaces non-200 status errors until recovery", async (t) => {
  const elements = new Map();
  const get = (id) => {
    if (!elements.has(id)) {
      elements.set(id, { querySelector: get, setAttribute() {}, removeAttribute() {}, hidden: false, textContent: "" });
    }
    return elements.get(id);
  };
  const timeouts = [];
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
  t.mock.method(globalThis, "setInterval", () => 999);

  const origWithResolvers = Promise.withResolvers;
  Object.defineProperty(Promise, "withResolvers", { configurable: true, writable: true, value: undefined });

  const openedStreams = [];
  const pinned = {
    readPairing: async () => ({
      record: JSON.stringify({
        origin: "https://mock.test",
        trust: "sha256/" + Buffer.alloc(32).toString("base64"),
        token: "a".repeat(64),
      }),
    }),
    async request({ path }) {
      if (path === "/api/directory") {
        return { status: 200, text: JSON.stringify({ bots: [{ id: "a", name: "A" }], rooms: [] }) };
      }
      return { status: 200, text: JSON.stringify({}) };
    },
    openStream(args, cb) {
      openedStreams.push({ args, cb });
    },
    closeStream() {},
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
    Object.defineProperty(Promise, "withResolvers", { configurable: true, writable: true, value: origWithResolvers });
    for (const entry of timeouts) entry.cleared = true;
    delete globalThis.window;
    delete globalThis.document;
    if (storage) Object.defineProperty(globalThis, "localStorage", storage);
    else delete globalThis.localStorage;
  });

  const { startClient, clientCall } = await import("../web/client.js?compatAndNon200");
  const states = [];
  const refresh = async () => {
    const s = await clientCall("State");
    if (s) states.push(s);
  };
  const activeTimeouts = () => timeouts.filter((x) => !x.cleared);

  const startPromise = startClient(refresh);
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(openedStreams.length, 1, "SSE must open without Promise.withResolvers");

  // 429 with empty errorMsg surfaces a readable limit error and schedules reconnect.
  const s1 = openedStreams[0];
  s1.cb({ id: s1.args.id, kind: "open", status: 429 });
  s1.cb({ id: s1.args.id, kind: "close" });
  await startPromise;
  assert.equal(get("status").hidden, false);
  assert.match(get("status").textContent, /连接数已达上限/);
  assert.equal(activeTimeouts().length, 1);

  // Next retry gets 502 with empty errorMsg and surfaces HTTP 502 status.
  const retry1 = activeTimeouts()[0];
  retry1.cleared = true;
  retry1.fn();
  assert.equal(openedStreams.length, 2);
  const s2 = openedStreams[1];
  s2.cb({ id: s2.args.id, kind: "open", status: 502 });
  s2.cb({ id: s2.args.id, kind: "close" });
  assert.equal(get("status").hidden, false);
  assert.match(get("status").textContent, /HTTP 502/);
  assert.equal(activeTimeouts().length, 1);

  // Recovery snapshot clears status and delivers messages.
  const retry2 = activeTimeouts()[0];
  retry2.cleared = true;
  retry2.fn();
  assert.equal(openedStreams.length, 3);
  const s3 = openedStreams[2];
  s3.cb({ id: s3.args.id, kind: "open", status: 200 });
  s3.cb({
    id: s3.args.id,
    kind: "event",
    event: "snapshot",
    data: JSON.stringify({ id: "a", bot_id: "a", busy: false, messages: [{ id: "m1", text: "recovered" }] }),
  });
  await new Promise((r) => setImmediate(r));
  assert.equal(get("status").hidden, true);
  assert.equal(get("status").textContent, "");
  assert.equal(states.at(-1).conversation.messages[0].text, "recovered");
});

test("web/client.js optimistic send avoids stuck busy when SSE completes before POST returns", async (t) => {
  const elements = new Map();
  const get = (id) => {
    if (!elements.has(id)) {
      elements.set(id, { querySelector: get, setAttribute() {}, removeAttribute() {}, hidden: false, textContent: "" });
    }
    return elements.get(id);
  };
  t.mock.method(globalThis, "setTimeout", () => 1);
  t.mock.method(globalThis, "clearTimeout", () => {});
  t.mock.method(globalThis, "setInterval", () => 999);

  const openedStreams = [];
  let postReply = null;
  const pinned = {
    readPairing: async () => ({
      record: JSON.stringify({
        origin: "https://mock.test",
        trust: "sha256/" + Buffer.alloc(32).toString("base64"),
        token: "a".repeat(64),
      }),
    }),
    async request({ path }) {
      if (path === "/api/directory") {
        return { status: 200, text: JSON.stringify({ bots: [{ id: "a", name: "A" }], rooms: [] }) };
      }
      if (path.startsWith("/api/messages")) {
        return postReply.promise;
      }
      return { status: 200, text: JSON.stringify({}) };
    },
    openStream(args, cb) {
      openedStreams.push({ args, cb });
    },
    closeStream() {},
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
    delete globalThis.window;
    delete globalThis.document;
    if (storage) Object.defineProperty(globalThis, "localStorage", storage);
    else delete globalThis.localStorage;
  });

  const { startClient, clientCall } = await import("../web/client.js?optimisticSendRace");
  const startPromise = startClient(() => clientCall("State"));
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  const stream = openedStreams[0];
  stream.cb({ id: stream.args.id, kind: "open", status: 200 });
  stream.cb({
    id: stream.args.id,
    kind: "event",
    event: "snapshot",
    data: JSON.stringify({ id: "a", bot_id: "a", busy: false, messages: [] }),
  });
  await startPromise;

  // Case 1: Normal send where SSE hasn't delivered u1 yet -> marks busy optimistically.
  postReply = Promise.withResolvers();
  const send1 = clientCall("Action", { kind: "send", scope: "thread", id: "a", text: "hi" });
  postReply.resolve({ status: 200, text: JSON.stringify({ id: "u1" }) });
  await send1;
  const sAfterSend1 = await clientCall("State");
  assert.equal(sAfterSend1.conversation.busy, true);
  assert.equal(sAfterSend1.conversation.phase, "working");

  // Finish turn 1 via snapshot.
  stream.cb({
    id: stream.args.id,
    kind: "event",
    event: "snapshot",
    data: JSON.stringify({ id: "a", bot_id: "a", busy: false, messages: [{ id: "u1", role: "user", text: "hi" }] }),
  });

  // Case 2: Ultra-fast turn finishes over SSE BEFORE POST /api/messages resolves -> must NOT re-latch busy=true.
  postReply = Promise.withResolvers();
  const send2 = clientCall("Action", { kind: "send", scope: "thread", id: "a", text: "fast" });
  stream.cb({
    id: stream.args.id,
    kind: "event",
    event: "snapshot",
    data: JSON.stringify({
      id: "a",
      bot_id: "a",
      busy: false,
      messages: [
        { id: "u1", role: "user", text: "hi" },
        { id: "u2", role: "user", text: "fast" },
        { id: "r2", role: "assistant", text: "done" },
      ],
    }),
  });
  postReply.resolve({ status: 200, text: JSON.stringify({ id: "u2" }) });
  await send2;
  const sAfterSend2 = await clientCall("State");
  assert.equal(sAfterSend2.conversation.busy, false, "already-completed turn must not stay stuck busy");
});
