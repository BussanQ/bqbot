import { escapeHTML as esc } from "./markdown.js";
import { providerPresets } from "./provider-presets.js";

const protocols = [
  ["chat-completions", "OpenAI Chat Completions"],
  ["responses", "OpenAI Responses"],
  ["anthropic-messages", "Anthropic Messages"],
];
const options = pairs => pairs.map(([v, label]) => `<option value="${esc(v)}">${esc(label)}</option>`).join("");
const cleanURL = value => value.trim().replace(/\/+$/, "");
const byPreset = id => providerPresets.find(p => p.id === id) || providerPresets[providerPresets.length - 1];

export function presetForLegacy(legacy) {
  if (!legacy?.base_url) return byPreset("openai");
  return providerPresets.find(p => p.baseURL && cleanURL(p.baseURL) === cleanURL(legacy.base_url)) || byPreset("custom");
}

// A saved key is never read back into an input. Changing its destination requires
// a fresh key, or an explicit switch to an anonymous connection.
export function providerChange(edit, data) {
  const name = data.get("connection_name").trim();
  const preset = data.get("preset"), protocol = data.get("protocol");
  const base_url = cleanURL(data.get("base_url")), model = data.get("model").trim();
  const key = data.get("provider_key") || "";
  const change = {action: "save", id: edit?.id || "", name, preset, protocol, base_url, model};
  if (data.has("clear_key")) change.api_key = "";
  else if (key) change.api_key = key;
  else if (edit?.has_key && (edit.base_url !== base_url || edit.protocol !== protocol || edit.preset !== preset))
    throw new Error("接口已更改，请输入新密钥，或选择免密连接。");
  return change;
}

function bindModelSearch(input, list, getModels) {
  let found = [], selected = -1;
  const hide = () => { list.hidden = true; input.setAttribute("aria-expanded", "false"); input.removeAttribute("aria-activedescendant"); selected = -1; };
  const show = () => {
    const term = input.value.trim().toLowerCase();
    found = getModels().filter(id => id.toLowerCase().includes(term));
    if (!found.length) return hide();
    selected = -1;
    input.removeAttribute("aria-activedescendant");
    list.innerHTML = found.map((id, i) => `<div role="option" id="provider-model-${i}" data-index="${i}" aria-selected="false">${esc(id)}</div>`).join("");
    list.hidden = false; input.setAttribute("aria-expanded", "true");
    const bounds = input.closest(".dialog-content").getBoundingClientRect(), at = input.getBoundingClientRect();
    list.classList.toggle("above", bounds.bottom-at.bottom < list.offsetHeight && at.top-bounds.top > bounds.bottom-at.bottom);
  };
  const choose = index => {
    if (found[index] === undefined) return;
    input.value = found[index];
    hide();
  };
  list.onmousedown = e => e.preventDefault();
  list.onclick = e => { const row = e.target.closest("[data-index]"); if (row) choose(Number(row.dataset.index)); };
  input.onfocus = input.oninput = show;
  input.onblur = hide;
  input.onkeydown = e => {
    if (e.isComposing) return;
    if (e.key === "Escape" && !list.hidden) { e.preventDefault(); e.stopPropagation(); hide(); return; }
    if (e.key === "Enter" && !list.hidden && selected >= 0) { e.preventDefault(); choose(selected); return; }
    if (!["ArrowDown","ArrowUp"].includes(e.key)) return;
    if (list.hidden) show();
    if (!found.length) return;
    e.preventDefault();
    if (selected >= 0) list.children[selected].setAttribute("aria-selected", "false");
    selected = e.key === "ArrowDown" ? (selected + 1) % found.length : (selected <= 0 ? found.length - 1 : selected - 1);
    const row = list.children[selected];
    row.setAttribute("aria-selected", "true"); row.scrollIntoView({block:"nearest"});
    input.setAttribute("aria-activedescendant", row.id);
  };
}

