import { katex } from "./vendor/chat-format.js";

const maxFormula = 12000;
const escaped = (source, position) => {
  let n = 0;
  while (position > 0 && source[--position] === "\\") n++;
  return n % 2 === 1;
};

function inlineMath(state, silent) {
  const {src, pos, posMax} = state;
  const pair = src.slice(pos, pos + 2);
  const open = ["$$", "\\(", "\\["].includes(pair) ? pair : src[pos] === "$" ? "$" : "";
  if (!open || (open === "$" && /\s/.test(src[pos + 1] || " "))) return false;
  const close = open === "\\(" ? "\\)" : open === "\\[" ? "\\]" : open;
  const begin = pos + open.length;
  const limit = Math.min(posMax, begin + maxFormula);
  for (let i = begin; i < limit; i++) {
    if (open === "$" && src[i] === "\n") return false;
    if (!src.startsWith(close, i) || escaped(src, i)) continue;
    if (i === begin || i + close.length > posMax) return false;
    if (open === "$" && (/\s/.test(src[i - 1]) || /\d/.test(src[i + 1] || "") || src[i + 1] === "$")) return false;
    if (!silent) {
      const token = state.push("chat_math", "", 0);
      token.content = src.slice(begin, i);
      token.block = open === "$$" || open === "\\[";
    }
    state.pos = i + close.length;
    return true;
  }
  return false;
}

function blockMath(state, start, end, silent) {
  const lineAt = (n) => state.src.slice(state.bMarks[n] + state.tShift[n], state.eMarks[n]);
  let text = lineAt(start).trimStart();
  const open = text.slice(0, 2);
  if (open !== "$$" && open !== "\\[") return false;
  const close = open === "$$" ? "$$" : "\\]";
  text = text.slice(2);
  const parts = [];
  let size = 0;
  for (let line = start; line < end; line++) {
    if (line > start) {
      if (state.sCount[line] < state.blkIndent && !state.isEmpty(line)) return false;
      text = lineAt(line);
    }
    size += text.length + 1;
    if (size > maxFormula) return false;
    let last = text.indexOf(close);
    while (last >= 0 && escaped(text, last)) last = text.indexOf(close, last + close.length);
    if (last >= 0) {
      if (text.slice(last + close.length).trim()) return false;
      if (silent) return true;
      parts.push(text.slice(0, last));
      const token = state.push("chat_math", "", 0);
      token.map = [start, line + 1];
      token.content = parts.join("\n").trim();
      token.block = true;
      state.line = line + 1;
      return true;
    }
    parts.push(text);
  }
  return false;
}

export function mathRules(md) {
  md.inline.ruler.before("escape", "chat_math", inlineMath);
  md.block.ruler.before("fence", "chat_math", blockMath, {alt: ["paragraph", "blockquote", "list"]});
  md.renderer.rules.chat_math = (tokens, i) => {
    const token = tokens[i];
    return `<bq-math display="${token.block ? "block" : "inline"}">${md.utils.escapeHtml(token.content)}</bq-math>`;
  };
}

export function formatMath(tex, display, escape) {
  const cls = display ? "math-display" : "math-inline";
  if (tex.length <= maxFormula) {
    try {
      const math = katex.renderToString(tex, {
        displayMode: display, output: "mathml", trust: false, strict: "ignore",
        maxExpand: 400, maxSize: 12, throwOnError: true,
      });
      return `<span class="${cls}">${math}</span>`;
    } catch { /* Keep the expression readable while it is incomplete or unsupported. */ }
  }
  return `<code class="math-source">${escape(tex)}</code>`;
}
