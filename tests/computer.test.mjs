import test from "node:test";
import assert from "node:assert/strict";
import { createComputerUI } from "../web/computer.js";

function setup(items = [], status = {}, engine = "echo") {
  const calls = [], fields = new Map(), nodes = new Map();
  const form = { elements: {}, querySelector: () => ({}) };
  const root = { querySelector: (key) => {
    if (key === "form") return form;
    if (!nodes.has(key)) nodes.set(key, {});
    return nodes.get(key);
  } };
  let html = "", submit;
  globalThis.document = { getElementById: () => root };
  const ui = createComputerUI({
    icon: () => "",
    bridge: async (_, input) => {
      calls.push(input);
      if (input.kind === "computers") return items;
      if (input.kind === "host-status") return status;
      return {};
    },
    openDialog: (_, markup, onSubmit) => {
      html = markup;
      submit = onSubmit;
      form.elements.builtin = { checked: false };
    },
    field: (_, name, value, options) => { fields.set(name, value); form.elements[name] = { value, options }; return ""; },
    dialogActions: () => "", getBots: () => [{ id: "bot", name: "伙伴", engine }],
    notify: () => {}, run: (fn) => fn,
  });
  const click = async (selector, dataset = {}) => {
    const target = { dataset, disabled: false };
    await root.onclick({ target: { closest: (s) => s === selector ? target : null } });
  };
  return { ui, calls, fields, form, nodes, click, get html() { return html; },
    save: (values) => submit(new Map(Object.entries(values))) };
}

test("computer settings and partner summaries identify the same four desktop types", async () => {
  for (const [provider, managed, selected, label] of [
    ["host", false, "host", "本机桌面"],
    ["workspace", true, "local-workspace", "本机 Docker 工作区"],
    ["workspace", false, "workspace", "已有 Linux 工作区（Workspace Bridge）"],
    ["vm", false, "vm", "已有虚拟机（Cua MCP）"],
  ]) {
    const env = setup([{ bot_id: "bot", provider, managed, enabled: true }]);
    await env.ui.home();
    assert.ok(env.html.includes(label));
    assert.equal(await env.ui.summary("bot"), label + " · 已启用");
    await env.ui.configure("bot");
    const field = env.form.elements.provider;
    assert.equal(field.value, selected);
    assert.equal(new Map(field.options.select).get(field.value), label);
  }
});

test("enabling the host desktop needs one selection and keeps its connection local", async () => {
  const env = setup();
  await env.ui.home();
  await env.click("[data-config]", { config: "bot" });
  assert.equal(env.fields.get("provider"), "host");
  assert.equal(env.nodes.get("[data-connection]").hidden, true);
  assert.equal(env.form.elements.url.required, false);
  assert.equal(env.form.elements.token_env.disabled, true);
  assert.doesNotMatch(env.html, /name="host_consent"/);
  await env.save({ provider: "host", enabled: "on", url: "stale", token_env: "STALE" });
  assert.deepEqual(env.calls.at(-1).config, { bot_id: "bot", provider: "host", url: "", token_env: "", enabled: true, host_consent: true });
});

test("only the built-in host describes direct local tools in the existing switch", async () => {
  for (const engine of ["bqbot", "pi"]) {
    const env = setup([], {}, engine);
    await env.ui.configure("bot");
    const label = env.nodes.get("[data-enable-label]");
    assert.equal(label.textContent.includes("Bash"), engine === "bqbot");
    env.form.elements.provider.value = "vm";
    env.form.onchange();
    assert.doesNotMatch(label.textContent, /Bash/);
  }
});

test("legacy local HTTP connections migrate only after explicit selection", async () => {
  const env = setup([{ bot_id: "bot", provider: "host", url: "http://127.0.0.1:8123", token_env: "CUA_TOKEN" }]);
  await env.ui.home();
  await env.click("[data-config]", { config: "bot" });
  assert.equal(env.nodes.get("[data-connection]").hidden, false);
  await env.save({ provider: "host", url: "http://127.0.0.1:8123", token_env: "CUA_TOKEN" });
  assert.equal(env.calls.at(-1).config.url, "http://127.0.0.1:8123");
  env.form.elements.builtin.checked = true;
  env.form.onchange();
  assert.equal(env.nodes.get("[data-connection]").hidden, true);
  await env.save({ provider: "host", builtin: "on" });
  assert.equal(env.calls.at(-1).config.url, "");
  assert.equal(env.calls.at(-1).config.token_env, "");
});

test("host status never requests permissions and restart stops before starting", async () => {
  const env = setup([], { available: true, running: true, version: "0.28.2", permissions: { supported: true, accessibility: true, screen_recording: true } });
  await env.ui.home();
  await env.click("[data-host]");
  assert.equal(env.calls.some((v) => v.kind === "host-permissions"), false);
  assert.match(env.html, /data-host-action="restart"/);
  assert.match(env.html, /data-host-action="stop"/);
  assert.doesNotMatch(env.html, /data-host-action="permissions"/);
  await env.click("[data-host-action]", { hostAction: "restart" });
  assert.deepEqual(env.calls.slice(-3).map((v) => v.kind), ["host-stop", "host-start", "host-status"]);
  await env.click("[data-permission]", { permission: "screen_recording" });
  assert.deepEqual(env.calls.at(-1), { kind: "host-settings", permission: "screen_recording" });
});