export function bindProviderSettings(root, form, state, {legacy, fromPicker, update, icon}) {
  const hasLegacy = !!(legacy?.base_url || legacy?.api_key_env || legacy?.models?.length || state.environment);
  let busy = false;
  function render(editID = state.active) {
    const profiles = state.profiles || [];
    const current = profiles.find(p => p.id === state.active);
    const edit = profiles.find(p => p.id === editID);
    const migrate = !edit && !profiles.length && hasLegacy;
    let preset = edit ? byPreset(edit.preset) : migrate ? presetForLegacy(legacy) : byPreset("openai");
    const label = current?.name || (hasLegacy ? "原有配置" : "尚未配置");
    const currentModel = current?.model || legacy?.models?.[0] || "";
    root.innerHTML = `<fieldset class="provider-fields" aria-label="bqbot 模型提供商">
      <div class="provider-current"><span class="provider-mark" aria-hidden="true">${icon("bot")}</span>
        <div><small>当前连接</small><div class="provider-summary"><strong>${esc(label)}</strong>${currentModel ? `<span title="${esc(currentModel)}">${esc(currentModel)}</span>` : ""}</div></div>
        ${current ? '<button type="button" class="provider-link" data-fallback>使用原有配置</button>' : ""}</div>
      ${profiles.length ? `<div class="provider-saved"><label class="form-field"><span>已保存的连接</span><select name="connection">${options([["","添加新连接"], ...profiles.map(p => [p.id,p.name+" · "+p.model])])}</select></label>
        ${edit ? `<button type="button" class="secondary" data-new-connection>${icon("plus")}新建连接</button>` : ""}</div>` : ""}
      <div class="provider-pair"><label class="form-field"><span>提供商</span><select name="preset">${options(providerPresets.map(p => [p.id,p.name]))}</select></label>
      <label class="form-field"><span>连接名称</span><input name="connection_name" maxlength="160" required></label></div>
      <div><label class="form-field"><span>API 密钥</span><span class="provider-password"><input name="provider_key" type="password" autocomplete="new-password" autocapitalize="none" spellcheck="false" maxlength="8192" aria-describedby="provider-key-hint" placeholder="${edit?.has_key ? "留空沿用已保存的密钥" : "输入 API 密钥"}"><button type="button" data-eye aria-pressed="false" aria-label="显示输入的密钥" title="显示密钥">${icon("eye")}</button></span></label>
      <div class="provider-key-note"><small>${icon("lock")}<span id="provider-key-hint"></span></small>${edit?.has_key ? '<label><input type="checkbox" name="clear_key"> 改为免密连接</label>' : ""}</div></div>
      <div class="provider-model"><label class="form-field"><span>模型</span><input name="model" role="combobox" aria-autocomplete="list" aria-expanded="false" aria-controls="provider-models" autocomplete="off" spellcheck="false" placeholder="搜索候选模型或输入模型 ID" maxlength="256" required></label><div role="listbox" aria-label="候选模型" id="provider-models" hidden></div></div>
      <details class="provider-interface"><summary>${icon("sliders")}接口设置<span data-protocol-name></span>${icon("chevron")}</summary><div>
        <label class="form-field"><span>API 协议</span><select name="protocol">${options(protocols)}</select></label>
        <label class="form-field"><span>API 基础地址</span><input name="base_url" type="url" spellcheck="false" autocomplete="off" placeholder="https://…" required></label></div></details>
      <p class="form-error provider-error" role="alert" hidden></p>
      <div class="provider-actions">${edit ? '<button type="button" class="provider-remove" data-remove>移除连接</button>' : ""}
      ${fromPicker ? '<button type="button" class="secondary" data-back-agents>返回列表</button>' : ""}
      ${edit && edit.id !== state.active ? '<button type="button" class="secondary" data-use>使用已保存连接</button>' : ""}
      <button type="submit" class="primary">保存并使用</button></div></fieldset>`;
    const field = name => form.elements.namedItem(name);
    const error = root.querySelector(".provider-error"), details = root.querySelector("details");
    const eye = root.querySelector("[data-eye]");
    const key = field("provider_key");
    const notifyError = msg => {
      error.textContent = msg;
      error.hidden = false;
      error.scrollIntoView({ block: "nearest" });
    };
    const reveal = visible => {
      key.type = visible ? "text" : "password";
      eye.innerHTML = icon(visible ? "eyeOff" : "eye");
      eye.title = visible ? "隐藏密钥" : "显示密钥";
      eye.setAttribute("aria-label",visible ? "隐藏输入的密钥" : "显示输入的密钥");
      eye.setAttribute("aria-pressed",String(visible));
    };
    const hint = () => {
      root.querySelector("[data-protocol-name]").textContent = field("protocol").selectedOptions[0]?.textContent || "";
      const same = edit?.base_url === cleanURL(field("base_url").value) && edit.protocol === field("protocol").value && edit.preset === field("preset").value;
      root.querySelector("#provider-key-hint").textContent = edit?.has_key
        ? (field("clear_key").checked ? "保存后移除此连接的密钥。" : same ? "密钥已加密保存，输入新密钥可替换。" : "接口已更改，请输入新密钥或选择免密连接。")
        : "密钥加密保存在 bqbot 数据目录。免密服务可留空。";
    };
    async function change(payload) {
      if (busy) return;
      busy = true;
      const panel = root.querySelector("fieldset");
      const submit = root.querySelector("[type=submit]");
      const selector = form.elements.namedItem("engine");
      panel.disabled = true;
      if (selector) selector.disabled = true;
      error.hidden = true;
      if (payload.action === "save") submit.textContent = "正在保存…";
      try {
        state = await update(payload);
        if (root.isConnected && form.closest("dialog")?.open) { key.value = ""; render(); }
      } catch (e) {
        if (root.isConnected) notifyError(e.message);
      } finally {
        if (selector) selector.disabled = false;
        panel.disabled = false; submit.textContent = "保存并使用"; busy = false;
      }
    }
    if (field("connection")) {
      field("connection").value = edit?.id || "";
      field("connection").onchange = () => render(field("connection").value);
      const add = root.querySelector("[data-new-connection]");
      if (add) add.onclick = () => { render(""); field("preset").focus(); };
    }
    field("preset").value = preset.id;
    field("connection_name").value = edit?.name || preset.name;
    field("protocol").value = edit?.protocol || (migrate ? "chat-completions" : preset.protocol);
    field("base_url").value = edit?.base_url || (migrate && legacy?.base_url) || preset.baseURL;
    field("model").value = edit?.model || (migrate && legacy?.models?.[0]) || "";
    details.open = preset.id === "custom" || field("protocol").value !== preset.protocol || field("base_url").value !== preset.baseURL;
    hint();
    eye.onclick = () => reveal(key.type === "password");
    if (field("clear_key")) field("clear_key").onchange = () => {
      key.value = ""; key.disabled = eye.disabled = field("clear_key").checked; reveal(false); hint();
    };
    field("base_url").oninput = field("protocol").onchange = hint;
    field("base_url").oninvalid = () => { details.open = true; };
    field("preset").onchange = () => {
      preset = byPreset(field("preset").value);
      field("connection_name").value = preset.name;
      field("base_url").value = preset.baseURL; field("protocol").value = preset.protocol;
      field("model").value = key.value = "";
      if (field("clear_key")) field("clear_key").checked = false;
      key.disabled = eye.disabled = false; reveal(false); details.open = preset.id === "custom"; hint();
    };
    bindModelSearch(field("model"), root.querySelector("[role=listbox]"), () => preset.models);
    form.onsubmit = e => {
      e.preventDefault();
      try { void change(providerChange(edit, new FormData(form))); } catch (err) { notifyError(err.message); }
    };
    const fallback = root.querySelector("[data-fallback]"), use = root.querySelector("[data-use]"), remove = root.querySelector("[data-remove]");
    if (fallback) fallback.onclick = () => change({action:"activate", id:""});
    if (use) use.onclick = () => change({action:"activate",id:edit.id});
    if (remove) remove.onclick = () => {
      if (remove.dataset.confirm) return change({action:"remove",id:edit.id});
      remove.dataset.confirm = "yes"; remove.textContent = "确认移除此连接";
    };
  }
  render();
}
