import test from "node:test";
import assert from "node:assert/strict";
import { canNativeStream, httpsOrigin, loadPairedHost, nativeRequest, openNativeStream, pairingCandidate, parsePairingOffer, savePairedHost, withMobileRoute } from "../web/pairing.js";

const trust = "sha256/" + Buffer.alloc(32, 7).toString("base64");
const offer = { bqbot_pair: 1, origin: "https://192.168.20.1:8801", code: "1234567890", trust };

test("offers require an explicit trust mode, a valid HTTPS origin and a ten-digit code", () => {
  const { bqbot_pair, ...expected } = offer;
  assert.deepEqual(parsePairingOffer(JSON.stringify(offer)), expected);
  assert.equal(httpsOrigin("https://[fd00::1]:8801/"), "https://[fd00::1]:8801");
  assert.equal(parsePairingOffer(JSON.stringify({ ...offer, trust: "system" })).trust, "system");
  for (const invalid of [
    { bqbot_pair: 2 }, { trust: undefined }, { trust: "sha256/broken" }, { origin: "http://localhost" },
    { origin: "https://user:pw@example.com" }, { origin: "https://example.com/path" }, { code: 1234567890 },
    { code: "123" },
  ]) assert.throws(() => parsePairingOffer(JSON.stringify({ ...offer, ...invalid })));
});

test("pairing a candidate never reuses a previous bearer or downgrades an existing pin", () => {
  const saved = { origin: offer.origin, trust, token: "a".repeat(64) };
  assert.deepEqual(pairingCandidate(offer, saved), { origin: offer.origin, trust, token: "" });
  assert.throws(() => pairingCandidate({ ...offer, trust: "system" }, saved));
});

test("an empty iOS keychain is distinct from failed or corrupt pairing reads", async () => {
  const read = readPairing => loadPairedHost({ PinnedHttp: { readPairing } });
  for (const result of [undefined, null, {}, { record: null }]) {
    assert.equal(await read(async () => result), null);
  }
  await assert.rejects(read(async () => { throw Error("keychain locked"); }), /keychain locked/);
  for (const record of ["", "broken", "null", "{}"]) {
    await assert.rejects(read(async () => ({ record })));
  }
});

test("restored sessions send the saved pin on requests and never retry over system trust", async () => {
  const saved = { origin: offer.origin, trust, token: "b".repeat(64) };
  let stored, count = 0;
  const plugins = {
    PinnedHttp: {
      readPairing: async () => ({ record: stored }),
      savePairing: async ({ record }) => { stored = record; },
      request: async args => {
        count++;
        assert.equal(args.pin, saved.trust);
        assert.equal(args.token, saved.token);
        assert.equal(args.etag, '"rev"');
        throw Error("pin rejected");
      },
    },
    CapacitorHttp: { request: () => assert.fail("system trust fallback") },
  };
  assert.equal(await loadPairedHost(plugins), null);
  await savePairedHost(plugins, saved);
  const restored = await loadPairedHost(plugins);
  assert.deepEqual(restored, saved);
  await assert.rejects(nativeRequest(plugins, restored, "/api/conversation", undefined, '"rev"'), /pin rejected/);
  assert.equal(count, 1);
});

test("system-trusted HTTPS proxies continue to pair without a LAN authority", async () => {
  const host = { origin: "https://chat.example", trust: "system", token: "" };
  const plugins = { CapacitorHttp: { request: async args => {
    assert.equal(args.url, host.origin + "/pair");
    assert.equal(args.disableRedirects, true);
    assert.equal(args.headers.Authorization, undefined);
    return { status: 200, headers: {}, data: { ok: true } };
  } } };
  const result = await nativeRequest(plugins, host, "/pair", { code: offer.code, native: true });
  assert.equal(result.data.ok, true);
});

test("only an authenticated pinned host supplies the route, alongside the original identity", async () => {
  const token = "c".repeat(64), tailcat = "tcSecretFromPinnedResponse";
  const decoded = parsePairingOffer(JSON.stringify({ ...offer, tailcat: "tcInjectedIntoQR" }));
  const candidate = pairingCandidate(decoded, { origin: "", trust: "system" });
  assert.equal(candidate.tailcat, undefined);
  const saved = withMobileRoute({ ...candidate, token }, tailcat);
  let record, last;
  const plugins = { PinnedHttp: {
    savePairing: async data => { record = data.record; },
    readPairing: async () => ({ record }),
    request: async args => { last = args; return { status: 200, text: "{}" }; },
  } };
  await savePairedHost(plugins, saved);
  const restored = await loadPairedHost(plugins);
  await nativeRequest(plugins, restored, "/api/messages", { text: "hello" });
  assert.deepEqual([last.origin, last.pin, last.token, last.tailcat], [offer.origin, trust, token, tailcat]);
  await nativeRequest(plugins, restored, "/pair", { code: offer.code });
  assert.equal(last.tailcat, undefined);
  assert.equal(last.token, undefined);
  for (const peer of [candidate, { ...saved, trust: "system" }])
    assert.throws(() => withMobileRoute(peer, tailcat));
  record = JSON.stringify({ ...saved, tailcat: "https://unpaired.example" });
  await assert.rejects(loadPairedHost(plugins));
});

test("openNativeStream validates trust, forwards SSE events, and stops after close", () => {
  const token = "d".repeat(64), tailcat = "tcStreamRoute";
  assert.equal(canNativeStream({ PinnedHttp: { request() {} } }), false);
  let opened = null;
  let callback = null;
  let closedId = null;
  const plugins = {
    PinnedHttp: {
      openStream(args, cb) {
        opened = args;
        callback = cb;
      },
      closeStream({ id }) {
        closedId = id;
      },
    },
  };
  assert.equal(canNativeStream(plugins), true);

  // Invalid pin must fail before touching the native plugin.
  assert.throws(() =>
    openNativeStream(plugins, { origin: offer.origin, trust: "sha256/invalid", token }, "/api/conversation/events", {}),
  );
  assert.equal(opened, null);

  // Pinned host forwards pin, token, and tailcat.
  const seen = [];
  const handle = openNativeStream(
    plugins,
    { origin: offer.origin, trust, token, tailcat },
    "/api/conversation/events?scope=thread&id=a&bot=a",
    {
      onOpen: (status) => seen.push(["open", status]),
      onEvent: (event, data) => seen.push(["event", event, data]),
      onClose: (err, code) => seen.push(["close", err, code]),
    },
  );
  assert.deepEqual(
    [opened.origin, opened.pin, opened.token, opened.tailcat, opened.path],
    [offer.origin, trust, token, tailcat, "/api/conversation/events?scope=thread&id=a&bot=a"],
  );
  callback({ id: opened.id, kind: "open", status: 200 });
  callback({ id: opened.id, kind: "event", event: "update", data: '{"reply_delta":"hi"}' });
  handle.close();
  assert.equal(closedId, opened.id);
  // Late events after close are ignored.
  callback({ id: opened.id, kind: "event", event: "update", data: '{"reply_delta":"late"}' });
  callback({ id: opened.id, kind: "close", error: "ignored" });
  assert.deepEqual(seen, [
    ["open", 200],
    ["event", "update", '{"reply_delta":"hi"}'],
  ]);

  // System-trusted host sends pin="system" and never passes tailcat.
  opened = null;
  const sysHandle = openNativeStream(
    plugins,
    { origin: "https://chat.example", trust: "system", token, tailcat },
    "/api/conversation/events?scope=thread&id=a&bot=a",
    {},
  );
  assert.equal(opened.pin, "system");
  assert.equal(opened.tailcat, undefined);
  sysHandle.close();
});
