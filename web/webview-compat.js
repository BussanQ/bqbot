// iOS 15.0–15.4 can display the app before WebKit supports inert.
export function setInert(element, inactive) {
  element.toggleAttribute("inert", inactive);
  if ("inert" in element) return;
  if (inactive) {
    if (element.contains(document.activeElement)) document.activeElement.blur();
    element.setAttribute("aria-hidden", "true");
  } else {
    element.removeAttribute("aria-hidden");
  }
}

function tabStops(root) {
  return [...root.querySelectorAll("button, input, textarea, select, summary, a[href], [tabindex]")]
    .filter(el => el.tabIndex >= 0 && !el.disabled && !el.closest("[inert]") && el.getClientRects().length);
}

// Limit the fallback to the app's two dialogs. Keep their open/close events,
// focus restoration and Escape handling consistent with native dialogs.
function prepareDialog(dialog) {
  if (typeof dialog.showModal === "function") return;
  const shade = document.createElement("div");
  shade.className = "dialog-shade";
  shade.onclick = () => dialog.click();
  dialog.classList.add("fallback-dialog");
  dialog.setAttribute("role", "dialog");
  dialog.setAttribute("aria-modal", "true");
  dialog.tabIndex = -1;
  if (!("open" in dialog)) {
    Object.defineProperty(dialog, "open", {get: () => dialog.hasAttribute("open")});
  }
  let previous, background;
  dialog.showModal = () => {
    if (dialog.open) return;
    previous = document.activeElement;
    background = [...document.body.children].filter(el => el !== dialog && !el.hidden && !el.hasAttribute("inert"));
    for (const el of background) setInert(el, true);
    dialog.before(shade);
    dialog.setAttribute("open", "");
    (tabStops(dialog)[0] || dialog).focus({preventScroll: true});
  };
  dialog.close = () => {
    if (!dialog.open) return;
    dialog.removeAttribute("open");
    shade.remove();
    for (const el of background) setInert(el, false);
    previous?.focus({preventScroll: true});
    previous = background = null;
    dialog.dispatchEvent(new Event("close"));
  };
}

export function installWebViewFallbacks() {
  for (const dialog of document.querySelectorAll("dialog")) prepareDialog(dialog);
  const nativeInert = "inert" in HTMLElement.prototype;
  if (nativeInert && !document.querySelector(".fallback-dialog")) return;

  if (!nativeInert) {
    document.addEventListener("focus", event => {
      if (!event.target.closest("[inert]")) return;
      event.target.blur();
      if (!event.relatedTarget?.closest("[inert]")) event.relatedTarget?.focus({preventScroll: true});
    }, true);
  }
  window.addEventListener("keydown", event => {
    if (event.defaultPrevented) return;
    const dialog = document.querySelector(".fallback-dialog[open]:not([inert])");
    if (event.key === "Escape" && dialog) {
      event.preventDefault();
      if (dialog.dispatchEvent(new Event("cancel", {cancelable: true}))) dialog.close();
    }
    if (event.key !== "Tab" || (!dialog && document.querySelector("dialog[open]"))) return;
    const root = dialog || (document.querySelector(".main-panel[inert]") && document.querySelector(".workspace"));
    if (!root) return;
    const stops = tabStops(root);
    const index = stops.indexOf(document.activeElement);
    if (index === -1 || (event.shiftKey ? index === 0 : index === stops.length - 1)) {
      event.preventDefault();
      stops[event.shiftKey ? stops.length - 1 : 0]?.focus();
    }
  });
}
