import test from "node:test";
import assert from "node:assert/strict";
import { presetForLegacy, providerChange } from "../web/provider-settings.js";
import { providerPresets } from "../web/provider-presets.js";

test("presets can initialize a legacy endpoint and offer a custom connection", () => {
  assert.equal(presetForLegacy({base_url:"https://api.openai.com/v1/"}).id, "openai");
  assert.equal(presetForLegacy({base_url:"http://localhost:9999/v1"}).id, "custom");
  assert.deepEqual([...new Set(providerPresets.map(p=>p.protocol))].sort(), ["anthropic-messages","chat-completions","responses"]);
});

test("provider form sends a password only on replacement or explicit removal", () => {
  const edit = {id:"one",preset:"custom",protocol:"chat-completions",base_url:"https://one.invalid/v1",has_key:true};
  const form = new FormData();
  for (const [k,v] of Object.entries({connection_name:"工作连接", model:"demo", preset:edit.preset,protocol:edit.protocol,base_url:edit.base_url+"/",provider_key:""})) form.set(k,v);
  assert.ok(!Object.hasOwn(providerChange(edit,form),"api_key"));
  form.set("base_url","https://two.invalid/v1");
  assert.throws(()=>providerChange(edit,form), /接口已更改/);
  form.set("provider_key","new-test-key"); assert.equal(providerChange(edit,form).api_key,"new-test-key");
  form.set("clear_key","on"); assert.equal(providerChange(edit,form).api_key,"");
});
