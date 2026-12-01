export function watchWorkspace(video, call, botID, ready, fallback, input = null) {
  let peer, channel, session, heartbeat, inputTimer, closing, closed = false;
  const closeSession = (id) => call("stream-close", { bot_id: botID, stream_id: id }).catch(() => {});
  const observer = new MutationObserver(() => { if (!video.isConnected) stop(); });
  observer.observe(video.closest("dialog") || video.parentElement, { childList: true, subtree: true });
  const timeout = setTimeout(() => fail("实时画面连接超时"), 16000);
  function stop() {
    if (closed) return closing;
    closed = true;
    clearInterval(heartbeat);
    clearTimeout(inputTimer);
    input?.detach();
    clearTimeout(timeout);
    observer.disconnect();
    video.onloadeddata = null;
    peer?.close();
    video.srcObject = null;
    if (session) closing = closeSession(session);
    return closing;
  }
  function fail(reason) {
    if (closed) return;
    stop();
    fallback(reason);
  }
  async function start() {
    if (!globalThis.RTCPeerConnection) throw new Error("此 WebView 没有提供 WebRTC");
    peer = new RTCPeerConnection({ iceServers: [] });
    if (input) {
      channel = peer.createDataChannel("desktop-input", { ordered:true });
      inputTimer = setTimeout(() => fail("接管连接超时"), 16000);
      channel.onclose = () => fail("接管已断开");
      channel.onmessage = ({data}) => {
        if (closed) return;
        if (data !== "ready") return fail(data === "busy" ? "桌面正在被操作，请稍后接管" : "无法接管桌面");
        clearTimeout(inputTimer);
        input.attach((event) => {
          if (closed || channel.readyState !== "open") return;
          if (channel.bufferedAmount > 65536) { fail("接管连接拥塞"); return; }
          channel.send(JSON.stringify(event));
        });
      };
    }
    peer.addTransceiver("video", { direction: "recvonly" });
    peer.ontrack = ({ track }) => {
      video.srcObject = new MediaStream([track]);
      video.play().catch((e) => fail(e.message));
    };
    video.onloadeddata = () => { clearTimeout(timeout); if (!closed) ready(); };
    peer.onconnectionstatechange = () => {
      if (peer.connectionState === "failed" || peer.connectionState === "closed") fail("实时画面已断开");
    };
    await peer.setLocalDescription(await peer.createOffer());
    if (peer.iceGatheringState !== "complete") {
      await new Promise((resolve) => {
        const finish = () => {
          clearTimeout(limit);
          peer.removeEventListener("icegatheringstatechange", gathered);
          resolve();
        };
        const gathered = () => { if (peer.iceGatheringState === "complete") finish(); };
        const limit = setTimeout(finish, 1500);
        peer.addEventListener("icegatheringstatechange", gathered);
        gathered();
      });
    }
    if (closed) return;
    const answer = await call("stream-open", { bot_id: botID, sdp: peer.localDescription.sdp, confirmed: !!input });
    if (closed) { closeSession(answer.id); return; }
    session = answer.id;
    if (input && !answer.control) throw new Error("请更新远程 Workspace Bridge 以使用接管");
    await peer.setRemoteDescription({ type: "answer", sdp: answer.sdp });
    if (closed) return;
    heartbeat = setInterval(() => {
      call("stream-renew", { bot_id: botID, stream_id: session }).catch((e) => fail(e.message));
    }, 7000);
  }
  start().catch((e) => fail(e.message));
  return stop;
}

export function workspaceControls(field) {
  const chooser = (label, name, hint) => `<label class="form-field"><span>${label}</span><select name="${name}"><option value="">${hint}</option></select></label>`;
  return `<details class="workspace-tools"><summary>浏览器与辅助功能</summary>
    ${chooser("浏览器标签页","target","当前标签页")}
    <div class="tool-buttons"><button type="button" class="secondary" data-ws="browser_tabs">刷新标签页</button>
    <button type="button" class="secondary" data-ws="browser_read">读取网页</button></div>
    ${field("网页地址", "url", "", { placeholder: "https://…" })}<button type="button" class="secondary" data-ws="browser_open">打开网页</button>
    ${chooser("网页元素","selector","请先读取网页")}
    ${field("填写内容", "fill", "")}
    <div data-ws-file hidden>${field("工作区文件名", "path", "", {placeholder:"例如 报表.csv"})}
      <button type="button" class="secondary" data-ws="browser_upload">上传到网页</button></div>
    <details><summary>操作后核验</summary>
      ${field("核验方式", "expect-kind", "", {select:[["","仅观察页面"],["text","出现文本"],["selector","元素可见"],["url","网址完全匹配"]]})}
      ${field("预期结果", "expect-value", "")}</details>
    <label class="form-field" data-ws-options hidden><span>可选项</span><select name="option"></select><small class="form-help" hidden>仅显示部分选项</small></label>
    <div class="tool-buttons"><button type="button" class="secondary" data-ws="browser_click">点击元素</button>
    <button type="button" class="secondary" data-ws="browser_fill">填写元素</button>
    <button type="button" class="secondary" data-ws="browser_select" hidden>选择选项</button></div>
    ${chooser("桌面控件","ref","请先读取辅助功能树")}
    <div class="tool-buttons"><button type="button" class="secondary" data-ws="gui_tree">读取辅助功能树</button>
    <button type="button" class="secondary" data-ws="gui_invoke">激活控件</button></div>
    <pre class="tool-output" data-ws-result hidden></pre></details>`;
}

