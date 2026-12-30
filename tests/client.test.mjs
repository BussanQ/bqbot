import test from "node:test";
import assert from "node:assert/strict";

function nativeClient(t, plugins, legacyServer = null) {
  const elements = new Map();
  const get = id => {
    if (!elements.has(id)) elements.set(id, {
      querySelector: get, setAttribute() {}, removeAttribute() {},
    });
    return elements.get(id);
  };
  globalThis.window = { addEventListener() {}, Capacitor: { isNativePlatform: () => true, Plugins: plugins } };
  globalThis.document = {
    documentElement: { dataset: {}, toggleAttribute() {}, removeAttribute() {} },
    getElementById: get, querySelector: get, addEventListener() {},
  };
  const storage = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true, value: { getItem: key => key === "bqbot-server" ? legacyServer : null, removeItem() {} },
  });
  t.after(() => {
    delete globalThis.window;
    delete globalThis.document;
    if (storage) Object.defineProperty(globalThis, "localStorage", storage);
    else delete globalThis.localStorage;
  });
  t.mock.method(globalThis, "setInterval", () => {});
  return get;
}

test("the iOS keyboard follows the saved theme and subsequent in-app switches", async t => {
  const styles = [];
  const ready = Promise.withResolvers();
  const get = nativeClient(t, {
    PinnedHttp: { readPairing: async () => undefined },
    Keyboard: {
      setStyle: async ({ style }) => styles.push(style),
      setAccessoryBarVisible: async () => ready.resolve(),
    },
  });
  window.Capacitor.getPlatform = () => "ios";
  localStorage.getItem = key => key === "bqbot-theme" ? "dark" : null;
  document.documentElement.classList = { add() {}, remove() {} };
  globalThis.matchMedia = () => ({ matches: false, addEventListener() {} });
  globalThis.requestAnimationFrame = fn => fn();
  globalThis.MutationObserver = class { observe() {} };
  t.after(() => {
    delete globalThis.matchMedia;
    delete globalThis.requestAnimationFrame;
    delete globalThis.MutationObserver;
  });
  await import("../web/start.js");
  await ready.promise;
  assert.deepEqual(styles, ["DARK"]);
  get("theme").onclick();
  get("theme").onclick();
  assert.deepEqual(styles, ["DARK", "LIGHT", "DARK"]);
});

test("an unpaired iPhone defers the chat UI until pairing succeeds", async t => {
  const get = nativeClient(t, {
    PinnedHttp: { readPairing: async () => undefined, savePairing: async () => {} },
    CapacitorHttp: { request: async () => ({ status: 200, data: { device_token: "a".repeat(64) } }) },
  });
  const { startClient } = await import("../web/client.js?firstRun");
  let refreshes = 0;
  await startClient(async () => { refreshes++; });
  assert.equal(refreshes, 0);
  assert.equal(get("client-error").textContent, "");
  assert.equal(get("client-pair").hidden, false);
  assert.equal(get(".workspace").hidden, true);
  get("client-code").value = "1234567890";
  get("client-server").value = "https://mock.test";
  await get("client-form").onsubmit({ preventDefault() {} });
  assert.equal(refreshes, 1);
  assert.equal(get(".workspace").hidden, false);
});

test("an empty iOS keychain still restores a legacy cookie session", async t => {
  const calls = [];
  const get = nativeClient(t, {
    PinnedHttp: { readPairing: async () => ({}) },
    CapacitorHttp: { request: async ({url}) => {
      calls.push(url);
      return { status: 200, data: { bots: [], rooms: [] } };
    } },
  }, "https://mock.test");
  const { startClient } = await import("../web/client.js?legacy");
  await startClient(async () => { calls.push("refresh"); });
  assert.deepEqual(calls, ["https://mock.test/api/directory", "refresh"]);
  assert.equal(get(".workspace").hidden, false);
  assert.equal(get("client-connecting").hidden, true);
});

test("selecting a paired chat discards a delayed poll without replacing the new history or ETag", async (t) => {
  const stale = Promise.withResolvers();
  const calls = [];
  let directoryReads = 0;
  const bots = [{ id: "a" }, { id: "b" }];
  const reply = (data, etag) => ({ status: 200, text: JSON.stringify(data), etag });
  const pinned = {
    readPairing: async () => ({ record: JSON.stringify({
      origin: "https://mock.test", trust: "sha256/" + Buffer.alloc(32).toString("base64"),
      token: "a".repeat(64), tailcat: "tcTest",
    }) }),
    async request({ path, etag }) {
      if (path === "/api/directory") {
        directoryReads++;
        return reply({ bots, rooms: [{ id: "team" }] });
      }
      const params = new URL(path, "https://mock.test").searchParams;
      const id = params.get("id");
      calls.push([id, etag]);
      if (id === "a" && etag) return stale.promise;
      if (etag) return { status: 304 };
      return reply({ id, bot_id: id, messages: [{ id: "from-" + id }] }, id);
    },
  };
  nativeClient(t, { PinnedHttp: pinned });
  const { startClient, clientCall } = await import("../web/client.js");
  const read = () => clientCall("State");
  await startClient(read);
  const oldPoll = read();
  const afterExpiry = Date.now() + 16000;
  t.mock.method(Date, "now", () => afterExpiry);
  const pending = await clientCall("Action", { kind: "select", id: "b" });
  assert.equal(pending.bot_id, "b");
  assert.equal(pending.loading, true);
  assert.deepEqual(pending.messages, []);
  assert.equal((await read()).conversation.bot_id, "b");
  assert.equal(directoryReads, 1, "switch should not wait for the directory");
  stale.resolve(reply({ id: "a", bot_id: "a", messages: [{ id: "late" }] }, "late"));
  assert.equal(await oldPoll, null);
  assert.deepEqual((await read()).conversation.messages, [{ id: "from-b" }]);
  assert.equal(directoryReads, 2, "the next poll refreshes the stale directory");
  assert.deepEqual(calls, [["a", undefined], ["a", "a"], ["b", undefined], ["b", "b"]]);
  const room = await clientCall("Action", { kind: "select", scope: "room", id: "team" });
  assert.equal(room.id, "room:team");
  assert.equal(room.room_id, "team");
  assert.equal(room.bot_id, "");
});
