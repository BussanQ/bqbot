import { escapeHTML as esc, imageData, imageMarkup, htmlDocument, markdown } from "./markdown.js";

const fileType = (a) => /\.(md|markdown)$/i.test(a.name) ? "Markdown" : /\.html?$/i.test(a.name) ? "HTML" : "";
const fileSize = (n) => n >= 1048576 ? (n / 1048576).toFixed(1) + " MiB" : n >= 1024 ? Math.round(n / 1024) + " KiB" : n + " B";
const decodedSize = (data) => Math.floor(data.length * 3 / 4) - (data.endsWith("==") ? 2 : data.endsWith("=") ? 1 : 0);

function gallery(items) {
  const figures = items.map(a => {
    const src = imageData(a);
    return src ? `<figure>${imageMarkup(src, a.name)}<figcaption>${esc(a.name)}</figcaption></figure>` : "";
  }).join("");
  return figures ? `<div class="message-images">${figures}</div>` : "";
}

export function attachmentsHTML(attachments = [], {pending = false, inlineImages} = {}) {
  const files = [], photos = [], screenshots = [];
  attachments.forEach((a, index) => {
    if (a.mime !== "application/octet-stream") {
      if (!inlineImages?.has(a)) (a.name?.startsWith("computer-") ? screenshots : photos).push(a);
      return;
    }
    if (pending) { files.push(`<span class="pending-file">${esc(a.name)}</span>`); return; }
    const format = fileType(a);
    const label = `<span class="file-description"><strong>${esc(a.name)}</strong><small>${fileSize(decodedSize(a.data))}</small></span>`;
    const contents = format
      ? `<details class="chat-document" data-document="${index}"><summary>${label}<span class="file-preview-label">预览 ${format}</span></summary><div class="document-body markdown"></div></details>`
      : label;
    files.push(`<div class="message-file">${contents}<button type="button" class="file-save" data-save-file="${index}" aria-label="保存 ${esc(a.name)}">保存</button></div>`);
  });
  return files.join("") + gallery(photos) + (screenshots.length ? `<details class="computer-screenshots"><summary>电脑截图 · ${screenshots.length} 张</summary>${gallery(screenshots)}</details>` : "");
}

export function documentPreview(a, options) {
  // A large document gets a bounded preview. The native save action retains all bytes.
  const limit = 192 * 1024;
  const data = atob(a.data.slice(0, limit * 4 / 3));
  const bytes = Uint8Array.from(data, c => c.charCodeAt(0));
  const encoding = bytes[0] === 255 && bytes[1] === 254 ? "utf-16le" : bytes[0] === 254 && bytes[1] === 255 ? "utf-16be" : "utf-8";
  const partial = decodedSize(a.data) > limit;
  const text = new TextDecoder(encoding).decode(bytes, {stream: partial});
  const result = fileType(a) === "Markdown" ? markdown(text, options) : htmlDocument(text, options);
  return (result.trim() || '<p class="media-note">无可预览内容</p>') +
    (partial ? '<p class="media-note">已预览前 192 KiB，可保存完整文件。</p>' : "");
}

export function bindChatMedia({messages, pending, viewer, findMessage}) {
  const loadedImages = new Set();
  const picture = viewer.querySelector("img");
  const zoom = viewer.querySelector("[data-image-zoom]");
  function setZoom(full) {
    viewer.classList.toggle("actual-size", full);
    zoom.setAttribute("aria-pressed", String(full));
    zoom.textContent = full ? "适应窗口" : "原始尺寸";
  }
  zoom.onclick = () => setZoom(!viewer.classList.contains("actual-size"));
  viewer.querySelector("[data-close-image]").onclick = () => viewer.close();
  viewer.addEventListener("click", e => { if (e.target === viewer) viewer.close(); });
  viewer.addEventListener("close", () => { picture.removeAttribute("src"); });
  function mediaClick(e) {
    const load = e.target.closest("[data-load-image]");
    if (load) {
      loadedImages.add(load.dataset.loadImage);
      load.outerHTML = imageMarkup(load.dataset.loadImage, load.dataset.imageAlt, {loadedImages});
      return;
    }
    const image = e.target.closest("[data-view-image]")?.querySelector("img");
    if (image) {
      viewer.querySelector("[data-image-name]").textContent = image.alt || "图片";
      picture.alt = image.alt;
      picture.src = image.currentSrc || image.src;
      setZoom(false);
      viewer.showModal();
    }
  }
  for (const root of [messages, pending]) {
    root.addEventListener("click", mediaClick);
    root.addEventListener("error", e => {
      const image = e.target;
      const btn = image.closest?.("[data-view-image]");
      if (!btn || image.tagName !== "IMG") return;
      if (/^https?:\/\//i.test(image.src)) {
        loadedImages.delete(image.src);
        btn.outerHTML = imageMarkup(image.src, image.alt, {loadedImages}).replace("加载图片 ·", "重新加载 ·");
      } else {
        btn.replaceWith(document.createTextNode(`图片无法显示 · ${image.alt}`));
      }
    }, true);
  }
  messages.addEventListener("toggle", e => {
    const details = e.target;
    if (!details.matches?.(".chat-document") || !details.open) return;
    const body = details.querySelector(".document-body");
    if (body.hasChildNodes()) return;
    const m = findMessage(details.closest("[data-id]").dataset.id);
    const a = m?.attachments?.[Number(details.dataset.document)];
    if (!a) return;
    try { body.innerHTML = documentPreview(a, {attachments: m.attachments, loadedImages}); }
    catch { body.textContent = "无法预览此文件，可保存到本机查看。"; }
  }, true);
  return {
    loadedImages,
    reset() { loadedImages.clear(); if (viewer.open) viewer.close(); },
  };
}
