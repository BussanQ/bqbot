import test from "node:test";
import assert from "node:assert/strict";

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
  const element = { querySelector: () => ({}), setAttribute() {}, removeAttribute() {} };
  globalThis.window = { addEventListener() {}, Capacitor: { isNativePlatform: () => true, Plugins: { PinnedHttp: pinned } } };
  globalThis.document = {
    documentElement: { dataset: {}, toggleAttribute() {}, removeAttribute() {} },
    getElementById: () => ({ ...element }), querySelector: () => ({}), addEventListener() {},
  };
  t.after(() => { delete globalThis.window; delete globalThis.document; });
  t.mock.method(globalThis, "setInterval", () => {});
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
