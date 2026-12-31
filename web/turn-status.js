// Live turn status copy and server-anchored elapsed timer for active conversations.

export function formatElapsed(seconds) {
  const total = Math.max(0, Math.floor(Number.isFinite(seconds) ? seconds : 0));
  if (total < 60) return `已工作 ${total} 秒`;
  if (total < 3600) {
    const minutes = Math.floor(total / 60);
    const rem = total % 60;
    return `已工作 ${minutes} 分 ${rem} 秒`;
  }
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  return `已工作 ${hours} 小时 ${minutes} 分`;
}

export function phaseLabel(phase) {
  switch (phase) {
    case "queued":
      return "排队中";
    case "thinking":
      return "思考中";
    case "tool":
      return "调用工具中";
    case "responding":
      return "回复中";
    case "waiting":
      return "等待处理";
    default:
      return "";
  }
}

export function headerStatusText(
  c,
  { room = false, sending = false, waiting = "", missingCLI = false } = {},
) {
  if (!c) return "";
  if (c.loading) return "加载中…";
  if (waiting) return waiting;
  if (sending && !c.busy) return "发送中…";
  if (c.busy) {
    if (c.running > 1) return `同时处理 ${c.running} 项任务`;
    if (c.phase === "queued" || (c.running === 0 && c.queued > 0)) return "排队中";
    const label = phaseLabel(c.phase);
    if (label) return label;
    return room ? "讨论中" : "工作中";
  }
  return missingCLI ? "未检测到 CLI" : "";
}

export function turnStatusText(
  c,
  { room = false, activeMemberNames = [], sending = false, waiting = "", elapsedSeconds = 0 } = {},
) {
  const active = !!(c?.busy || sending);
  if (!active && !waiting) return "";
  if (!active && waiting) return waiting;

  const elapsed = formatElapsed(elapsedSeconds);
  let label = "";
  if (waiting) {
    label = waiting;
  } else if (sending && !c?.busy) {
    label = "发送中";
  } else if (c.phase === "queued" || (c.running === 0 && c.queued > 0)) {
    label = "排队中";
  } else if (c.running > 1) {
    label = activeMemberNames.length
      ? `${activeMemberNames.join("、")} 处理中`
      : `同时处理 ${c.running} 项任务`;
  } else if (c.answering) {
    label = `正在回答 ${c.answering}`;
  } else if (room) {
    const verb = phaseLabel(c.phase) || "处理中";
    label = activeMemberNames.length
      ? `${activeMemberNames.join("、")} ${verb}`
      : phaseLabel(c.phase) || "讨论中";
  } else {
    label = phaseLabel(c.phase);
  }
  return label ? `${label} · ${elapsed}` : elapsed;
}

export function createTurnStatusTracker({ now = () => Date.now() } = {}) {
  const anchors = new Map();

  function sync(key, c, sending = false) {
    if (!key) return null;
    const active = !!(c?.busy || sending);
    if (!active) {
      anchors.delete(key);
      return null;
    }
    const current = now();
    const prev = anchors.get(key);
    const activeSince = c?.busy && c?.active_since ? String(c.active_since) : "";
    const hasElapsed =
      !!c?.busy &&
      typeof c?.elapsed_ms === "number" &&
      Number.isFinite(c.elapsed_ms) &&
      c.elapsed_ms >= 0;

    if (activeSince) {
      if (!prev) {
        anchors.set(key, {
          activeSince,
          localStartMs: hasElapsed ? current - c.elapsed_ms : current,
        });
      } else if (prev.activeSince === "") {
        const candidate = hasElapsed ? current - c.elapsed_ms : prev.localStartMs;
        anchors.set(key, {
          activeSince,
          localStartMs: Math.min(prev.localStartMs, candidate),
        });
      } else if (prev.activeSince !== activeSince) {
        anchors.set(key, {
          activeSince,
          localStartMs: hasElapsed ? current - c.elapsed_ms : current,
        });
      }
    } else if (!prev) {
      anchors.set(key, {
        activeSince: "",
        localStartMs: hasElapsed ? current - c.elapsed_ms : current,
      });
    }
    return anchors.get(key);
  }

  function elapsedMs(key) {
    const entry = anchors.get(key);
    if (!entry) return 0;
    return Math.max(0, now() - entry.localStartMs);
  }

  function elapsedSeconds(key) {
    return Math.floor(elapsedMs(key) / 1000);
  }

  function nextTickDelay(key) {
    const ms = elapsedMs(key);
    const rem = 1000 - (ms % 1000);
    return Math.max(50, rem);
  }

  function clear(key) {
    if (key === undefined) anchors.clear();
    else anchors.delete(key);
  }

  return { sync, elapsedMs, elapsedSeconds, nextTickDelay, clear };
}
