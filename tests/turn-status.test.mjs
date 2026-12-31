import test from "node:test";
import assert from "node:assert/strict";

import {
  createTurnStatusTracker,
  formatElapsed,
  headerStatusText,
  phaseLabel,
  turnStatusText,
} from "../web/turn-status.js";

test("formatElapsed formats seconds, minutes, and hours cleanly", () => {
  assert.equal(formatElapsed(-5), "已工作 0 秒");
  assert.equal(formatElapsed(Number.NaN), "已工作 0 秒");
  assert.equal(formatElapsed(0), "已工作 0 秒");
  assert.equal(formatElapsed(9.8), "已工作 9 秒");
  assert.equal(formatElapsed(59), "已工作 59 秒");
  assert.equal(formatElapsed(60), "已工作 1 分 0 秒");
  assert.equal(formatElapsed(125), "已工作 2 分 5 秒");
  assert.equal(formatElapsed(3600), "已工作 1 小时 0 分");
  assert.equal(formatElapsed(3725), "已工作 1 小时 2 分");
});

test("phaseLabel maps backend phases to concise Chinese status copy", () => {
  assert.equal(phaseLabel("queued"), "排队中");
  assert.equal(phaseLabel("thinking"), "思考中");
  assert.equal(phaseLabel("tool"), "调用工具中");
  assert.equal(phaseLabel("responding"), "回复中");
  assert.equal(phaseLabel("waiting"), "等待处理");
  assert.equal(phaseLabel("working"), "");
  assert.equal(phaseLabel(""), "");
});

test("headerStatusText covers loading, waiting, sending, phases, multi-task, and CLI fallback", () => {
  assert.equal(headerStatusText(null), "");
  assert.equal(headerStatusText({ loading: true }), "加载中…");
  assert.equal(headerStatusText({ busy: true }, { waiting: "等待你回答" }), "等待你回答");
  assert.equal(headerStatusText({ busy: false }, { sending: true }), "发送中…");
  assert.equal(headerStatusText({ busy: true, running: 2, phase: "tool" }), "同时处理 2 项任务");
  assert.equal(headerStatusText({ busy: true, running: 0, queued: 1, phase: "queued" }), "排队中");
  assert.equal(headerStatusText({ busy: true, running: 1, phase: "thinking" }), "思考中");
  assert.equal(headerStatusText({ busy: true, running: 1, phase: "tool" }), "调用工具中");
  assert.equal(headerStatusText({ busy: true, running: 1, phase: "responding" }), "回复中");
  assert.equal(headerStatusText({ busy: true, running: 1, phase: "working" }), "工作中");
  assert.equal(headerStatusText({ busy: true, running: 1, phase: "working" }, { room: true }), "讨论中");
  assert.equal(headerStatusText({ busy: false }, { missingCLI: true }), "未检测到 CLI");
  assert.equal(headerStatusText({ busy: false }), "");
});

