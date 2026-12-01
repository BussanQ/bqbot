import { MarkdownIt, parseFragment } from "./vendor/chat-format.js";
import { formatMath, mathRules } from "./chat-math.js";

const md = new MarkdownIt({html: true, breaks: true, linkify: false}).use(mathRules);
export const escapeHTML = value => md.utils.escapeHtml(String(value ?? "")).replace(/'/g, "&#39;");

const normalTags = new Set("p div span section article header footer strong b em i del s u mark small sub sup kbd samp var abbr h1 h2 h3 h4 h5 h6 ul ol li dl dt dd blockquote figure figcaption details summary caption thead tbody tfoot tr th td".split(" "));
const skipTags = new Set("script style template head title meta link base iframe frame object embed form input select textarea button video audio canvas noscript plaintext xmp".split(" "));
const attr = (n, key) => n.attrs?.find(a => a.name === key && !a.namespace)?.value || "";
const raster = /^data:image\/(?:png|jpeg|gif|webp);base64,[A-Za-z0-9+/=\s]+$/i;
const color = /^(?:#[\da-f]{3,4}|#[\da-f]{6}|#[\da-f]{8}|[a-z]{1,24}|(?:rgba?|hsla?)\([\d.% ,/+\-]+\))$/i;
const textStyles = new Map([
  ["color", color], ["background-color", color],
  ["text-align", /^(?:left|right|center|start|end|justify)$/],
  ["font-weight", /^(?:normal|bold|[1-9]00)$/],
  ["font-style", /^(?:normal|italic|oblique)$/],
  ["text-decoration", /^(?:none|underline|line-through|overline)$/],
]);

function rawText(node) {
  const parts = [], stack = [node];
  while (stack.length) {
    const n = stack.pop();
    if (n.nodeName === "#text") parts.push(n.value);
    else if (n.childNodes) {
      for (let i = n.childNodes.length - 1; i >= 0; i--) stack.push(n.childNodes[i]);
    }
  }
  return parts.join("");
}

function webURL(value) {
  if (!/^https?:\/\//i.test(value)) return null;
  try {
    const url = new URL(value);
    return url.username || url.password ? null : url;
  } catch { return null; }
}

export function imageData(a) {
  if (!a || !/^image\/(?:png|jpeg|gif|webp)$/.test(a.mime) || !a.data || a.data.length > 12 * 1024 * 1024 || !/^[A-Za-z0-9+/=\s]+$/.test(a.data)) return "";
  return `data:${a.mime};base64,${a.data}`;
}

// Only this renderer emits chat controls. Message attributes never reach the app DOM.
export function imageMarkup(source, alt = "", options = {}) {
  let src = source;
  const url = webURL(src);
  if (!url && !raster.test(src)) {
    let name;
    try { name = decodeURIComponent(src.replace(/^\.\//, "")); } catch { name = ""; }
    const attachment = name && !/[\\/]/.test(name) && options.attachments?.find(a => a.name === name);
    src = imageData(attachment);
    if (!src) return `<span class="missing-image">${escapeHTML(alt || "图片不可用")}</span>`;
    options.inlineImages?.add(attachment);
  }
  const label = escapeHTML(alt || "图片");
  if (url && !options.loadedImages?.has(url.href)) {
    return `<button type="button" class="load-image" data-load-image="${escapeHTML(url.href)}" data-image-alt="${label}"><strong>加载图片 · ${label}</strong><small>${escapeHTML(url.host)}</small></button>`;
  }
  return `<button type="button" class="chat-image" data-view-image aria-label="查看大图 · ${label}"><img loading="lazy" decoding="async" referrerpolicy="no-referrer" src="${escapeHTML(url?.href || src)}" alt="${label}"></button>`;
}

function codeBlock(source, language, preview, options) {
  const code = `<pre><code>${escapeHTML(source)}</code></pre>`;
  const html = preview && options.previews !== false && /^(html|htm)$/i.test(language)
    ? renderFragment(source, {...options, previews: false}).trim() : "";
  const header = `<div class="code-header"><span>${escapeHTML(language || "code")}</span><button type="button" data-copy-code>复制代码</button></div>`;
  return html ? `<div class="code-block html-example">${header}<div class="html-preview">${html}</div><details class="html-source"><summary>查看 HTML 源码</summary>${code}</details></div>`
    : `<div class="code-block">${header}${code}</div>`;
}

function cellSpans(node) {
  let result = "";
  for (const key of ["colspan", "rowspan"]) {
    const value = Number(attr(node, key));
    if (Number.isInteger(value) && value > 1 && value <= 100) result += ` ${key}="${value}"`;
  }
  return result;
}

function presentation(node) {
  const cell = node.tagName === "td" || node.tagName === "th";
  const style = attr(node, "style");
  if (!cell && !style) return "";
  const styles = new Map();
  for (const decl of style.toLowerCase().split(";")) {
    const split = decl.indexOf(":");
    if (split < 1) continue;
    const key = decl.slice(0, split).trim(), value = decl.slice(split + 1).trim();
    if (textStyles.get(key)?.test(value)) styles.set(key, value);
  }
  let result = cell ? cellSpans(node) : "";
  if (cell) {
    const align = styles.get("text-align") || attr(node, "align").toLowerCase();
    if (["left", "center", "right"].includes(align)) {
      result += ` class="align-${align}"`;
      styles.delete("text-align");
    }
  }
  if (styles.size) result += ` style="${[...styles].map(([k,v]) => k + ":" + v).join(";")}"`;
  return result;
}

// Serialize a new, small HTML vocabulary from an inert parse tree. Markdown,
// raw HTML, and attached documents all use this same boundary.
function renderFragment(source, options) {
  const nodes = parseFragment(source).childNodes;
  function render(node, depth) {
    if (node.nodeName === "#text") return escapeHTML(node.value);
    if (depth > 90 || !node.tagName || node.namespaceURI !== "http://www.w3.org/1999/xhtml" || skipTags.has(node.tagName)) return "";
    const tag = node.tagName;
    if (tag === "bq-math") return formatMath(rawText(node), attr(node, "display") === "block", escapeHTML);
    if (tag === "img") return imageMarkup(attr(node, "src"), attr(node, "alt"), options);
    if (tag === "br" || tag === "hr") return `<${tag}>`;
    if (tag === "pre") {
      const child = node.childNodes.find(n => n.tagName === "code");
      const language = attr(child || node, "class").match(/(?:^|\s)language-([^\s]{1,48})/)?.[1] || "";
      return codeBlock(rawText(child || node).replace(/\n$/, ""), language, attr(node, "data-complete") === "yes", options);
    }
    if (tag === "code") return `<code>${escapeHTML(rawText(node))}</code>`;
    const body = node.childNodes.map(n => render(n, depth + 1)).join("");
    if (tag === "a") {
      const url = webURL(attr(node, "href"));
      if (!url) return body;
      // Keep a linked image's zoom control separate from its destination link.
      const link = `<a href="${escapeHTML(url.href)}" rel="noreferrer">`;
      return body.includes("<button ") ? body + link + "打开链接</a>" : link + body + "</a>";
    }
    if (tag === "table") return `<div class="table-wrap" tabindex="0" role="region" aria-label="表格"><table${presentation(node)}>${body}</table></div>`;
    if (!normalTags.has(tag)) return body;
    let attributes = presentation(node);
    if (tag === "ol" && /^-?\d{1,9}$/.test(attr(node, "start"))) attributes += ` start="${attr(node, "start")}"`;
    return `<${tag}${attributes}>${body}</${tag}>`;
  }
  return nodes.map(n => render(n, 0)).join("");
}

// A fence being streamed stays in source view until its closing delimiter arrives.
md.renderer.rules.fence = (tokens, i, _opts, env) => {
  const t = tokens[i];
  const last = env.lines[t.map[1] - 1]?.replace(/^[\s>]*/, "").trimEnd() || "";
  const complete = t.map[1] - t.map[0] > 1 && last.startsWith(t.markup) && [...last].every(c => c === t.markup[0]);
  const lang = t.info.trim().split(/\s+/)[0] || "";
  return `<pre data-complete="${complete ? "yes" : "no"}"><code class="language-${escapeHTML(lang)}">${escapeHTML(t.content)}</code></pre>\n`;
};

export function markdown(text, options = {}) {
  const source = String(text ?? "").replace(/\r\n?/g, "\n");
  return source ? renderFragment(md.render(source, {lines: source.split("\n")}), options) : "";
}

export function inline(text, options = {}) {
  return renderFragment(md.renderInline(String(text ?? ""), {}), options);
}

export function htmlDocument(text, options = {}) {
  return renderFragment(text, {...options, previews: false});
}