test("missing permissions are shown next to their settings and disable startup", async () => {
  const env = setup([], { available: true, permissions: { supported: true, accessibility: true, screen_recording: false } });
  await env.ui.home();
  await env.click("[data-host]");
  assert.match(env.html, /已授权<\/span>\s*<button[^>]*data-permission="accessibility"/);
  assert.match(env.html, /未授权<\/span>\s*<button[^>]*data-permission="screen_recording"/);
  assert.match(env.html, /data-host-action="start" disabled/);
  assert.doesNotMatch(env.html, /data-host-action="stop"/);
  await env.click("[data-host-action]", { hostAction: "permissions" });
  assert.deepEqual(env.calls.slice(-2).map((v) => v.kind), ["host-permissions", "host-status"]);
});

test("unsupported platforms report unavailable and escape diagnostics", async () => {
  const env = setup([], { available: false, error: "<script>failure</script>", permissions: { supported: false } });
  await env.ui.home();
  await env.click("[data-host]");
  assert.match(env.html, /目前仅支持 macOS/);
  assert.doesNotMatch(env.html, /data-host-action="permissions"/);
  assert.match(env.html, /&lt;script&gt;/);
  assert.match(env.html, /data-host-action="start" disabled/);
});

test("local Linux starts without connection fields, remote Bridge retains them", async () => {
  const env = setup();
  await env.ui.configure("bot");
  env.form.elements.provider.value = "local-workspace";
  env.form.elements.enabled = { checked: false };
  env.form.onchange({ target: env.form.elements.provider });
  assert.equal(env.form.elements.enabled.checked, true);
  assert.equal(env.nodes.get("[data-connection]").hidden, true);
  assert.equal(env.form.elements.url.required, false);
  await env.save({ provider: "local-workspace", enabled: "on", url: "stale", token_env: "OLD" });
  assert.deepEqual(env.calls.at(-1).config, { bot_id: "bot", provider: "workspace", managed: true, enabled: true, url: "", token_env: "", host_consent: false });
  env.form.elements.provider.value = "workspace";
  env.form.onchange();
  assert.equal(env.nodes.get("[data-connection]").hidden, false);
  assert.equal(env.form.elements.token_env.required, true);
});

import { desktopPoint, keysym } from "../web/desktop-input.js";

test("contain mapping keeps both desktop edges reachable and skips letterboxes", () => {
  const rect = {left:10, top:20, width:800, height:600};
  assert.deepEqual(desktopPoint(rect,1280,800,10,70), {x:0,y:0});
  assert.deepEqual(desktopPoint(rect,1280,800,809.9,569.9), {x:1279,y:799});
  assert.equal(desktopPoint(rect,1280,800,80,69), null);
  assert.deepEqual(desktopPoint(rect,1280,800,900,700,true), {x:1279,y:799});
  const wide = {left:0,top:0,width:1000,height:400};
  assert.equal(desktopPoint(wide,1280,800,179,30),null);
  assert.deepEqual(desktopPoint(wide,1280,800,180,0),{x:0,y:0});
});
test("keysyms preserve sided modifiers, navigation and printable Unicode", () => {
  assert.equal(keysym("Control",2),0xffe4);
  assert.equal(keysym("ArrowDown"),0xff54);
  assert.equal(keysym("Z"),90);
  assert.equal(keysym("好"),0x1000000+"好".codePointAt(0));
  assert.equal(keysym("Unidentified"),0);
});

import { workspaceCommand, showWorkspaceResult } from "../web/workspace.js";

test("workspace upload carries the chosen file, tab and expected receipt", () => {
  const fields = {target: "second-tab", selector: "#upload", path: "商品.csv", "expect-kind": "text", "expect-value": "已收到文件"};
  const panel = {querySelector: (selector) => ({value: fields[selector.match(/name="([^"]+)"/)[1]]})};
  assert.deepEqual(workspaceCommand("browser_upload", panel), {
    kind: "browser_upload", target: "second-tab", selector: "#upload", path: "商品.csv", expect: {kind: "text", value: "已收到文件"},
  });
  fields["expect-value"] = "";
  assert.throws(() => workspaceCommand("browser_upload", panel), /预期结果/);
});

test("an unconfirmed submission shows site validation and the observed page", () => {
  const output = {hidden: true};
  const panel = {querySelector: () => output};
  showWorkspaceResult(panel, "browser_click", JSON.stringify({
    status:"unconfirmed", verified:false, observation:{alerts:["请输入订单编号"], url:"https://example.test/form", text:"订单表单"},
  }));
  assert.equal(output.hidden, false);
  assert.match(output.textContent, /未确认/);
  assert.match(output.textContent, /请输入订单编号/);
  assert.match(output.textContent, /example\.test\/form/);
});

test("paired computer overview only offers opening enabled computers on mobile", async () => {
  const { computerOverview } = await import("../web/computer.js");
  const bots = [{ id: "a", name: "<bot>" }, { id: "b", name: "B" }, { id: "c", name: "C" }];
  const view = { running: true, permissions: { supported: true, accessibility: true }, assignments: [
    { bot_id: "a", provider: "host", enabled: true },
    { bot_id: "b", provider: "workspace", managed: true, enabled: false },
  ] };
  const render = mobile => computerOverview(bots, view, () => "", mobile);
  assert.doesNotMatch(render(false), /data-phone-open/);
  const html = render(true);
  assert.match(html, /data-phone-open="a"/);
  assert.doesNotMatch(html, /data-phone-open="[bc]"|data-config|data-permission|<bot>/);
  for (const label of ["已授权", "未授权", "尚未配置", "本机 Docker 工作区", "已关闭", "本机桌面"]) assert.ok(html.includes(label));
});
