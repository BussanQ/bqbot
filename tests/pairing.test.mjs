import test from "node:test";
import assert from "node:assert/strict";
import { httpsOrigin, loadPairedHost, nativeRequest, pairingCandidate, parsePairingOffer, savePairedHost } from "../web/pairing.js";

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
