// Pairing and reconnect screens only need the theme and the client bridge.
// Defer the chat UI and its Markdown/HTML/Math libraries until a session exists.
const $ = id => document.getElementById(id);
let theme;
try {
  theme = localStorage.getItem("bqbot-theme");
} catch {}
const media = matchMedia("(prefers-color-scheme: dark)");
function applyTheme() {
  const dark = theme ? theme === "dark" : media.matches;
  const root = document.documentElement;
  const next = dark ? "dark" : "light";
  if (root.dataset.theme === next) return;
  // Paint the whole palette together before re-enabling hover transitions.
  root.classList.add("changing-theme");
  root.dataset.theme = next;
  // The iOS keyboard uses the system appearance unless we set it before focus.
  if (window.Capacitor?.getPlatform?.() === "ios") {
    window.Capacitor.Plugins?.Keyboard?.setStyle?.({ style: dark ? "DARK" : "LIGHT" })
      .catch(error => console.warn("设置键盘外观失败", error));
  }
  $("theme").querySelector('[data-icon="sun"]').hidden = dark;
  $("theme").querySelector('[data-icon="moon"]').hidden = !dark;
  $("theme").title = dark ? "切换为浅色" : "切换为深色";
  $("theme").setAttribute("aria-label", $("theme").title);
  requestAnimationFrame(() => requestAnimationFrame(() => root.classList.remove("changing-theme")));
}
$("theme").onclick = () => {
  theme = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  try {
    localStorage.setItem("bqbot-theme", theme);
  } catch {}
  applyTheme();
};
media.addEventListener("change", applyTheme);
applyTheme();

const workspace = document.querySelector(".workspace");
let chat;
async function refresh() {
  chat ??= await import("./app.js");
  return chat.refresh();
}

async function start() {
  if (window.mygo) {
    workspace.hidden = false;
    return refresh();
  }
  const client = await import("./client.js");
  return client.startClient(refresh);
}

start().catch(error => {
  chat?.render();
  const status = !$("client-pair").hidden ? $("client-error")
    : !$("client-connecting").hidden ? $("client-connect-status") : $("status");
  if (status === $("status")) workspace.hidden = false;
  status.hidden = false;
  status.textContent = error.message;
});