export function workspaceCommand(kind, panel) {
  const value = (name) => panel.querySelector(`[name="${name}"]`).value;
  const action = { kind };
  if (kind.startsWith("browser_") && kind !== "browser_tabs") action.target = value("target");
  if (kind === "browser_open") action.url = value("url");
  if (["browser_click", "browser_fill", "browser_select", "browser_upload"].includes(kind)) {
    action.selector = value("selector");
    if (!action.selector) throw new Error("请先读取网页并选择元素");
  }
  if (["browser_click","browser_fill","browser_select","browser_upload","browser_open"].includes(kind)) {
    const check = panel.querySelector('[name="expect-kind"]')?.value;
    if (check) {
      const expected = value("expect-value");
      if (!expected.trim()) throw new Error("请输入预期结果");
      action.expect = {kind: check, value: expected};
    }
  }
  if (kind === "browser_upload") action.path = value("path");
  if (kind === "browser_fill") action.text = value("fill");
  if (kind === "browser_select") {
    const choice = panel.querySelector('[name="option"]').selectedOptions[0];
    if (!choice || choice.disabled) throw new Error("请先选择可用的选项");
    action.option = choice.value;
  }
  if (kind === "gui_invoke") action.ref = value("ref");
  if (kind === "gui_invoke" && !action.ref) throw new Error("请先读取辅助功能树并选择控件");
  return action;
}

function syncBrowserOptions(panel) {
  const item = panel.querySelector('[name="selector"]').selectedOptions[0]?.pageItem;
  const field = panel.querySelector("[data-ws-options]");
  const hasChoices = Array.isArray(item?.options);
  field.hidden = !hasChoices;
  const file = item?.kind === "file", manual = !!item?.requiresTakeover;
  const upload = panel.querySelector("[data-ws-file]");
  if (upload) upload.hidden = !file;
  const apply = panel.querySelector('[data-ws="browser_select"]');
  apply.hidden = !hasChoices;
  panel.querySelector('[name="fill"]').closest("label").hidden = hasChoices || file || manual;
  panel.querySelector('[data-ws="browser_fill"]').hidden = hasChoices || file || manual;
  const choices = field.querySelector("select");
  choices.replaceChildren(...(item?.options || []).map((o) => {
    const opt = new Option(o.label || o.value, o.value, o.selected, o.selected);
    opt.disabled = o.disabled;
    return opt;
  }));
  choices.disabled = apply.disabled = !!item?.disabled || !Array.from(choices.options).some(o => !o.disabled);
  field.querySelector("small").hidden = !item?.moreOptions;
}

export function bindBrowserFields(panel) {
  const elements = panel.querySelector('[name="selector"]');
  elements.onchange = () => syncBrowserOptions(panel);
  panel.querySelector('[name="target"]').onchange = () => {
    elements.replaceChildren(new Option("请先读取网页", ""));
    syncBrowserOptions(panel);
    panel.querySelector("[data-ws-result]").hidden = true;
  };
}

export function showWorkspaceResult(panel, kind, text) {
  const output = panel.querySelector("[data-ws-result]");
  const populate = (name, items, empty) => {
    const select = panel.querySelector(`[name="${name}"]`);
    const old = select.value;
    select.replaceChildren(new Option(empty, ""), ...items.map(([label, value, item]) => {
      const opt = new Option(label, value);
      opt.pageItem = item;
      opt.disabled = !!item?.disabled;
      return opt;
    }));
    if (items.some(([, value, item]) => value === old && !item?.disabled)) select.value = old;
    if (name === "selector") syncBrowserOptions(panel);
    if (name === "target" && select.value !== old) select.onchange();
  };
  let description = text;
  if (kind === "browser_tabs") {
    const tabs = JSON.parse(text);
    populate("target", tabs.map((t) => [t.title || t.url, t.id]), "当前标签页");
    description = `共 ${tabs.length} 个标签页`;
  } else if (kind === "browser_read") {
    const page = JSON.parse(text);
    const tabs = panel.querySelector('[name="target"]');
    if (page.target && tabs && !tabs.value) {
      if (!Array.from(tabs.options).some(o => o.value === page.target)) tabs.add(new Option(page.title || page.url, page.target));
      tabs.value = page.target;
    }
    populate("selector", page.items.map((el) => [el.requiresTakeover ? (el.label || el.kind) + " · 请接管电脑填写" : el.label || el.selector, el.selector, el]), "选择网页元素");
    description = [page.title, page.text].filter(Boolean).join("\n");
  } else if (kind === "gui_tree") {
    const tree = JSON.parse(text);
    populate("ref", tree.filter((n) => n.invokable).map((n) => [[n.name, n.role].filter(Boolean).join(" · "), n.ref]), "选择桌面控件");
    description = tree.filter((n) => n.name).map((n) => `${n.role} · ${n.name}`).join("\n");
  } else if (kind.startsWith("browser_")) {
    if (kind === "browser_open") populate("selector", [], "请先读取网页");
    let result;
    try { result = JSON.parse(text); } catch { result = {}; }
    const state = result.observation || {};
    const label = result.status === "unconfirmed" ? "未确认，请读取网页核对结果" :
      result.verified ? (result.selected ? `已选中「${result.selected}」` : "核验通过") : "已发送操作，请核对页面";
    description = [label, result.reason, ...(state.alerts || []), state.evidence && !state.text?.includes(state.evidence) ? state.evidence : "", state.url, state.text].filter(Boolean).join("\n");
  }
  output.textContent = description || "操作已完成";
  output.hidden = false;
}
