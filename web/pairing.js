// The offer reaches the phone through the desktop screen or an explicit paste.
export function httpsOrigin(value) {
  let url;
  try { url = new URL(value); } catch { /* Report the same guidance for invalid addresses. */ }
  if (!url || url.protocol !== "https:" || url.username || url.password || url.pathname !== "/" || url.search || url.hash)
    throw Error("请输入完整的 HTTPS 服务地址，例如 https://chat.example.com");
  return url.origin;
}

function validTrust(value) {
  return value === "system" || (typeof value === "string" && /^sha256\/[A-Za-z0-9+/]{43}=$/.test(value));
}

// This address includes a shared secret and comes only from the pinned HTTPS response.
export function withMobileRoute(host, address) {
  if (address == null || address === "") return host;
  if (host.trust === "system" || !host.token || typeof address !== "string"
      || address.length > 4096 || !/^tc[A-Za-z0-9_-]+$/.test(address))
    throw Error("主机的跨网连接信息无效。");
  return { ...host, tailcat: address };
}

export function parsePairingOffer(text) {
  const invalid = "请扫描 bqbot 桌面生成的配对二维码，或粘贴完整配对信息。";
  if (typeof text !== "string" || text.length > 4096) throw Error(invalid);
  let offer;
  try { offer = JSON.parse(text); } catch { throw Error(invalid); }
  if (offer?.bqbot_pair !== 1 || typeof offer.code !== "string" || !/^\d{10}$/.test(offer.code)
      || typeof offer.origin !== "string" || !validTrust(offer.trust)) throw Error(invalid);
  return { origin: httpsOrigin(offer.origin), code: offer.code, trust: offer.trust };
}

export async function loadPairedHost(plugins) {
  // Earlier iOS bridges resolve without a payload for an empty keychain.
  const { record } = (await plugins.PinnedHttp.readPairing()) ?? {};
  if (record == null) return null;
  const host = JSON.parse(record);
  if (!host || httpsOrigin(host.origin) !== host.origin || !validTrust(host.trust)
      || typeof host.token !== "string" || (host.token !== "" && !/^[0-9a-f]{64}$/.test(host.token)))
    throw Error("已保存的配对信息无效，请重新扫描电脑上的二维码。");
  return withMobileRoute(host, host.tailcat);
}

export async function savePairedHost(plugins, host) {
  await plugins.PinnedHttp.savePairing({ record: JSON.stringify(host) });
}

// Pairing must authenticate the candidate host before sending a code. Never send an old
// device token to a candidate, or silently switch a pinned origin to system trust.
export function pairingCandidate(offer, remembered) {
  if (offer.trust === "system" && remembered.origin === offer.origin && remembered.trust !== "system")
    throw Error("这台主机已绑定公钥，请扫描其局域网配对二维码。");
  return { origin: offer.origin, trust: offer.trust, token: "" };
}

export function canNativeStream(plugins) {
  return typeof plugins?.PinnedHttp?.openStream === "function" && typeof plugins?.PinnedHttp?.closeStream === "function";
}

let nextNativeStreamId = 1;

export function openNativeStream(plugins, host, path, handlers) {
  if (!canNativeStream(plugins)) throw Error("当前客户端版本不支持原生事件流。");
  if (host.trust !== "system" && !validTrust(host.trust)) {
    throw Error("主机公钥指纹无效，请重新扫码。");
  }
  const id = "s" + nextNativeStreamId++;
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    Promise.resolve(plugins.PinnedHttp.closeStream({ id })).catch(() => {});
  };
  plugins.PinnedHttp.openStream(
    {
      id,
      origin: host.origin,
      pin: host.trust,
      token: host.token || undefined,
      tailcat: host.trust !== "system" && host.token ? host.tailcat : undefined,
      path,
    },
    (msg, err) => {
      if (err) {
        if (!closed) {
          closed = true;
          handlers.onClose?.(err.message || "连接已断开", err.code || "");
        }
        return;
      }
      if (!msg || (msg.id && msg.id !== id)) return;
      if (msg.kind === "open") {
        if (!closed) handlers.onOpen?.(msg.status);
      } else if (msg.kind === "event") {
        if (!closed) handlers.onEvent?.(msg.event || "", msg.data || "");
      } else if (msg.kind === "close") {
        if (!closed) {
          closed = true;
          handlers.onClose?.(msg.error || "", msg.code || "");
        }
      }
    },
  );
  return { close };
}

export async function nativeRequest(plugins, host, path, body, etag) {
  if (host.trust !== "system") {
    if (!validTrust(host.trust)) throw Error("主机公钥指纹无效，请重新扫码。");
    const result = await plugins.PinnedHttp.request({
      origin: host.origin, path, pin: host.trust, token: path !== "/pair" && host.token || undefined,
      tailcat: path !== "/pair" && host.token ? host.tailcat : undefined,
      body: JSON.stringify(body), etag: etag || undefined,
    });
    return { status: result.status, data: result.text ? JSON.parse(result.text) : null, etag: result.etag };
  }
  const headers = { Origin: host.origin };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (host.token) headers.Authorization = "Bearer " + host.token;
  if (etag) headers["If-None-Match"] = etag;
  const result = await plugins.CapacitorHttp.request({
    url: host.origin + path, method: body === undefined ? "GET" : "POST", headers, data: body,
    responseType: "json", disableRedirects: true, connectTimeout: 10000, readTimeout: 45000,
  });
  return { status: result.status, data: result.data, etag: new Headers(result.headers).get("etag") };
}
