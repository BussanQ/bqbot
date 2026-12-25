// Keep the select as the form control and keyboard focus target. On touch and
// on older WebViews the platform picker handles selection.
export function installSelectMenus() {
  if (!HTMLElement.prototype.showPopover || !matchMedia("(pointer: fine)").matches) return;
  const menu = document.createElement("div");
  menu.id = "desktop-select-options";
  menu.className = "select-menu";
  menu.setAttribute("popover", "manual");
  menu.setAttribute("role", "listbox");
  let field = null, active = -1, prefix = "", typedAt = 0;
  const observer = new MutationObserver(() => {
    if (field && (!field.isConnected || field.disabled || !field.getClientRects().length ||
      field.options.length !== menu.children.length ||
      [...field.options].some((opt, i) => opt !== menu.children[i].option))) close();
  });

  function close() {
    if (!field) return;
    observer.disconnect();
    for (const attr of ["aria-controls", "aria-expanded", "aria-activedescendant"]) field.removeAttribute(attr);
    field = null;
    if (menu.isConnected && menu.matches(":popover-open")) menu.hidePopover();
    menu.remove();
    prefix = "";
  }
  function highlight(index, scroll = true) {
    if (!field || !menu.children[index] || field.options[index].disabled) return;
    menu.children[active]?.removeAttribute("data-active");
    active = index;
    const row = menu.children[index];
    row.setAttribute("data-active", "");
    field.setAttribute("aria-activedescendant", row.id);
    if (scroll) row.scrollIntoView({ block: "nearest" });
  }
  function open(select) {
    close();
    if (!select.options.length) return;
    field = select;
    const rect = select.getBoundingClientRect();
    const below = innerHeight - rect.bottom - 10;
    const above = rect.top - 10;
    const down = below >= Math.min(246, select.options.length * 37 + 10) || below >= above;
    const width = Math.min(innerWidth - 16, Math.max(rect.width, 180));
    Object.assign(menu.style, {width: width + "px", maxHeight: Math.max(42, Math.min(280, down ? below : above)) + "px",
      left: Math.max(8, Math.min(innerWidth - width - 8, rect.left)) + "px",
      top: down ? rect.bottom + 4 + "px" : "auto", bottom: down ? "auto" : innerHeight - rect.top + 4 + "px"});
    menu.replaceChildren(...Array.from(select.options, (opt, i) => {
      const row = document.createElement("div");
      row.id = menu.id + "-" + i;
      row.option = opt;
      row.dataset.index = i;
      row.setAttribute("role", "option");
      row.setAttribute("aria-selected", String(opt.selected));
      row.setAttribute("aria-disabled", String(opt.disabled));
      row.textContent = opt.label;
      return row;
    }));
    (select.closest("#model-picker, dialog") || document.body).append(menu);
    menu.setAttribute("aria-label", select.getAttribute("aria-label") || select.labels?.[0]?.querySelector("span")?.textContent || "选项");
    select.setAttribute("aria-controls", menu.id);
    select.setAttribute("aria-expanded", "true");
    select.focus({preventScroll:true});
    menu.showPopover();
    active = -1;
    highlight(select.selectedIndex);
    observer.observe(document.body, {childList:true, subtree:true, attributes:true, attributeFilter:["hidden","disabled","open"]});
  }
  function choose(index) {
    const select = field;
    if (!select || !select.options[index] || select.options[index].disabled) return;
    const changed = select.selectedIndex !== index;
    close();
    if (!changed) return;
    select.selectedIndex = index;
    select.dispatchEvent(new Event("input", {bubbles:true}));
    select.dispatchEvent(new Event("change", {bubbles:true}));
  }
  const supported = target => target instanceof HTMLSelectElement && !target.multiple && target.size <= 1 && !target.disabled;
  document.addEventListener("pointerdown", e => {
    if (field && !menu.contains(e.target) && e.target !== field) close();
  }, true);
  document.addEventListener("mousedown", e => {
    if (e.button !== 0 || !supported(e.target)) return;
    e.preventDefault();
    if (e.target === field) close();
    else open(e.target);
  });
  menu.onmousedown = e => e.preventDefault(); // keep focus on the select
  menu.onpointermove = e => {
    const row = e.target.closest("[data-index]");
    if (row) highlight(Number(row.dataset.index), false);
  };
  menu.onclick = e => {
    const row = e.target.closest("[data-index]");
    if (row) choose(Number(row.dataset.index));
  };
  document.addEventListener("keydown", e => {
    if (!field) {
      if (!supported(e.target) || !["Enter"," ","ArrowDown","ArrowUp"].includes(e.key) || e.metaKey || e.ctrlKey) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      open(e.target);
      return;
    }
    if (e.key === "Tab") { close(); return; }
    if (e.isComposing || e.metaKey || e.ctrlKey) return;
    const options = Array.from(field.options);
    const enabled = options.map((opt,i) => opt.disabled ? -1 : i).filter(i => i >= 0);
    const index = enabled.indexOf(active);
    switch (e.key) {
      case "Escape": close(); break;
      case "Enter": case " ": choose(active); break;
      case "ArrowDown": highlight(enabled[Math.min(enabled.length - 1, index + 1)]); break;
      case "ArrowUp": highlight(enabled[Math.max(0, index - 1)]); break;
      case "Home": highlight(enabled[0]); break;
      case "End": highlight(enabled[enabled.length - 1]); break;
      default:
        if (e.key.length !== 1) return;
        prefix = (performance.now() - typedAt < 650 ? prefix : "") + e.key.toLowerCase();
        typedAt = performance.now();
        highlight(enabled.find(i => options[i].label.toLowerCase().startsWith(prefix)));
    }
    e.preventDefault();
    e.stopImmediatePropagation();
  }, true);
  document.addEventListener("focusin", e => { if (field && e.target !== field) close(); });
  document.addEventListener("scroll", e => { if (field && !menu.contains(e.target)) close(); }, true);
  window.addEventListener("resize", close);
}