test("turnStatusText renders screenshot-style elapsed status and live phase transitions", () => {
  assert.equal(turnStatusText({ busy: false }), "");
  assert.equal(turnStatusText({ busy: false }, { waiting: "等待你回答" }), "等待你回答");
  assert.equal(
    turnStatusText({ busy: false }, { sending: true, elapsedSeconds: 0 }),
    "发送中 · 已工作 0 秒",
  );
  assert.equal(
    turnStatusText({ busy: true, running: 1, phase: "working" }, { elapsedSeconds: 0 }),
    "已工作 0 秒",
  );
  assert.equal(
    turnStatusText({ busy: true, running: 1, phase: "thinking" }, { elapsedSeconds: 3 }),
    "思考中 · 已工作 3 秒",
  );
  assert.equal(
    turnStatusText({ busy: true, running: 1, phase: "tool" }, { elapsedSeconds: 12 }),
    "调用工具中 · 已工作 12 秒",
  );
  assert.equal(
    turnStatusText({ busy: true, running: 1, phase: "responding" }, { elapsedSeconds: 65 }),
    "回复中 · 已工作 1 分 5 秒",
  );
  assert.equal(
    turnStatusText({ busy: true, running: 0, queued: 1, phase: "queued" }, { elapsedSeconds: 4 }),
    "排队中 · 已工作 4 秒",
  );
  assert.equal(
    turnStatusText({ busy: true, running: 1, phase: "tool" }, { waiting: "等待你接管浏览器", elapsedSeconds: 15 }),
    "等待你接管浏览器 · 已工作 15 秒",
  );
  assert.equal(
    turnStatusText({ busy: true, running: 2, phase: "working" }, { elapsedSeconds: 8 }),
    "同时处理 2 项任务 · 已工作 8 秒",
  );
  assert.equal(
    turnStatusText({ busy: true, running: 1, answering: "Coder", phase: "working" }, { elapsedSeconds: 6 }),
    "正在回答 Coder · 已工作 6 秒",
  );
  assert.equal(
    turnStatusText(
      { busy: true, running: 1, phase: "tool" },
      { room: true, activeMemberNames: ["Alice"], elapsedSeconds: 5 },
    ),
    "Alice 调用工具中 · 已工作 5 秒",
  );
  assert.equal(
    turnStatusText(
      { busy: true, running: 2, phase: "working" },
      { room: true, activeMemberNames: ["Alice", "Bob"], elapsedSeconds: 9 },
    ),
    "Alice、Bob 处理中 · 已工作 9 秒",
  );
});

test("createTurnStatusTracker anchors to server elapsed_ms without clock skew or backwards jumps", () => {
  let clock = 100_000;
  const tracker = createTurnStatusTracker({ now: () => clock });

  // Optimistic local send starts at 0s immediately.
  tracker.sync("bot-a", { busy: false }, true);
  assert.equal(tracker.elapsedSeconds("bot-a"), 0);
  assert.equal(tracker.nextTickDelay("bot-a"), 1000);

  // Even after 1.2s of network latency before server ack reports elapsed_ms=0, timer stays monotonic.
  clock += 1200;
  tracker.sync(
    "bot-a",
    { busy: true, active_since: "2099-01-01T00:00:00Z", elapsed_ms: 0 },
    false,
  );
  assert.equal(tracker.elapsedSeconds("bot-a"), 1);
  assert.equal(tracker.nextTickDelay("bot-a"), 800);

  // Subsequent updates for the same active_since keep the anchor steady despite network jitter.
  clock += 900;
  tracker.sync(
    "bot-a",
    { busy: true, active_since: "2099-01-01T00:00:00Z", elapsed_ms: 1500 },
    false,
  );
  assert.equal(tracker.elapsedSeconds("bot-a"), 2);

  // Reconnecting to an already-running turn on another conversation uses server elapsed_ms directly.
  tracker.sync(
    "bot-b",
    { busy: true, active_since: "2000-01-01T00:00:00Z", elapsed_ms: 15_400 },
    false,
  );
  assert.equal(tracker.elapsedSeconds("bot-b"), 15);
  assert.equal(tracker.nextTickDelay("bot-b"), 600);

  // A new active_since starts a fresh timer.
  clock += 3000;
  tracker.sync(
    "bot-a",
    { busy: true, active_since: "2099-01-01T00:05:00Z", elapsed_ms: 200 },
    false,
  );
  assert.equal(tracker.elapsedSeconds("bot-a"), 0);

  // Idle state clears the anchor.
  tracker.sync("bot-a", { busy: false }, false);
  assert.equal(tracker.elapsedSeconds("bot-a"), 0);

  // Legacy servers without active_since still tick forward cleanly.
  tracker.sync("legacy", { busy: true }, false);
  assert.equal(tracker.elapsedSeconds("legacy"), 0);
  clock += 4100;
  tracker.sync("legacy", { busy: true }, false);
  assert.equal(tracker.elapsedSeconds("legacy"), 4);
});
