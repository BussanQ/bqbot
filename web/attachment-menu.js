// Keep the chat editor as first responder until a source is actually selected.
export function bindAttachmentMenu({ button, menu, draft, enabled, pick }) {
  if (!enabled) {
    button.onclick = () => pick();
    return () => {};
  }

  function close() {
    menu.hidden = true;
    button.setAttribute("aria-expanded", "false");
  }
  button.setAttribute("aria-controls", menu.id);
  close();
  button.onclick = () => {
    menu.hidden = !menu.hidden;
    button.setAttribute("aria-expanded", String(!menu.hidden));
  };
  menu.onclick = (event) => {
    const item = event.target.closest("[data-source]");
    if (!item || button.disabled) return close();
    close();
    pick(item.dataset.source);
  };

  for (const element of [button, menu]) {
    element.addEventListener("mousedown", event => {
      if (document.activeElement === draft) event.preventDefault();
    });
    // WebKit may end editing as part of its synthesized tap. Activate the
    // tapped button directly while the editor still owns the keyboard.
    element.addEventListener("touchend", event => {
      if (document.activeElement !== draft || event.touches.length || event.changedTouches.length !== 1) return;
      const touch = event.changedTouches[0];
      const hit = document.elementFromPoint(touch.clientX, touch.clientY)?.closest("button");
      if (!hit || hit !== event.target.closest("button") || !element.contains(hit)) return;
      event.preventDefault();
      hit.click();
    }, { passive: false });
  }

  document.addEventListener("pointerdown", event => {
    if (!menu.hidden && !button.contains(event.target) && !menu.contains(event.target)) close();
  });
  document.addEventListener("keydown", event => {
    if (event.key === "Escape" && !menu.hidden) {
      if (menu.contains(document.activeElement)) button.focus();
      close();
      event.preventDefault();
    }
  });
  draft.addEventListener("input", close);
  return close;
}
