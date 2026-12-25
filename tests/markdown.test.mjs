import test from "node:test";
import assert from "node:assert/strict";
import { escapeHTML, markdown, htmlDocument, imageMarkup } from "../web/markdown.js";
import { attachmentsHTML, documentPreview } from "../web/chat-media.js";

test("startup uses precomputed Markdown and HTML lookup tables", async () => {
  // Use a fresh module instance and exclude the Node module loader itself.
  const charCodeAt = String.prototype.charCodeAt;
  let runtimeLookup = false;
  try {
    String.prototype.charCodeAt = function (index) {
      if (!runtimeLookup && new Error().stack.includes("/vendor/chat-format.js?startup:")) runtimeLookup = true;
      return charCodeAt.call(this, index);
    };
    await import("../web/vendor/chat-format.js?startup");
  } finally {
    String.prototype.charCodeAt = charCodeAt;
  }
  assert.equal(runtimeLookup, false, "chat-format must not build lookup tables at import time");
});

test("precomputed tables preserve Markdown escapes and HTML entity decoding", () => {
  for (let code = 33; code <= 126; code++) {
    const char = String.fromCharCode(code);
    const expected = /[a-z0-9]/i.test(char) ? "\\" + char : char;
    assert.equal(markdown("A \\" + char + " B").trim(), "<p>A " + escapeHTML(expected) + " B</p>");
  }
  const entities = "A &copy; &amp; &NotEqualTilde; &Afr; &quot;";
  for (const input of [entities, `<p>${entities}</p>`]) {
    assert.equal(markdown(input).trim(), "<p>A © &amp; ≂\u0338 𝔄 &quot;</p>");
  }
});

test("safe inline and block HTML share the message vocabulary", () => {
  const result = markdown('<section><h2>进度</h2><p>已<strong>完成</strong>，<mark>待复核</mark></p></section>');
  assert.match(result, /<h2>进度<\/h2>/);
  assert.match(result, /<mark>待复核<\/mark>/);
  assert.match(markdown('**状态** <sup>2</sup>'), /<strong>状态<\/strong> <sup>2<\/sup>/);
  assert.match(htmlDocument("<!doctype html><html><head><title>标题</title></head><body><p>正文</p></body></html>"), /<p>正文<\/p>/);
  const styled = htmlDocument('<p style="text-align:center; color:#276048; position:fixed; background-image:url(https://example.org/pixel)">标题</p>');
  assert.equal(styled, '<p style="text-align:center;color:#276048">标题</p>');
});

test("message HTML cannot supply app controls or executable attributes", () => {
  const result = markdown('<img src=x onerror="ignore"><button data-copy-code>隐藏</button><b data-save-file="0" id="settings">文本</b>\n\n[bad](javascript:example)\n\n[safe](https://example.com/?q="quoted")');
  assert.doesNotMatch(result, /<img|onerror|data-save-file|data-copy-code|id="settings"|href="javascript:/i);
  assert.match(result, /<b>文本<\/b>/);
  assert.match(result, /href="https:\/\/example\.com\/\?q=%22quoted%22"/);
});

test("unfinished streamed code fences remain escaped code, closed HTML also previews", () => {
  const source = "```html\n<p>示例</p>";
  assert.match(markdown(source), /<pre><code>&lt;p&gt;示例&lt;\/p&gt;<\/code><\/pre>/);
  assert.doesNotMatch(markdown(source), /class="html-preview"/);
  const complete = markdown(source + "\n```");
  assert.match(complete, /class="html-preview"><p>示例<\/p>/);
  assert.match(complete, /查看 HTML 源码/);
  assert.match(complete, /<code>&lt;p&gt;示例&lt;\/p&gt;<\/code>/);
});

test("nested lists, aligned tables, escaped pipes and code are preserved", () => {
  const result = markdown("## Plan\n\n1. **First**\n   - Nested\n\n| Item | Status |\n| --- | ---: |\n| A\\|B | 117 |\n\n```go\nfmt.Println(\"hi\")\n```");
  assert.match(result, /<h2>Plan<\/h2>/);
  assert.match(result, /<ol>[\s\S]*<ul>[\s\S]*Nested/);
  assert.match(result, /<td>A\|B<\/td>/);
  assert.match(result, /<td class="align-right">117<\/td>/);
  assert.match(result, /fmt\.Println\(&quot;hi&quot;\)/);
});

test("math in Chinese prose, tables and multiline display blocks produces native MathML", () => {
  const result = markdown("注意 $N(7)=36<N(6)=45$。\n\n$$\n\\frac{ad}{a-d}=d+m\n$$\n\n| $d$ | $N(d)$ |\n| --- | --- |\n| 1 | 2 |\n\n\\(a_{\\max}\\) 与 \\[x^2\\]");
  assert.equal((result.match(/<math\b/g) || []).length, 6);
  assert.match(result, /<mfrac>/);
  assert.match(result, /<msub>/);
  assert.match(result, /display="block"/);
  assert.match(markdown("等待 $a_"), /等待 \$a_/);
  assert.doesNotMatch(markdown("`$x$`，售价 $5 或 $10，转义 \\$3"), /<math\b/);
  assert.doesNotMatch(markdown("```text\n$$x^2$$\n```"), /<math\b/);
});

test("pictures use local attachments and explicitly loaded web URLs", () => {
  const a = {name: "图.png", mime: "image/png", data: "aGVsbG8="};
  const inlineImages = new Set();
  assert.match(markdown("![说明](图.png)", {attachments:[a], inlineImages}), /<img [^>]*src="data:image\/png;base64,aGVsbG8="[^>]*alt="说明"/);
  assert.equal(attachmentsHTML([a], {inlineImages}), "");
  assert.match(attachmentsHTML([a]), /data-view-image/);
  const url = "https://example.org/image.png";
  const initial = markdown("![示意图](" + url + ")");
  assert.match(initial, /data-load-image=/);
  assert.doesNotMatch(initial, /<img\b/);
  assert.match(imageMarkup(url, "示意图", {loadedImages:new Set([url])}), /referrerpolicy="no-referrer" src="https:/);
  assert.doesNotMatch(imageMarkup("data:image/svg+xml,<svg/>", ""), /<img|<svg/);
});

test("document attachments preview from copies of the original bytes", () => {
  const doc = {name:"记录.MD",mime:"application/octet-stream",data:Buffer.from("# 已完成\n\n$x^2$").toString("base64")};
  assert.match(attachmentsHTML([doc]), /data-document="0"/);
  assert.match(attachmentsHTML([doc]), /data-save-file="0"/);
  assert.match(documentPreview(doc, {}), /<h1>已完成<\/h1>[\s\S]*<msup>/);
  const html = {...doc, name:"清单.html",data:Buffer.from("<ol><li>复核</li></ol>").toString("base64")};
  assert.match(documentPreview(html, {}), /<ol><li>复核<\/li><\/ol>/);
  const long = {...doc,data:Buffer.alloc(200 * 1024, "a").toString("base64")};
  assert.match(documentPreview(long, {}), /已预览前 192 KiB/);
  assert.doesNotMatch(attachmentsHTML([{...doc,name:"附件.pdf"}]), /data-document/);
});
