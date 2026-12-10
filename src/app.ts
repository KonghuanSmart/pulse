import type {
  ClockState,
  LogLineView,
  ParamRow,
  ProbeInfo,
  RunOutput,
  RunRow,
  ServerRow,
  SettingsInput,
  SettingsView,
  TaskEdit,
  TaskList,
  TaskRow,
} from "./mygo";
import { events, Pulse } from "./mygo";
import { SHELL_HTML } from "./shell";
import { $, badgeHTML, escapeHTML, fmtCountdown, signed } from "./ui";

type PageId = "tasks" | "logs" | "clock" | "settings";
type TaskViewMode = "matrix" | "streamline";
type DetailTab = "overview" | "schedule" | "params";

interface AppState {
  page: PageId;
  viewMode: TaskViewMode;
  detailTab: DetailTab;
  search: string;
  kind: string;
  status: string;
  selectedTaskId: string | null;
  detail: TaskEdit | null;
  detailTask: TaskRow | null;
  detailRuns: RunRow[];
  detailError: string;
  detailReveal: Set<string>;
  addProbed: ProbeInfo | null;
  logTaskId: string;
  logRunId: string;
  logKeyword: string;
  logOnlyErr: boolean;
  logFollow: boolean;
  clearedRuns: Set<string>;
  selectedSampleIdx: number;
  serverDraft: string[];
}

const state: AppState = {
  page: "tasks",
  viewMode: "matrix",
  detailTab: "overview",
  search: "",
  kind: "all",
  status: "all",
  selectedTaskId: null,
  detail: null,
  detailTask: null,
  detailRuns: [],
  detailError: "",
  detailReveal: new Set<string>(),
  addProbed: null,
  logTaskId: "",
  logRunId: "",
  logKeyword: "",
  logOnlyErr: false,
  logFollow: true,
  clearedRuns: new Set<string>(),
  selectedSampleIdx: 2,
  serverDraft: [],
};

const toSettingsInput = (view: SettingsView): SettingsInput => ({
  scanDir: view.scanDir,
  retentionDays: view.retentionDays,
  calibrateMinutes: view.calibrateMinutes,
  servers: [...view.servers],
});

interface ConfirmSpec {
  title: string;
  message: string;
  okLabel: string;
  busyLabel?: string;
  failureTitle?: string;
  onOk: () => void | Promise<void>;
}

const DETAIL_RUN_LIMIT = 3;
const LOG_RUN_LIMIT = 50;
const TRIGGER_RUN_LIMIT = 50;
const LOG_WINDOW_BASE = 2000;
const LOG_WINDOW_MAX = 20000;
const LOG_POLL_MS = 800;
const LOG_ROW_HEIGHT = 22;
const LOG_RENDER_BUFFER = 8;
const LOG_BOTTOM_SLACK = 24;
const ERROR_DIALOG_WINDOW_MS = 3000;

let settingsView: SettingsView | null = null;
let settingsDraft: SettingsInput = { scanDir: "", retentionDays: 0, calibrateMinutes: 0, servers: [] };
let pendingConfirm: ConfirmSpec | null = null;
let errorDialogOpen = false;
let errorDialogState: { title: string; message: string; count: number; at: number } | null = null;
let lastChartWidth = 0;
let taskList: TaskList = { tasks: [], runningCount: 0, syncing: false, paused: false };
let listSeq = 0;
let clockData: ClockState | null = null;
let triggerRuns: RunRow[] = [];
let logRuns: RunRow[] = [];
let logOutput: RunOutput | null = null;

interface LogViewLine {
  no: number;
  ts: string;
  stream: string;
  text: string;
}

let logLines: LogLineView[] = [];
let logView: LogViewLine[] = [];
let logRowHeights: number[] = [];
let logMeasuredHeights = new Map<number, number>();
let logWindowLimit = LOG_WINDOW_BASE;
let logEarlierExhausted = false;
let logEarlierLoading = false;
let logPollTimer: number | null = null;
let logCopyResetTimer: number | null = null;
let logFollowHeld = false;
let logScrollQueued = false;
let logRenderSig = "";
let logSelectHTML = "";
let logRunListHTML = "";
let logRibbonHTML = "";

interface TaskNodeEntry {
  node: HTMLElement;
  sig: string;
}

const matrixNodes = new Map<string, TaskNodeEntry>();
const streamlineNodes = new Map<string, TaskNodeEntry>();
const pendingToggles = new Map<string, boolean>();

function detailParam(index: number): ParamRow | undefined {
  return state.detailTask?.params[index];
}

function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

function taskEditOf(t: TaskRow): TaskEdit {
  return {
    id: t.id,
    name: t.name,
    cron: t.cron,
    mode: t.mode,
    values: Object.fromEntries(t.params.map((p) => [p.key, p.value])),
  };
}

async function refreshTasks(): Promise<void> {
  const call = ++listSeq;
  const next = await Pulse.listTasks();
  if (call !== listSeq) return;
  taskList = next;
  pendingToggles.forEach((want, id) => {
    const t = taskList.tasks.find((x) => x.id === id);
    if (!t || t.enabled === want) pendingToggles.delete(id);
  });
  renderTasks();
}

async function callOrReport(title: string, run: () => Promise<void>): Promise<void> {
  try {
    await run();
  } catch (err) {
    showErrorDialog(title, err);
  }
}

function switchPage(page: PageId): void {
  state.page = page;
  if (page !== "logs") stopLogPoll();
  document.querySelectorAll<HTMLElement>(".nav-item").forEach((btn) => {
    btn.classList.toggle("active", btn.dataset.page === page);
  });
  document.querySelectorAll<HTMLElement>(".page").forEach((sec) => {
    sec.classList.toggle("active", sec.id === "page-" + page);
  });
  if (page === "logs") {
    renderLogs();
    void refreshLogRuns().catch((err) => showErrorDialog("加载运行记录失败", err));
  }
  if (page === "clock") {
    renderClock();
    void refreshClock().catch((err) => showErrorDialog("加载授时状态失败", err));
  }
  if (page === "settings") {
    renderSettings();
    void refreshSettings().catch((err) => showErrorDialog("加载设置失败", err));
  }
}

function updateRunningBadge(): void {
  const n = taskList.runningCount;
  const el = $("nav-running-badge");
  el.textContent = String(n);
  el.style.display = n > 0 ? "" : "none";
}

function remainingSec(t: TaskRow): number {
  if (t.nextAtMs <= 0) return 0;
  return Math.max(0, Math.round((t.nextAtMs - Date.now()) / 1000));
}

function filterTasks(): TaskRow[] {
  const q = state.search.trim().toLowerCase();
  return taskList.tasks.filter((t) => {
    if (state.kind !== "all" && t.kind !== state.kind) return false;
    if (state.status === "enabled" && !t.enabled) return false;
    if (state.status === "disabled" && t.enabled) return false;
    if (state.status === "running" && !t.running) return false;
    if (state.status === "failed" && t.status !== "failed" && t.status !== "serve_abnormal") return false;
    if (q && !t.name.toLowerCase().includes(q) && !t.path.toLowerCase().includes(q)) return false;
    return true;
  });
}

function renderTelemetry(): void {
  const tasks = taskList.tasks;
  const enabled = tasks.filter((t) => t.enabled);
  $("task-kpi-running").textContent = tasks.filter((t) => t.running).length + " 运行中";
  $("task-kpi-active").textContent = enabled.length + " / " + tasks.length + " 项";
  $("task-kpi-active-sub").textContent =
    enabled.length + " 启用调度 · " + (tasks.length - enabled.length) + " 暂停守护";
  const soonest = enabled
    .filter((t) => t.nextAtMs > 0)
    .reduce<TaskRow | null>((acc, t) => (acc === null || t.nextAtMs < acc.nextAtMs ? t : acc), null);
  $("task-kpi-next").textContent = soonest ? fmtCountdown(remainingSec(soonest)) : "—";
  $("task-kpi-next-name").textContent = soonest
    ? soonest.name
    : taskList.paused
      ? "调度已暂停"
      : "暂无启用中的任务";
  const clock = clockData;
  const p95 = clock && clock.p95Ms !== undefined ? clock.p95Ms : null;
  $("task-kpi-p95").textContent = p95 === null ? "—" : "±" + Math.abs(p95).toFixed(2) + " ms";
  $("task-kpi-p50").textContent =
    clock && clock.p95Ms !== undefined
      ? "采样 " + clock.skewCount + " 次 · P50 " + (clock.p50Ms ?? 0).toFixed(2) + " ms"
      : "还没有触发偏差样本";
  const base = clock ? clock.servers.find((s) => s.state === "base") : undefined;
  $("task-kpi-base").textContent = base ? base.addr : "—";
  $("task-kpi-base-badge").textContent = base ? "Stratum " + base.stratum : "未锁定";
  $("task-kpi-base-sub").textContent = base
    ? "RTT " + base.rttMs.toFixed(1) + " ms · 抖动 " + base.jitterMs.toFixed(2) + " ms"
    : "还没有可用的授时基准源";
}

function renderStatusCounts(): void {
  const tasks = taskList.tasks;
  const counts: Record<string, number> = {
    all: tasks.length,
    enabled: tasks.filter((t) => t.enabled).length,
    running: tasks.filter((t) => t.running).length,
    failed: tasks.filter((t) => t.status === "failed" || t.status === "serve_abnormal").length,
    disabled: tasks.filter((t) => !t.enabled).length,
  };
  document.querySelectorAll<HTMLElement>("#task-status-seg .seg-btn").forEach((btn) => {
    const count = btn.querySelector<HTMLElement>(".seg-count");
    if (count) count.textContent = String(counts[btn.dataset.status ?? ""] ?? 0);
  });
}

function taskBadge(t: TaskRow): { badge: string; dot: string; text: string } {
  if (t.running) return { badge: "badge-run", dot: "run", text: "运行中" };
  if (t.status === "serve_abnormal") return { badge: "badge-err", dot: "err", text: t.statusText };
  if (t.status === "failed") return { badge: "badge-err", dot: "err", text: t.statusText };
  if (t.status === "skipped") return { badge: "badge-warn", dot: "warn", text: t.statusText };
  if (t.status === "canceled") return { badge: "badge-muted", dot: "muted", text: t.statusText };
  if (!t.enabled) return { badge: "badge-muted", dot: "muted", text: "已停用" };
  if (t.status === "ok") return { badge: "badge-ok", dot: "ok", text: t.statusText };
  return { badge: "badge-muted", dot: "muted", text: t.statusText };
}

function precisionPill(v: number | null): string {
  if (v === null) return '<span class="muted">—</span>';
  const abs = Math.abs(v);
  const cls = abs <= 1 ? "micro" : abs <= 5 ? "good" : "warn";
  return '<span class="precision-pill ' + cls + '">Δ ' + signed(v) + " ms</span>";
}

function zapIcon(size: number): string {
  return (
    `<svg class="run-zap-icon" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">` +
    '<polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2"/></svg>'
  );
}

function kindEmblemIcon(kind: string): string {
  if (kind === "exe") {
    return (
      '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
      '<path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z"/>' +
      '<polyline points="3.27 6.96 12 12.01 20.73 6.96"/><line x1="12" y1="22.08" x2="12" y2="12"/></svg>'
    );
  }
  return (
    '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
    '<polyline points="16 7 21 12 16 17"/><polyline points="8 7 3 12 8 17"/><line x1="14" y1="5" x2="10" y2="19"/></svg>'
  );
}

function runActionHTML(t: TaskRow, label: string, iconSize: number): string {
  if (t.running) {
    return `<button class="btn btn-xs btn-danger" data-act="stop" data-id="${escapeHTML(t.id)}" data-field="run" type="button">停止</button>`;
  }
  return (
    `<button class="btn btn-xs" data-act="run" data-id="${escapeHTML(t.id)}" data-field="run" type="button">` +
    zapIcon(iconSize) +
    `${label}</button>`
  );
}

function toggleSwitchHTML(t: TaskRow): string {
  const label = t.enabled ? "停用任务" : "启用任务";
  return `<button class="switch${t.enabled ? " on" : ""}" data-act="toggle" data-id="${escapeHTML(t.id)}" data-field="switch" type="button" aria-label="${label}"></button>`;
}

function taskCardHTML(t: TaskRow): string {
  const status = taskBadge(t);
  const nextText = t.enabled && t.nextAtMs > 0 ? "下次 " + escapeHTML(t.next) : "—";
  const countdown = t.enabled ? (t.nextAtMs > 0 ? fmtCountdown(remainingSec(t)) : "—") : "调度已暂停";
  return (
    `<div class="task-card kind-${t.kind}${t.running ? " is-running" : ""}${t.enabled ? "" : " is-disabled"}" data-task-id="${escapeHTML(t.id)}">` +
    '<div class="task-card-top"><div class="task-card-primary">' +
    `<div class="task-kind-emblem ${t.kind}">${kindEmblemIcon(t.kind)}` +
    `<span class="task-status-indicator"><span class="status-dot ${status.dot}"></span></span></div>` +
    '<div class="task-heading">' +
    `<div class="task-card-title" title="${escapeHTML(t.name)}">${escapeHTML(t.name)}</div>` +
    '<div class="task-tags-row">' +
    `<span class="kind-tag ${t.kind}">${t.kind}</span><span class="mode-tag">${t.mode}</span>` +
    `<span class="badge ${status.badge}" data-field="badge"><span class="status-dot ${status.dot}"></span><span data-field="badge-text">${escapeHTML(status.text)}</span></span>` +
    '</div></div></div><div class="task-card-switch">' +
    toggleSwitchHTML(t) +
    '</div></div><div class="task-cadence-block"><div class="cadence-row">' +
    `<span class="cron-pill" title="原始 Cron: ${escapeHTML(t.cron)}">` +
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="9"/><polyline points="12 7 12 12 15 14"/></svg>' +
    `<span class="cadence-text" data-field="next">${nextText}</span></span>` +
    `<span class="next-tick-badge${t.enabled ? "" : " disabled"}" data-field="countdown">${countdown}</span>` +
    '</div></div><div class="task-telemetry-block"><div class="telemetry-metrics-row">' +
    `<div class="metric-cell"><span class="metric-label">最近对齐偏差</span><div class="metric-val" data-field="skew">${precisionPill(t.skewMs)}</div></div>` +
    `<div class="metric-cell end"><span class="metric-label">最近执行耗时</span><div class="metric-val" data-field="duration">${t.duration}</div></div>` +
    '</div></div><div class="task-card-foot">' +
    `<span class="task-path" title="${escapeHTML(t.path)}">${escapeHTML(t.path)}</span>` +
    '<div class="task-foot-actions">' +
    runActionHTML(t, "立即运行", 12) +
    `<button class="btn btn-xs btn-accent-soft" data-act="logs" data-id="${escapeHTML(t.id)}" type="button">日志</button>` +
    `<button class="btn btn-xs btn-ghost" data-act="detail" data-id="${escapeHTML(t.id)}" type="button">配置</button>` +
    "</div></div></div>"
  );
}

const STREAMLINE_HEAD =
  '<div class="streamline-header-row">' +
  "<span></span><span>任务名称 / 路径</span><span>运行模式</span><span>Cron 调度</span>" +
  '<span>下次触发</span><span>最近偏差</span><span>耗时</span>' +
  '<span style="text-align:center">启用</span><span style="text-align:right">操作</span></div>';

function taskStreamlineHTML(t: TaskRow): string {
  const status = taskBadge(t);
  return (
    `<div class="streamline-row${t.running ? " is-running" : ""}" data-task-id="${escapeHTML(t.id)}">` +
    `<span class="status-dot ${status.dot}"></span>` +
    `<div style="min-width:0"><div class="sl-name" title="${escapeHTML(t.name)}">${escapeHTML(t.name)}</div>` +
    `<div class="sl-path" title="${escapeHTML(t.path)}">${escapeHTML(t.path)}</div></div>` +
    `<div class="sl-tags"><span class="kind-tag ${t.kind}">${t.kind}</span><span class="mode-tag">${t.mode}</span></div>` +
    `<div class="sl-cell" title="${escapeHTML(t.cron)}">${escapeHTML(t.cron)}</div>` +
    `<div class="sl-next${t.enabled ? "" : " off"}" data-field="next">${t.enabled ? escapeHTML(t.next) : "已停用"}</div>` +
    `<div data-field="skew">${precisionPill(t.skewMs)}</div>` +
    `<div class="sl-dur" data-field="duration">${t.duration}</div>` +
    `<div class="sl-switch">${toggleSwitchHTML(t)}</div>` +
    '<div class="sl-actions">' +
    runActionHTML(t, "运行", 11) +
    `<button class="btn btn-xs btn-accent-soft" data-act="logs" data-id="${escapeHTML(t.id)}" type="button">日志</button>` +
    `<button class="btn btn-xs btn-ghost" data-act="del" data-id="${escapeHTML(t.id)}" type="button">删除</button>` +
    "</div></div>"
  );
}

function renderTaskChrome(): TaskRow[] {
  updateRunningBadge();
  $("task-syncing").style.display = taskList.syncing ? "" : "none";
  renderTelemetry();
  renderStatusCounts();
  const rows = filterTasks();
  $("task-count").textContent = "共 " + rows.length + " / " + taskList.tasks.length + " 项";
  const hasRows = rows.length > 0;
  $("task-matrix-container").style.display = hasRows && state.viewMode === "matrix" ? "grid" : "none";
  $("task-streamline-container").style.display = hasRows && state.viewMode === "streamline" ? "flex" : "none";
  $("task-empty-container").style.display = hasRows ? "none" : "flex";
  return rows;
}

function elementFromHTML(html: string): HTMLElement {
  const tpl = document.createElement("template");
  tpl.innerHTML = html;
  return tpl.content.firstElementChild as HTMLElement;
}

function taskSignature(t: TaskRow): string {
  return [t.id, t.kind, t.mode, t.name, t.path, t.cron].join("\u0001");
}

function countdownText(t: TaskRow): string {
  return t.enabled ? (t.nextAtMs > 0 ? fmtCountdown(remainingSec(t)) : "—") : "调度已暂停";
}

function setText(el: Element | null, value: string): void {
  if (el && el.textContent !== value) el.textContent = value;
}

function patchTaskNode(node: HTMLElement, t: TaskRow, mode: TaskViewMode): void {
  const status = taskBadge(t);
  node.classList.toggle("is-running", t.running);
  if (mode === "matrix") node.classList.toggle("is-disabled", !t.enabled);
  node.querySelectorAll<HTMLElement>(".status-dot").forEach((dot) => {
    dot.className = "status-dot " + status.dot;
  });
  const badge = node.querySelector<HTMLElement>('[data-field="badge"]');
  if (badge) {
    badge.className = "badge " + status.badge;
    setText(badge.querySelector('[data-field="badge-text"]'), status.text);
  }
  const next = node.querySelector<HTMLElement>('[data-field="next"]');
  if (mode === "matrix") {
    setText(next, t.enabled && t.nextAtMs > 0 ? "下次 " + t.next : "—");
    const countdown = node.querySelector<HTMLElement>('[data-field="countdown"]');
    if (countdown) {
      countdown.classList.toggle("disabled", !t.enabled);
      setText(countdown, countdownText(t));
    }
  } else if (next) {
    next.classList.toggle("off", !t.enabled);
    setText(next, t.enabled ? t.next : "已停用");
  }
  const skew = node.querySelector<HTMLElement>('[data-field="skew"]');
  if (skew) {
    const html = precisionPill(t.skewMs);
    if (skew.innerHTML !== html) skew.innerHTML = html;
  }
  setText(node.querySelector('[data-field="duration"]'), t.duration);
  const sw = node.querySelector<HTMLElement>('[data-field="switch"]');
  if (sw && !pendingToggles.has(t.id)) {
    sw.classList.toggle("on", t.enabled);
    sw.setAttribute("aria-label", t.enabled ? "停用任务" : "启用任务");
  }
  const run = node.querySelector<HTMLElement>('[data-field="run"]');
  if (run && (run.dataset.act === "stop") !== t.running) {
    const label = mode === "matrix" ? "立即运行" : "运行";
    run.replaceWith(elementFromHTML(runActionHTML(t, label, mode === "matrix" ? 12 : 11)));
  }
}

function syncTaskRows(
  container: HTMLElement,
  rows: TaskRow[],
  cache: Map<string, TaskNodeEntry>,
  mode: TaskViewMode,
): void {
  const build = mode === "matrix" ? taskCardHTML : taskStreamlineHTML;
  const header = container.querySelector<HTMLElement>(":scope > .streamline-header-row");
  let prev: Element | null = header;
  const seen = new Set<string>();
  rows.forEach((t) => {
    seen.add(t.id);
    const sig = taskSignature(t);
    let entry = cache.get(t.id);
    if (!entry) {
      entry = { node: elementFromHTML(build(t)), sig };
      cache.set(t.id, entry);
    } else if (entry.sig !== sig) {
      const node = elementFromHTML(build(t));
      entry.node.replaceWith(node);
      entry = { node, sig };
      cache.set(t.id, entry);
    } else {
      patchTaskNode(entry.node, t, mode);
    }
    const inPlace = entry.node.parentElement === container && entry.node.previousElementSibling === prev;
    if (!inPlace) {
      if (prev) prev.after(entry.node);
      else container.prepend(entry.node);
    }
    prev = entry.node;
  });
  cache.forEach((entry, id) => {
    if (seen.has(id)) return;
    entry.node.remove();
    cache.delete(id);
  });
}

function renderTasks(): void {
  renderPauseBanner();
  const rows = renderTaskChrome();
  if (state.viewMode === "matrix") {
    syncTaskRows($("task-matrix-container"), rows, matrixNodes, "matrix");
    return;
  }
  const container = $("task-streamline-container");
  if (!container.querySelector(".streamline-header-row")) {
    container.insertAdjacentHTML("afterbegin", STREAMLINE_HEAD);
  }
  syncTaskRows(container, rows, streamlineNodes, "streamline");
}

function renderPauseBanner(): void {
  $("pause-banner").style.display = taskList.paused ? "flex" : "none";
}

function refreshTaskLive(): void {
  renderTaskChrome();
  const byId = new Map(taskList.tasks.map((t) => [t.id, t] as const));
  const cache = state.viewMode === "matrix" ? matrixNodes : streamlineNodes;
  cache.forEach((entry, id) => {
    const t = byId.get(id);
    if (t) patchTaskNode(entry.node, t, state.viewMode);
  });
}

function setViewMode(mode: TaskViewMode): void {
  state.viewMode = mode;
  $("btn-view-matrix").classList.toggle("active", mode === "matrix");
  $("btn-view-streamline").classList.toggle("active", mode === "streamline");
  renderTasks();
}

async function loadLogOutput(): Promise<void> {
  const taskId = state.logTaskId;
  const runId = state.logRunId;
  if (!runId) {
    logOutput = null;
    resetLogWindow();
    return;
  }
  const out = await Pulse.runOutputWindow(taskId, runId, logWindowLimit);
  if (state.logTaskId === taskId && state.logRunId === runId) adoptLogOutput(out, false);
}

async function selectLogRun(runId: string): Promise<void> {
  if (state.logRunId !== runId) {
    state.logRunId = runId;
    logOutput = null;
    resetLogWindow();
  }
  await loadLogOutput();
  renderLogs();
  scheduleLogPoll();
}

async function refreshLogRuns(): Promise<void> {
  if (!taskList.tasks.some((t) => t.id === state.logTaskId)) {
    state.logTaskId = taskList.tasks[0]?.id ?? "";
    state.logRunId = "";
  }
  const taskId = state.logTaskId;
  if (!taskId) {
    logRuns = [];
    logOutput = null;
    resetLogWindow();
    renderLogs();
    stopLogPoll();
    return;
  }
  const runs = await Pulse.listRuns(taskId, LOG_RUN_LIMIT);
  if (state.logTaskId !== taskId) return;
  logRuns = runs;
  if (!logRuns.some((r) => r.id === state.logRunId)) {
    state.logRunId = logRuns[0]?.id ?? "";
    logOutput = null;
    resetLogWindow();
  }
  await loadLogOutput();
  if (state.logTaskId !== taskId) return;
  renderLogs();
  scheduleLogPoll();
}

function resetLogWindow(): void {
  logLines = [];
  logView = [];
  logRowHeights = [];
  logMeasuredHeights.clear();
  logWindowLimit = LOG_WINDOW_BASE;
  logEarlierExhausted = false;
  logFollowHeld = false;
  logRenderSig = "";
}

function logHeightAt(index: number): number {
  const h = logRowHeights[index];
  return h !== undefined && h > 0 ? h : LOG_ROW_HEIGHT;
}

function logOffsets(): number[] {
  const n = logView.length;
  const offs: number[] = new Array(n + 1).fill(0);
  for (let i = 0; i < n; i += 1) offs[i + 1] = (offs[i] ?? 0) + logHeightAt(i);
  return offs;
}

function logIndexAt(offs: number[], y: number): number {
  const n = logView.length;
  if (n === 0) return 0;
  let lo = 0;
  let hi = n - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if ((offs[mid] ?? 0) <= y) lo = mid;
    else hi = mid - 1;
  }
  return lo;
}

function rebuildLogView(): void {
  const kw = state.logKeyword.trim().toLowerCase();
  const base = logOutput ? logOutput.dropped : 0;
  const view: LogViewLine[] = [];
  const heights: number[] = [];
  logLines.forEach((line, idx) => {
    if (state.logOnlyErr && line.stream !== "err") return;
    if (kw && !line.text.toLowerCase().includes(kw)) return;
    const no = base + idx + 1;
    view.push({ no, ts: line.ts, stream: line.stream, text: line.text });
    heights.push(logMeasuredHeights.get(no) ?? 0);
  });
  logView = view;
  logRowHeights = heights;
}

function logWindowShrank(previous: RunOutput, next: RunOutput): boolean {
  return next.lines.length < previous.lines.length || next.dropped < previous.dropped;
}

function mergeLogLines(previous: RunOutput, next: RunOutput, current: LogLineView[]): LogLineView[] {
  const shift = next.dropped - previous.dropped;
  if (current.length !== previous.lines.length) return next.lines.slice();
  if (shift < 0 || shift > current.length) return next.lines.slice();
  if (shift === 0 && current.length === next.lines.length) return current;
  return current.slice(shift).concat(next.lines.slice(current.length - shift));
}

function adoptLogOutput(data: RunOutput, wholesale: boolean): void {
  const previous = logOutput;
  if (previous === null || previous.runId !== data.runId) {
    logLines = data.lines.slice();
    logMeasuredHeights.clear();
    logOutput = data;
    return;
  }
  const replaceWindow = wholesale || logWindowShrank(previous, data);
  logLines = replaceWindow ? data.lines.slice() : mergeLogLines(previous, data, logLines);
  if (replaceWindow) logMeasuredHeights.clear();
  if (previous.active && !data.active) logEarlierExhausted = false;
  logOutput = data;
}

function logEmptyMessage(): string {
  const run = logRuns.find((r) => r.id === state.logRunId);
  if (run !== undefined && state.clearedRuns.has(run.id)) return "本次运行日志已清空";
  return logLines.length ? "无匹配日志行输出" : "这次运行还没有输出";
}

function copyLogLabel(): string {
  const run = logRuns.find((r) => r.id === state.logRunId);
  const output = run && logOutput && logOutput.runId === run.id ? logOutput : null;
  return output && output.dropped > 0 ? "复制当前窗口" : "复制全部";
}

function stopLogPoll(): void {
  if (logPollTimer !== null) {
    window.clearTimeout(logPollTimer);
    logPollTimer = null;
  }
}

function logRunActive(): boolean {
  return logRuns.some((r) => r.id === state.logRunId && r.active) || (logOutput !== null && logOutput.active);
}

function scheduleLogPoll(): void {
  stopLogPoll();
  if (state.page !== "logs" || !state.logRunId || !logRunActive()) return;
  logPollTimer = window.setTimeout(() => {
    void pollLogOutput();
  }, LOG_POLL_MS);
}

async function pollLogOutput(): Promise<void> {
  logPollTimer = null;
  const taskId = state.logTaskId;
  const runId = state.logRunId;
  if (!runId || state.page !== "logs") return;
  let finished = false;
  try {
    const data = await Pulse.runOutputWindow(taskId, runId, logWindowLimit);
    if (state.logTaskId !== taskId || state.logRunId !== runId || state.page !== "logs") return;
    adoptLogOutput(data, false);
    finished = !data.active;
    renderLogs();
  } catch (err) {
    showErrorDialog("刷新运行输出失败", err);
  }
  if (finished) {
    await refreshLogRuns().catch((err) => showErrorDialog("刷新运行记录失败", err));
    return;
  }
  scheduleLogPoll();
}

function anchorLogTo(no: number): void {
  let lo = 0;
  let hi = logView.length - 1;
  let found = -1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    const line = logView[mid];
    if (!line) break;
    if (line.no === no) {
      found = mid;
      break;
    }
    if (line.no < no) lo = mid + 1;
    else hi = mid - 1;
  }
  if (found < 0) return;
  $("terminal-body").scrollTop = logOffsets()[found] ?? 0;
  renderLogWindow(logEmptyMessage());
}

async function loadEarlierLogs(): Promise<void> {
  const output = logOutput;
  const taskId = state.logTaskId;
  const runId = state.logRunId;
  if (logEarlierLoading || logEarlierExhausted || !runId || !output) return;
  if (output.dropped <= 0 || logWindowLimit >= LOG_WINDOW_MAX) return;
  const next = Math.min(LOG_WINDOW_MAX, Math.max(logWindowLimit * 2, LOG_WINDOW_BASE * 2));
  const body = $("terminal-body");
  const anchor = logView[logIndexAt(logOffsets(), body.scrollTop)];
  logEarlierLoading = true;
  try {
    const data = await Pulse.runOutputWindow(taskId, runId, next);
    if (state.logTaskId !== taskId || state.logRunId !== runId) return;
    const grew = data.lines.length > logLines.length;
    logWindowLimit = next;
    adoptLogOutput(data, true);
    logEarlierExhausted = !grew;
    renderLogs();
    if (anchor) anchorLogTo(anchor.no);
  } catch (err) {
    logEarlierExhausted = true;
    showErrorDialog("加载更早的日志失败", err);
  } finally {
    logEarlierLoading = false;
  }
}

function onLogScroll(): void {
  if (state.page !== "logs") return;
  const body = $("terminal-body");
  logFollowHeld = body.scrollHeight - body.scrollTop - body.clientHeight > LOG_BOTTOM_SLACK;
  if (logScrollQueued) return;
  logScrollQueued = true;
  window.requestAnimationFrame(() => {
    logScrollQueued = false;
    if (state.page !== "logs") return;
    renderLogWindow(logEmptyMessage());
    if (body.scrollTop <= 0) void loadEarlierLogs();
  });
}

function renderLogWindow(emptyMessage: string): void {
  const body = $("terminal-body");
  const total = logView.length;
  if (total === 0) {
    const sig = "empty:" + emptyMessage;
    if (logRenderSig !== sig) {
      body.innerHTML = '<div class="console-empty-banner">' + escapeHTML(emptyMessage) + "</div>";
      logRenderSig = sig;
    }
    return;
  }
  const viewH = body.clientHeight > 0 ? body.clientHeight : 360;
  const follow = state.logFollow && !logFollowHeld;
  const offs = logOffsets();
  const totalH = offs[total] ?? 0;
  let start: number;
  let end: number;
  if (follow) {
    end = total;
    let acc = 0;
    start = total;
    while (start > 0 && acc < viewH) {
      start -= 1;
      acc += logHeightAt(start);
    }
    start = Math.max(0, start - LOG_RENDER_BUFFER);
  } else {
    const scroll = Math.min(Math.max(body.scrollTop, 0), Math.max(0, totalH - viewH));
    start = Math.max(0, logIndexAt(offs, scroll) - LOG_RENDER_BUFFER);
    end = Math.min(total, logIndexAt(offs, scroll + viewH) + 1 + LOG_RENDER_BUFFER);
  }
  const firstLine = logView[start];
  const lastLine = logView[end - 1];
  const sig = start + ":" + end + ":" + (firstLine ? firstLine.no : 0) + ":" + (lastLine ? lastLine.no : 0);
  if (sig !== logRenderSig) {
    const rows: string[] = [];
    for (let i = start; i < end; i += 1) {
      const line = logView[i];
      if (!line) continue;
      rows.push(
        `<div class="console-row${line.stream === "err" ? " err" : ""}">` +
          `<span class="c-no">${line.no}</span>` +
          `<span class="c-ts">${escapeHTML(line.ts)}</span>` +
          `<span class="c-stream">${escapeHTML(line.stream)}</span>` +
          `<span class="c-content">${escapeHTML(line.text)}</span></div>`,
      );
    }
    const before = body.scrollTop;
    body.innerHTML =
      '<div data-log-pad="top" style="height:' + (offs[start] ?? 0).toFixed(1) + 'px"></div>' +
      rows.join("") +
      '<div data-log-pad="bottom" style="height:' + Math.max(0, totalH - (offs[end] ?? 0)).toFixed(1) + 'px"></div>';
    logRenderSig = sig;
    let remeasured = false;
    body.querySelectorAll<HTMLElement>(".console-row").forEach((el, k) => {
      const idx = start + k;
      const height = el.offsetHeight;
      if (height > 0 && logRowHeights[idx] !== height) {
        logRowHeights[idx] = height;
        const line = logView[idx];
        if (line) logMeasuredHeights.set(line.no, height);
        remeasured = true;
      }
    });
    if (remeasured) {
      const next = logOffsets();
      const topPad = body.querySelector<HTMLElement>('[data-log-pad="top"]');
      const bottomPad = body.querySelector<HTMLElement>('[data-log-pad="bottom"]');
      if (topPad) topPad.style.height = (next[start] ?? 0).toFixed(1) + "px";
      if (bottomPad) bottomPad.style.height = Math.max(0, (next[total] ?? 0) - (next[end] ?? 0)).toFixed(1) + "px";
      if (!follow) body.scrollTop = before + (next[start] ?? 0) - (offs[start] ?? 0);
    }
  }
  if (follow) body.scrollTop = body.scrollHeight;
}

function renderLogs(): void {
  rebuildLogView();
  const selectHTML = taskList.tasks
    .map(
      (t) =>
        `<option value="${escapeHTML(t.id)}"${t.id === state.logTaskId ? " selected" : ""}>${escapeHTML(t.name)} (${escapeHTML(t.kind)})</option>`,
    )
    .join("");
  if (selectHTML !== logSelectHTML) {
    $<HTMLSelectElement>("log-task-select").innerHTML = selectHTML;
    logSelectHTML = selectHTML;
  }
  const runListHTML = logRuns.length
    ? logRuns
        .map((r) => {
          const meta = (r.manual ? "手动触发" : "定时脉冲") + " · " + r.duration;
          const skew =
            r.skew === null ? "" : `<span class="run-skew-tag accent-text">Δ ${signed(r.skew)}ms</span>`;
          return (
            `<div class="run-card-item${r.id === state.logRunId ? " active" : ""}" data-run="${escapeHTML(r.id)}">` +
            `<div class="run-item-top"><span class="run-timestamp">${escapeHTML(r.time)}</span>${badgeHTML(r.status)}</div>` +
            `<div class="run-item-meta"><span class="mode-tag">${escapeHTML(r.mode)}</span>` +
            `<span class="muted num">${meta}</span>${skew}</div></div>`
          );
        })
        .join("")
    : '<div class="console-empty-banner">' +
      (taskList.tasks.length ? "该任务暂无历史运行记录" : "还没有任务") +
      "</div>";
  if (runListHTML !== logRunListHTML) {
    $("log-run-list").innerHTML = runListHTML;
    logRunListHTML = runListHTML;
  }

  const run = logRuns.find((r) => r.id === state.logRunId);
  $("terminal-run-id").textContent = run ? run.id : "—";
  $("log-active-hint").style.display = run && run.active ? "" : "none";
  const output = run && logOutput && logOutput.runId === run.id ? logOutput : null;
  if (!output && logLines.length > 0) {
    logLines = [];
    rebuildLogView();
  }
  const copyBtn = $<HTMLButtonElement>("btn-copy-logs");
  copyBtn.disabled = logView.length === 0;
  if (logCopyResetTimer === null) copyBtn.textContent = copyLogLabel();
  $<HTMLButtonElement>("btn-clear-logs").disabled = !run || run.active || logLines.length === 0;

  const ribbon =
    (run
      ? `<span class="telemetry-chip">运行模式: <span class="val">${escapeHTML(run.mode)}</span></span>` +
        `<span class="telemetry-chip">开始时刻: <span class="val num">${escapeHTML(run.time)}</span></span>` +
        `<span class="telemetry-chip">耗时: <span class="val num">${run.duration}</span></span>` +
        `<span class="telemetry-chip">退出码: <span class="val num">${escapeHTML(run.code)}</span></span>` +
        `<span class="telemetry-chip">面板偏差: <span class="val num accent-text">${run.skew === null ? "手动触发" : signed(run.skew) + " ms"}</span></span>` +
        `<span class="telemetry-chip">任务自报: <span class="val num ok-text">${run.taskSkew === null ? "—" : signed(run.taskSkew) + " ms"}</span></span>`
      : "") +
    (output && output.dropped > 0
      ? `<span class="telemetry-chip">日志窗口: <span class="val num">最近 ${output.limit} 行</span>，已省略 <span class="val num">${output.dropped}</span> 行</span>`
      : "");
  if (ribbon !== logRibbonHTML) {
    $("log-telemetry-ribbon").innerHTML = ribbon;
    logRibbonHTML = ribbon;
  }

  renderLogWindow(logEmptyMessage());
}

function fmtMs(v: number | undefined): string {
  return v === undefined ? "—" : v.toFixed(2) + " ms";
}

const CALIBRATE_ICON =
  '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21.5 2v6h-6M21.34 15.57a10 10 0 1 1-.57-8.38l5.67-5.67"/></svg>';

function renderCalibrateButton(busy: boolean): void {
  const btn = $<HTMLButtonElement>("btn-calibrate");
  btn.disabled = busy;
  btn.innerHTML = busy ? "正在进行多轮多源校准…" : CALIBRATE_ICON + "立即多轮校准";
}

function offsetNote(v: number): string {
  if (v > 0) return "本机时钟慢于标准时间";
  if (v < 0) return "本机时钟快于标准时间";
  return "与标准时间一致";
}

function offsetPill(v: number): string {
  if (v > 0) return "比标准时间慢 " + v.toFixed(2) + " ms";
  if (v < 0) return "比标准时间快 " + Math.abs(v).toFixed(2) + " ms";
  return "与标准时间一致";
}

function renderClock(): void {
  const c = clockData;
  if (!c) return;
  const base = c.servers.find((s) => s.state === "base");
  $("kpi-offset").textContent = signed(c.offsetMs) + " ms";
  $("kpi-offset-dir").textContent = offsetNote(c.offsetMs);
  $("kpi-cal-meta").textContent = "上次校准: " + c.lastCalibration + " · 自动间隔 " + c.interval;
  $("hero-drift-pill").textContent = offsetPill(c.offsetMs);
  $("hero-accuracy").textContent =
    c.p95Ms === undefined ? "误差范围 —" : "误差范围 ±" + c.p95Ms.toFixed(2) + "ms";
  $("hero-drift-rate").textContent =
    c.driftPpm === undefined ? "漂移率 —" : "漂移率 " + signed(c.driftPpm) + " ppm";
  const baseEl = $("kpi-base");
  baseEl.textContent = base ? base.addr : "—";
  baseEl.title = base ? base.addr : "";
  $("kpi-base-sub").textContent = base
    ? "Stratum " + base.stratum + " · RTT " + base.rttMs.toFixed(1) + " ms · 抖动 " + base.jitterMs.toFixed(2) + " ms"
    : c.servers.length > 0
      ? "本轮没有可用基准源"
      : "还没有配置 NTP 服务器";
  $("kpi-p95").textContent = fmtMs(c.p95Ms);
  $("kpi-p50").textContent = "P50 " + fmtMs(c.p50Ms) + " · P99 " + fmtMs(c.p99Ms);
  renderSampleChart();
  renderServerNodes(c.servers);
  renderTriggerFeed();
  renderCalibrateButton(c.busy);
}

function serverBadge(s: ServerRow): string {
  if (s.state === "base") {
    return '<span class="badge badge-brand"><span class="status-dot brand"></span>基准源</span>';
  }
  if (s.state === "err") {
    return `<span class="badge badge-err" title="${escapeHTML(s.err ?? "")}"><span class="status-dot err"></span>不可用</span>`;
  }
  if (s.state === "pending") {
    return '<span class="badge badge-muted"><span class="status-dot muted"></span>待采样</span>';
  }
  return '<span class="badge badge-ok"><span class="status-dot ok"></span>可用</span>';
}

function serverCell(label: string, value: string): string {
  return `<div><div class="server-sub-k">${label}</div><div class="server-sub-v">${value}</div></div>`;
}

function renderServerNodes(servers: ServerRow[]): void {
  const container = $("server-cards-container");
  if (servers.length === 0) {
    container.innerHTML =
      '<div class="console-empty-banner" style="grid-column:1 / -1">还没有配置 NTP 服务器</div>';
    return;
  }
  const dash = '<span class="muted">—</span>';
  container.innerHTML = servers
    .map((s) => {
      const ok = s.state === "base" || s.state === "ok";
      return (
        `<div class="server-node-card${s.state === "base" ? " is-base" : ""}">` +
        '<div class="server-node-top">' +
        `<div class="server-addr" title="${escapeHTML(s.addr)}">${escapeHTML(s.addr)}</div>` +
        serverBadge(s) +
        '</div><div class="server-telemetry-grid">' +
        serverCell("Stratum", ok ? String(s.stratum) : dash) +
        serverCell("Offset", ok ? signed(s.offsetMs) + "ms" : dash) +
        serverCell("RTT", ok ? s.rttMs.toFixed(1) + "ms" : dash) +
        serverCell("Jitter", ok ? s.jitterMs.toFixed(2) + "ms" : dash) +
        "</div></div>"
      );
    })
    .join("");
}

function triggerGrade(v: number): "micro" | "good" | "warn" {
  const abs = Math.abs(v);
  return abs <= 1 ? "micro" : abs <= 5 ? "good" : "warn";
}

function triggerGradeLabel(grade: "micro" | "good" | "warn"): string {
  if (grade === "micro") return "极致 (<1ms)";
  if (grade === "good") return "良好 (<5ms)";
  return "漂移超标";
}

function renderTriggerFeed(): void {
  const rows = triggerRuns.filter((r): r is RunRow & { skew: number } => r.skew !== null);
  if (rows.length === 0) {
    $("trigger-feed-list").innerHTML =
      '<div class="console-empty-banner">还没有定时触发的偏差样本</div>';
    return;
  }
  $("trigger-feed-list").innerHTML = rows
    .map((r) => {
      const task = taskList.tasks.find((t) => t.id === r.taskId);
      const name = task ? task.name : r.taskId;
      const grade = triggerGrade(r.skew);
      return (
        '<div class="trigger-feed-item">' +
        `<div style="font-weight:600;color:var(--kumo-ink-strong)" title="${escapeHTML(name)}">${escapeHTML(name)}</div>` +
        `<div><span class="mode-tag">${escapeHTML(r.mode)}</span></div>` +
        `<div class="mono num muted">${fmtTarget(r.scheduledMs)}</div>` +
        `<div class="mono num" style="font-weight:600;color:${grade === "micro" ? "var(--kumo-ok)" : "var(--kumo-warn)"}">${signed(r.skew)} ms</div>` +
        `<div class="mono num muted">${r.taskSkew === null ? "—" : signed(r.taskSkew) + " ms"}</div>` +
        `<div><span class="precision-pill ${grade}">${triggerGradeLabel(grade)}</span></div>` +
        "</div>"
      );
    })
    .join("");
}

function fmtTarget(ms: number): string {
  if (ms <= 0) return "—";
  const d = new Date(ms);
  const p = (v: number) => String(v).padStart(2, "0");
  return (
    p(d.getMonth() + 1) +
    "-" +
    p(d.getDate()) +
    " " +
    p(d.getHours()) +
    ":" +
    p(d.getMinutes()) +
    ":" +
    p(d.getSeconds())
  );
}

function setWaveformReadout(text: string, danger: boolean): void {
  const el = $("waveform-readout");
  el.className = "muted mono num" + (danger ? " danger-text" : "");
  el.textContent = text;
}

function renderSampleChart(): void {
  const svg = $("sample-chart-v2");
  const rectW = Math.round(svg.getBoundingClientRect().width);
  const w = rectW > 0 ? rectW : lastChartWidth || 760;
  const h = 200;
  lastChartWidth = w;
  svg.setAttribute("viewBox", "0 0 " + w + " " + h);
  const pad = { l: 50, r: 24, t: 24, b: 32 };
  const pw = Math.max(120, w - pad.l - pad.r);
  const ph = h - pad.t - pad.b;
  const samples = clockData ? clockData.samples : [];
  if (samples.length === 0) {
    svg.innerHTML = `<text x="${(w / 2).toFixed(1)}" y="${(h / 2).toFixed(1)}" text-anchor="middle" fill="#94a3b8" font-size="11" font-family="JetBrains Mono">本轮还没有采样数据</text>`;
    setWaveformReadout(clockData?.error ?? "本轮还没有采样数据", clockData?.error !== undefined);
    return;
  }
  const reference = clockData ? clockData.offsetMs : 0;
  const values = samples.map((s) => s.offsetMs).concat(reference);
  const lo = Math.min(...values) - 0.2;
  const hi = Math.max(...values) + 0.2;
  const yOf = (v: number) => pad.t + ph * (1 - (v - lo) / (hi - lo));
  const xOf = (i: number) =>
    samples.length > 1 ? pad.l + (pw * i) / (samples.length - 1) : pad.l + pw / 2;
  let out = "";
  for (let i = 0; i <= 3; i += 1) {
    const tv = lo + ((hi - lo) * i) / 3;
    const y = yOf(tv);
    out += `<line x1="${pad.l}" y1="${y.toFixed(1)}" x2="${w - pad.r}" y2="${y.toFixed(1)}" stroke="rgba(15,23,42,0.06)" stroke-width="1"/>`;
    out += `<text x="${pad.l - 8}" y="${(y + 4).toFixed(1)}" text-anchor="end" fill="#94a3b8" font-size="11" font-family="JetBrains Mono">${tv.toFixed(2)}</text>`;
  }
  const refY = yOf(reference);
  out += `<line x1="${pad.l}" y1="${refY.toFixed(1)}" x2="${w - pad.r}" y2="${refY.toFixed(1)}" stroke="#f6821f" stroke-width="1.5" stroke-dasharray="4 4"/>`;
  const pts = samples
    .map((s, i) => xOf(i).toFixed(1) + "," + yOf(s.offsetMs).toFixed(1))
    .join(" ");
  out += `<polyline fill="none" stroke="#056dff" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" points="${pts}"/>`;
  const hitW = Math.min(80, Math.max(40, pw / Math.max(1, samples.length)));
  samples.forEach((s, i) => {
    const x = xOf(i);
    const y = yOf(s.offsetMs);
    if (i === state.selectedSampleIdx) {
      const tipW = 84;
      const tipH = 22;
      const tipX = Math.max(pad.l, Math.min(w - pad.r - tipW, x - tipW / 2));
      const tipY = y - 30 < 4 ? y + 10 : y - 30;
      out += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="6" fill="#056dff" stroke="#ffffff" stroke-width="2.5"/>`;
      out += `<rect x="${tipX.toFixed(1)}" y="${tipY.toFixed(1)}" width="${tipW}" height="${tipH}" rx="4" fill="#0f172a"/>`;
      out += `<text x="${(tipX + tipW / 2).toFixed(1)}" y="${(tipY + 15).toFixed(1)}" text-anchor="middle" fill="#ffffff" font-size="11" font-family="JetBrains Mono">${signed(s.offsetMs)}ms</text>`;
    } else {
      out += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="4" fill="#ffffff" stroke="#056dff" stroke-width="2"/>`;
    }
    out += `<text x="${x.toFixed(1)}" y="${h - 8}" text-anchor="middle" fill="#64748b" font-size="11" font-family="JetBrains Mono">#${s.idx}</text>`;
    const hitX = Math.max(0, Math.min(w - hitW, x - hitW / 2));
    out += `<rect data-sample-idx="${i}" x="${hitX.toFixed(1)}" y="${pad.t}" width="${hitW.toFixed(1)}" height="${ph}" fill="transparent" style="cursor:pointer"/>`;
  });
  svg.innerHTML = out;
  const sel = samples[state.selectedSampleIdx] ?? samples[0];
  const error = clockData?.error;
  if (error !== undefined) {
    setWaveformReadout(error, true);
    return;
  }
  setWaveformReadout(
    sel ? `采样 #${sel.idx} · 偏移 ${signed(sel.offsetMs)} ms · RTT ${sel.rttMs.toFixed(1)} ms · 经多轮滤波` : "本轮还没有采样数据",
    false,
  );
}

function applyClock(next: ClockState): void {
  clockData = next;
  const count = next.samples.length;
  if (state.selectedSampleIdx > count - 1) state.selectedSampleIdx = Math.max(count - 1, 0);
  $("side-live-drift").textContent = signed(next.offsetMs) + " ms";
  renderTelemetry();
  if (state.page === "clock") renderClock();
}

async function refreshClock(): Promise<void> {
  const [next, runs] = await Promise.all([Pulse.clockState(), Pulse.listRuns("", TRIGGER_RUN_LIMIT)]);
  triggerRuns = runs;
  applyClock(next);
}

async function runCalibration(): Promise<void> {
  renderCalibrateButton(true);
  try {
    applyClock(await Pulse.sampleNow());
  } catch (err) {
    renderCalibrateButton(clockData?.busy ?? false);
    showErrorDialog("立即校准失败", err);
  }
}

function settingsDirty(): boolean {
  const view = settingsView;
  if (!view) return false;
  return (
    settingsDraft.scanDir.trim() !== view.scanDir ||
    settingsDraft.retentionDays !== view.retentionDays ||
    settingsDraft.calibrateMinutes !== view.calibrateMinutes ||
    normalizeServers(settingsDraft.servers) !== normalizeServers(view.servers)
  );
}

function normalizeServers(list: string[]): string {
  return list
    .map((s) => s.trim())
    .filter((s) => s !== "")
    .join("\n");
}

function adoptSettings(view: SettingsView, force = false): void {
  const clean = !settingsDirty();
  settingsView = view;
  if (force || clean) settingsDraft = toSettingsInput(view);
  renderSettings();
}

async function refreshSettings(): Promise<void> {
  adoptSettings(await Pulse.getSettings());
}

async function saveSettings(): Promise<void> {
  const btn = $<HTMLButtonElement>("btn-save-settings");
  btn.disabled = true;
  try {
    await Pulse.saveSettings(settingsDraft);
  } catch (err) {
    btn.disabled = false;
    showErrorDialog("保存设置失败", err);
    return;
  }
  await callOrReport("读取设置失败", async () => {
    adoptSettings(await Pulse.getSettings(), true);
  });
  renderSettings();
}

async function saveServerList(): Promise<void> {
  const btn = $<HTMLButtonElement>("btn-save-servers");
  const errEl = $("server-err");
  btn.disabled = true;
  errEl.textContent = "";
  try {
    const view = await Pulse.getSettings();
    await Pulse.saveSettings({ ...toSettingsInput(view), servers: [...state.serverDraft] });
  } catch (err) {
    errEl.textContent = errorText(err);
    btn.disabled = false;
    return;
  }
  btn.disabled = false;
  $("modal-servers").classList.remove("open");
}

const intervalLabel = (minutes: number): string =>
  minutes < 60 ? minutes + " 分钟" : minutes / 60 + " 小时";

function renderSettings(): void {
  const view = settingsView;
  $<HTMLInputElement>("set-scan-dir").value = settingsDraft.scanDir;
  $<HTMLInputElement>("set-days").value = String(settingsDraft.retentionDays);
  $<HTMLTextAreaElement>("set-servers").value = settingsDraft.servers.join("\n");
  $("set-days-chips").innerHTML = view
    ? view.retentionChoices
        .map(
          (days) =>
            `<button class="chip-btn${days === settingsDraft.retentionDays ? " active" : ""}" data-days="${days}" type="button">${days} 天</button>`,
        )
        .join("")
    : "";
  $("set-interval-seg").innerHTML = view
    ? view.intervalChoices
        .map(
          (minutes) =>
            `<button class="seg-btn${minutes === settingsDraft.calibrateMinutes ? " active" : ""}" data-min="${minutes}" type="button">${intervalLabel(minutes)}</button>`,
        )
        .join("")
    : "";
  const dirty = settingsDirty();
  const indicator = $("settings-dirty-indicator");
  const configError = view?.configError;
  if (configError) {
    indicator.className = "dirty-indicator";
    indicator.innerHTML = `<span class="status-dot err"></span><span class="danger-text">${escapeHTML(configError)}</span>`;
  } else {
    indicator.className = "dirty-indicator" + (dirty ? " has-changes" : "");
    indicator.innerHTML = dirty
      ? '<span class="status-dot warn"></span><span>发现未保存的配置更改</span>'
      : '<span class="status-dot ok"></span><span>配置已是最新状态</span>';
  }
  $("btn-discard-settings").style.display = dirty ? "" : "none";
  $<HTMLButtonElement>("btn-save-settings").disabled = !dirty;
}

async function openTaskDetail(id: string): Promise<void> {
  state.selectedTaskId = id;
  state.detailError = "";
  state.detailTab = "overview";
  state.detailReveal.clear();
  renderTasks();
  try {
    const detail = await Pulse.getTask(id, DETAIL_RUN_LIMIT);
    if (state.selectedTaskId !== id) return;
    state.detailTask = detail.task;
    state.detailRuns = detail.runs;
    state.detail = taskEditOf(detail.task);
    renderTasks();
    renderTaskDetail();
    $("modal-detail").classList.add("open");
  } catch (err) {
    if (state.selectedTaskId === id) state.selectedTaskId = null;
    renderTasks();
    showErrorDialog("打开任务详情失败", err);
  }
}

async function syncDetail(): Promise<void> {
  const id = state.selectedTaskId;
  if (!id || !state.detail || isDetailDirty()) return;
  const detail = await Pulse.getTask(id, DETAIL_RUN_LIMIT);
  if (state.selectedTaskId !== id) return;
  state.detailTask = detail.task;
  state.detailRuns = detail.runs;
  state.detail = taskEditOf(detail.task);
  renderTasks();
  renderTaskDetail();
}

function closeTaskDetail(): void {
  $("modal-detail").classList.remove("open");
  state.selectedTaskId = null;
  state.detail = null;
  state.detailTask = null;
  state.detailRuns = [];
  state.detailError = "";
  state.detailReveal.clear();
  renderTasks();
}

async function applyTasksChanged(): Promise<void> {
  await refreshTasks();
  if (state.page === "logs") {
    if (taskList.tasks.some((t) => t.id === state.logTaskId)) renderLogs();
    else await refreshLogRuns();
  }
  if (state.page === "clock") renderClock();
  const id = state.selectedTaskId;
  if (!id) return;
  if (!taskList.tasks.some((t) => t.id === id)) {
    closeTaskDetail();
    return;
  }
  if (!$("modal-detail").classList.contains("open")) return;
  await syncDetail();
}

function draftValue(d: TaskEdit, p: ParamRow): string {
  return d.values[p.key] ?? "";
}

function isDetailDirty(): boolean {
  const d = state.detail;
  const t = state.detailTask;
  if (!d || !t || d.id !== t.id) return false;
  if (d.name !== t.name || d.cron !== t.cron || d.mode !== t.mode) return true;
  return t.params.some((p) => draftValue(d, p) !== p.value);
}

function renderTaskDetail(): void {
  const d = state.detail;
  const t = state.detailTask;
  if (!d || !t) return;
  const dirty = isDetailDirty();
  $("detail-title").textContent = t.name;
  $("detail-kind").innerHTML = `<span class="kind-tag ${t.kind}">${t.kind}</span>`;
  $("detail-status").innerHTML = badgeHTML(t.running ? "running" : t.status);
  document.querySelectorAll<HTMLElement>("#detail-tabs .m-tab").forEach((tab) => {
    tab.classList.toggle("active", tab.dataset.tab === state.detailTab);
  });
  let body: string;
  if (state.detailTab === "overview") body = detailOverviewHTML(t);
  else if (state.detailTab === "schedule") body = detailScheduleHTML(d, t);
  else body = detailParamsHTML(d, t);
  $("detail-body").innerHTML = body;
  $("detail-hint").textContent = state.detailError || (dirty ? "有未保存的更改" : "");
  $("detail-hint").className = "hint" + (state.detailError ? " danger-text" : "");
  $("btn-discard-detail").style.display = dirty ? "" : "none";
  $<HTMLButtonElement>("btn-save-detail").disabled = !dirty;
}

function detailOverviewHTML(t: TaskRow): string {
  const runAction = t.running
    ? '<button class="btn btn-sm btn-danger" id="detail-stop" type="button">停止运行</button>'
    : `<button class="btn btn-sm" id="detail-run" type="button">${zapIcon(13)}立即运行一次</button>`;
  let body =
    '<div class="detail-action-bar"><div class="detail-action-group">' +
    runAction +
    '<button class="btn btn-sm btn-accent-soft" id="detail-logs" type="button">查看运行日志</button>' +
    '<button class="btn btn-sm btn-danger" id="detail-delete" type="button">删除任务</button></div>' +
    `<div class="detail-enable"><span>启用调度</span><button class="switch${t.enabled ? " on" : ""}" id="detail-enable" type="button" aria-label="${t.enabled ? "停用任务" : "启用任务"}"></button></div></div>`;
  if (t.status === "serve_abnormal") {
    body +=
      '<div class="banner banner-danger" style="justify-content:space-between"><span class="banner-main"><span class="status-dot err"></span><span>serve 进程连续失败，已暂停并等待手动恢复</span></span><button class="btn btn-xs" id="detail-resume-serve" type="button">恢复 serve</button></div>';
  }
  body +=
    '<div class="detail-obs-grid">' +
    `<div class="obs-cell"><span class="obs-k">任务类型</span><span class="obs-v mono">${t.kind}</span></div>` +
    `<div class="obs-cell"><span class="obs-k">元数据来源</span><span class="obs-v">${t.kind === "exe" ? "describe 子命令" : "文件头部注释"}</span></div>` +
    `<div class="obs-cell"><span class="obs-k">运行模式</span><span class="obs-v mono">${t.mode}</span></div>` +
    `<div class="obs-cell"><span class="obs-k">最近执行耗时</span><span class="obs-v mono num">${t.duration}</span></div>` +
    (t.serveState
      ? `<div class="obs-cell full"><span class="obs-k">serve 状态</span><span class="obs-v mono">${escapeHTML(t.serveState)}</span></div>`
      : "") +
    `<div class="obs-cell full"><span class="obs-k">任务文件路径</span><span class="obs-v mono">${escapeHTML(t.path)}</span></div></div>`;
  const recent = state.detailRuns.slice(0, 3);
  body += '<div class="detail-section"><h3 class="section-kicker">近期执行历史</h3>';
  body +=
    recent.length > 0
      ? '<div class="mini-runs">' +
        recent
          .map(
            (r) =>
              `<div class="mini-run-row"><span class="mono num">${r.time}</span>${badgeHTML(r.status)}` +
              `<span class="mono num muted">${r.duration}</span>` +
              `<span class="mono num accent-text" style="margin-left:auto">${r.skew === null ? "手动触发" : "Δ " + signed(r.skew) + " ms"}</span>` +
              `<button class="btn btn-xs btn-accent-soft" data-jump-run="${escapeHTML(r.id)}" type="button">输出</button></div>`,
          )
          .join("") +
        "</div>"
      : '<div class="muted">暂无运行记录</div>';
  body += "</div>";
  return body;
}

function detailScheduleHTML(d: TaskEdit, t: TaskRow): string {
  let body =
    '<div class="field"><label class="field-label" for="d-name">任务显示名</label>' +
    `<input class="input" id="d-name" value="${escapeHTML(d.name)}" maxlength="64"></div>` +
    '<div class="field"><label class="field-label" for="d-cron">Cron 表达式 (秒 分 时 日 月 周)</label>' +
    `<input class="input mono" id="d-cron" value="${escapeHTML(d.cron)}">` +
    '<div class="field-desc">6 段：秒 分 时 日 月 周（按本机时区）；5 段等价于秒位补 0；留空 = 使用任务声明值</div></div>';
  if (t.modeCap === "both") {
    body +=
      '<div class="field"><span class="field-label">运行模式</span><div class="segmented" id="d-mode-seg">' +
      `<button class="seg-btn${d.mode === "serve" ? " active" : ""}" data-dmode="serve" type="button">常驻 serve 模式</button>` +
      `<button class="seg-btn${d.mode === "exec" ? " active" : ""}" data-dmode="exec" type="button">按次 exec 模式</button></div></div>`;
  }
  return body;
}

function detailParamsHTML(d: TaskEdit, t: TaskRow): string {
  if (t.params.length === 0) return '<div class="console-empty-banner">该任务未声明任何运行参数</div>';
  return t.params
    .map((p, idx) => {
      const value = draftValue(d, p);
      let ctrl: string;
      if (p.type === "bool") {
        ctrl = `<button class="switch${value === "true" ? " on" : ""}" data-pbool="${idx}" type="button" aria-label="切换 ${escapeHTML(p.label)}"></button>`;
      } else if (p.type === "select") {
        ctrl = `<select class="select" data-pidx="${idx}">${(p.options ?? [])
          .map((o) => `<option value="${escapeHTML(o)}"${o === value ? " selected" : ""}>${escapeHTML(o)}</option>`)
          .join("")}</select>`;
      } else {
        const revealed = state.detailReveal.has(p.key);
        const type = p.secret && !revealed ? "password" : "text";
        ctrl =
          `<div class="field-row" style="flex-wrap:nowrap"><input class="input" style="flex:1" data-pidx="${idx}" type="${type}" value="${escapeHTML(value)}">` +
          (p.secret
            ? `<button class="btn btn-sm" data-preveal="${idx}" type="button">${revealed ? "隐藏" : "显示"}</button>`
            : "") +
          "</div>";
      }
      const req = p.required ? ' <span class="danger-text">*</span>' : "";
      return `<div class="field"><label class="field-label">${escapeHTML(p.label)}${req}</label>${ctrl}</div>`;
    })
    .join("");
}

function setConfirmBusy(busy: boolean): void {
  $<HTMLButtonElement>("btn-confirm-ok").disabled = busy;
  $<HTMLButtonElement>("btn-confirm-cancel").disabled = busy;
  if (!pendingConfirm) return;
  $("btn-confirm-ok").textContent = busy
    ? (pendingConfirm.busyLabel ?? pendingConfirm.okLabel)
    : pendingConfirm.okLabel;
}

function openConfirm(
  title: string,
  msg: string,
  okLabel: string,
  onOk: () => void | Promise<void>,
  busyLabel?: string,
  failureTitle?: string,
): void {
  errorDialogOpen = false;
  pendingConfirm = { title, message: msg, okLabel, busyLabel, failureTitle, onOk };
  $("confirm-title").textContent = title;
  $("confirm-msg").textContent = msg;
  $("btn-confirm-ok").textContent = okLabel;
  $("btn-confirm-cancel").style.display = "";
  setConfirmBusy(false);
  $("modal-confirm").classList.add("open");
}

function errorDialogMessage(spec: { message: string; count: number }): string {
  return spec.count > 1 ? spec.message + "（同类错误已合并显示，共 " + spec.count + " 次）" : spec.message;
}

function showErrorDialog(title: string, err: unknown): void {
  const message = errorText(err);
  const now = Date.now();
  const shown = errorDialogState;
  if (
    errorDialogOpen &&
    shown !== null &&
    shown.title === title &&
    shown.message === message &&
    now - shown.at < ERROR_DIALOG_WINDOW_MS
  ) {
    shown.count += 1;
    shown.at = now;
    $("confirm-msg").textContent = errorDialogMessage(shown);
    return;
  }
  const spec = { title, message, count: 1, at: now };
  errorDialogState = spec;
  openConfirm(title, errorDialogMessage(spec), "关闭", () => {});
  errorDialogOpen = true;
  $("btn-confirm-cancel").style.display = "none";
}

async function runConfirmAction(spec: ConfirmSpec): Promise<void> {
  setConfirmBusy(true);
  try {
    await spec.onOk();
  } catch (err) {
    openConfirm(spec.failureTitle ?? "操作失败", errorText(err), "关闭", () => {});
    $("btn-confirm-cancel").style.display = "none";
    return;
  }
  pendingConfirm = null;
  $("modal-confirm").classList.remove("open");
}

function confirmDelete(id: string): void {
  const t = taskList.tasks.find((x) => x.id === id);
  if (!t) return;
  openConfirm(
    "删除任务「" + t.name + "」？",
    "将一并删除该任务的全部运行历史、日志目录和磁盘上的任务文件：" + t.path + "。此操作不可恢复。",
    "删除任务",
    () => Pulse.deleteTask(id),
    "删除中…",
    "删除任务失败",
  );
}

async function saveTaskDetail(): Promise<void> {
  const d = state.detail;
  const t = state.detailTask;
  if (!d || !t) return;
  const btn = $<HTMLButtonElement>("btn-save-detail");
  btn.disabled = true;
  try {
    await Pulse.saveTask({
      id: d.id,
      name: d.name.trim() || t.name,
      cron: d.cron.trim(),
      mode: d.mode,
      values: { ...d.values },
    });
  } catch (err) {
    btn.disabled = false;
    showErrorDialog("保存任务失败", err);
    return;
  }
  try {
    const detail = await Pulse.getTask(d.id, DETAIL_RUN_LIMIT);
    if (state.selectedTaskId !== d.id) return;
    state.detailTask = detail.task;
    state.detailRuns = detail.runs;
    state.detail = taskEditOf(detail.task);
    renderTasks();
    renderTaskDetail();
  } catch (err) {
    btn.disabled = false;
    showErrorDialog("重新读取任务详情失败", err);
  }
}

async function probeAddTask(): Promise<void> {
  const path = $<HTMLInputElement>("add-path").value.trim();
  if (!path) {
    $("add-err").textContent = "请先输入 .lua 或 .exe 文件路径";
    return;
  }
  const btn = $<HTMLButtonElement>("btn-probe-add");
  btn.disabled = true;
  try {
    const probed = await Pulse.probeTask(path);
    state.addProbed = probed;
    $("add-err").textContent = "";
    $("add-probed-box").style.display = "flex";
    $("add-probed-tags").innerHTML = `<span class="kind-tag ${probed.kind}">${probed.kind}</span><span class="mode-tag">${probed.mode}</span>`;
    $<HTMLInputElement>("add-name").value = probed.name;
    $("add-probed-cron").textContent = probed.cron;
    $("add-probed-params").textContent = probed.params.length + " 项";
    $("add-probed-desc").textContent = probed.desc;
    $<HTMLButtonElement>("btn-confirm-add").disabled = false;
  } catch (err) {
    state.addProbed = null;
    $("add-probed-box").style.display = "none";
    $<HTMLButtonElement>("btn-confirm-add").disabled = true;
    showErrorDialog("读取任务元数据失败", err);
  } finally {
    btn.disabled = false;
  }
}

async function confirmAddTask(): Promise<void> {
  const probed = state.addProbed;
  if (!probed) return;
  const btn = $<HTMLButtonElement>("btn-confirm-add");
  btn.disabled = true;
  try {
    await Pulse.addTask(probed.path, $<HTMLInputElement>("add-name").value.trim());
  } catch (err) {
    btn.disabled = false;
    showErrorDialog("添加任务失败", err);
    return;
  }
  state.addProbed = null;
  $("modal-add").classList.remove("open");
}

function renderServerDraft(): void {
  $("server-draft-list").innerHTML = state.serverDraft
    .map(
      (addr, idx) =>
        '<div class="server-draft-item">' +
        `<input class="input mono" data-server-idx="${idx}" value="${escapeHTML(addr)}" style="flex:1">` +
        `<button class="btn btn-xs" data-server-up="${idx}"${idx === 0 ? " disabled" : ""} type="button">↑</button>` +
        `<button class="btn btn-xs btn-danger" data-server-del="${idx}"${state.serverDraft.length <= 1 ? " disabled" : ""} type="button">移除</button></div>`,
    )
    .join("");
}

function tickClock(): void {
  const now = new Date();
  const bj = new Date(now.getTime() + (now.getTimezoneOffset() + 480) * 60000);
  const hh = String(bj.getHours()).padStart(2, "0");
  const mm = String(bj.getMinutes()).padStart(2, "0");
  const ss = String(bj.getSeconds()).padStart(2, "0");
  const calibrated = new Date(bj.getTime() + (clockData ? clockData.offsetMs : 0));
  const clockText = hh + ":" + mm + ":" + ss;
  const msText = "." + String(calibrated.getMilliseconds()).padStart(3, "0");
  $("side-live-time").textContent = clockText;
  $("side-live-ms").textContent = msText;
  $("hero-live-time").textContent = clockText;
  $("hero-live-ms").textContent = msText;
}

function wireEvents(): void {
  $("nav-list").addEventListener("click", (e) => {
    const btn = (e.target as HTMLElement).closest<HTMLElement>(".nav-item");
    if (btn?.dataset.page) switchPage(btn.dataset.page as PageId);
  });

  $<HTMLInputElement>("task-search").addEventListener("input", (e) => {
    state.search = (e.target as HTMLInputElement).value;
    renderTasks();
  });
  $<HTMLSelectElement>("task-kind-select").addEventListener("change", (e) => {
    state.kind = (e.target as HTMLSelectElement).value;
    renderTasks();
  });
  $("task-status-seg").addEventListener("click", (e) => {
    const b = (e.target as HTMLElement).closest<HTMLElement>(".seg-btn");
    if (!b?.dataset.status) return;
    state.status = b.dataset.status;
    document
      .querySelectorAll<HTMLElement>("#task-status-seg .seg-btn")
      .forEach((x) => x.classList.toggle("active", x === b));
    renderTasks();
  });
  $("btn-clear-task-filter").addEventListener("click", () => {
    state.search = "";
    state.kind = "all";
    state.status = "all";
    $<HTMLInputElement>("task-search").value = "";
    $<HTMLSelectElement>("task-kind-select").value = "all";
    document
      .querySelectorAll<HTMLElement>("#task-status-seg .seg-btn")
      .forEach((x, i) => x.classList.toggle("active", i === 0));
    renderTasks();
  });
  $("btn-view-matrix").addEventListener("click", () => setViewMode("matrix"));
  $("btn-view-streamline").addEventListener("click", () => setViewMode("streamline"));
  const handleTaskAction = (e: Event): void => {
    const target = e.target as HTMLElement;
    const actBtn = target.closest<HTMLElement>("[data-act]");
    if (actBtn) {
      e.stopPropagation();
      const id = actBtn.dataset.id;
      if (!id) return;
      const act = actBtn.dataset.act;
      if (act === "logs") {
        state.logTaskId = id;
        state.logRunId = "";
        switchPage("logs");
        return;
      }
      if (act === "del") {
        confirmDelete(id);
        return;
      }
      if (act === "detail") {
        void openTaskDetail(id);
        return;
      }
      const t = taskList.tasks.find((x) => x.id === id);
      if (!t) return;
      if (act === "toggle") {
        const next = !t.enabled;
        actBtn.classList.toggle("on", next);
        actBtn.setAttribute("aria-label", next ? "停用任务" : "启用任务");
        pendingToggles.set(id, next);
        void Pulse.setEnabled(id, next).then(
          () => {
            void refreshTasks().catch((err) => showErrorDialog("刷新任务列表失败", err));
          },
          (err) => {
            pendingToggles.delete(id);
            actBtn.classList.toggle("on", t.enabled);
            actBtn.setAttribute("aria-label", t.enabled ? "停用任务" : "启用任务");
            showErrorDialog("切换启用状态失败", err);
          },
        );
      }
      if (act === "run") {
        void callOrReport("运行任务失败", () => Pulse.runNow(id));
      }
      if (act === "stop") {
        void callOrReport("停止任务失败", () => Pulse.stop(id));
      }
      return;
    }
    const card = target.closest<HTMLElement>("[data-task-id]");
    if (card?.dataset.taskId) void openTaskDetail(card.dataset.taskId);
  };
  $("task-matrix-container").addEventListener("click", handleTaskAction);
  $("task-streamline-container").addEventListener("click", handleTaskAction);

  $("detail-tabs").addEventListener("click", (e) => {
    const tab = (e.target as HTMLElement).closest<HTMLElement>(".m-tab");
    const name = tab?.dataset.tab;
    if (name !== "overview" && name !== "schedule" && name !== "params") return;
    state.detailTab = name;
    renderTaskDetail();
  });

  $("detail-body").addEventListener("input", (e) => {
    const d = state.detail;
    if (!d) return;
    const target = e.target as HTMLInputElement | HTMLSelectElement;
    if (target.id === "d-name") d.name = target.value;
    if (target.id === "d-cron") d.cron = target.value;
    if (target.dataset.pidx !== undefined) {
      const p = detailParam(Number(target.dataset.pidx));
      if (p) d.values[p.key] = target.value;
    }
    state.detailError = "";
    const dirty = isDetailDirty();
    $("detail-hint").textContent = dirty ? "有未保存的更改" : "";
    $("detail-hint").className = "hint";
    $("btn-discard-detail").style.display = dirty ? "" : "none";
    $<HTMLButtonElement>("btn-save-detail").disabled = !dirty;
  });
  $("detail-body").addEventListener("click", (e) => {
    const d = state.detail;
    const t = state.detailTask;
    if (!d || !t) return;
    const target = e.target as HTMLElement;
    if (target.id === "detail-run") {
      void callOrReport("运行任务失败", () => Pulse.runNow(t.id));
    }
    if (target.id === "detail-stop") {
      void callOrReport("停止任务失败", () => Pulse.stop(t.id));
    }
    if (target.id === "detail-enable") {
      void callOrReport("切换启用状态失败", () => Pulse.setEnabled(t.id, !t.enabled));
    }
    if (target.id === "detail-resume-serve") {
      void callOrReport("恢复 serve 失败", () => Pulse.resumeServe(t.id));
    }
    if (target.id === "detail-delete") {
      confirmDelete(t.id);
    }
    if (target.id === "detail-logs" || target.dataset.jumpRun) {
      if (isDetailDirty()) {
        state.detailError = "有未保存的更改，先保存或放弃再离开";
        renderTaskDetail();
        return;
      }
      $("modal-detail").classList.remove("open");
      state.logTaskId = t.id;
      if (target.dataset.jumpRun) state.logRunId = target.dataset.jumpRun;
      switchPage("logs");
    }
    if (target.dataset.dmode) {
      d.mode = target.dataset.dmode;
      renderTaskDetail();
    }
    if (target.dataset.pbool !== undefined) {
      const p = detailParam(Number(target.dataset.pbool));
      if (p) {
        const current = d.values[p.key] ?? p.value;
        d.values[p.key] = current === "true" ? "false" : "true";
        renderTaskDetail();
      }
    }
    if (target.dataset.preveal !== undefined) {
      const p = detailParam(Number(target.dataset.preveal));
      if (p) {
        if (state.detailReveal.has(p.key)) state.detailReveal.delete(p.key);
        else state.detailReveal.add(p.key);
        renderTaskDetail();
      }
    }
  });
  $("btn-close-detail").addEventListener("click", () => {
    const d = state.detail;
    if (!d) return;
    if (isDetailDirty()) {
      state.detailError = "有未保存的更改，先保存或放弃再关闭";
      renderTaskDetail();
      return;
    }
    $("modal-detail").classList.remove("open");
  });
  $("btn-discard-detail").addEventListener("click", () => {
    if (state.detail) void openTaskDetail(state.detail.id);
  });
  $("btn-save-detail").addEventListener("click", () => {
    void saveTaskDetail();
  });

  $("btn-open-add").addEventListener("click", () => {
    state.addProbed = null;
    $<HTMLInputElement>("add-path").value = "";
    $<HTMLInputElement>("add-name").value = "";
    $("add-err").textContent = "";
    $("add-probed-box").style.display = "none";
    $<HTMLButtonElement>("btn-confirm-add").disabled = true;
    $("modal-add").classList.add("open");
  });
  ["btn-cancel-add", "btn-close-add-x"].forEach((id) => {
    $(id).addEventListener("click", () => $("modal-add").classList.remove("open"));
  });
  $("btn-probe-add").addEventListener("click", () => {
    void probeAddTask();
  });
  $("btn-confirm-add").addEventListener("click", () => {
    void confirmAddTask();
  });

  $<HTMLSelectElement>("log-task-select").addEventListener("change", (e) => {
    state.logTaskId = (e.target as HTMLSelectElement).value;
    state.logRunId = "";
    void refreshLogRuns().catch((err) => showErrorDialog("加载运行记录失败", err));
  });
  $("log-run-list").addEventListener("click", (e) => {
    const item = (e.target as HTMLElement).closest<HTMLElement>(".run-card-item");
    if (item?.dataset.run) {
      void selectLogRun(item.dataset.run).catch((err) => showErrorDialog("读取运行输出失败", err));
    }
  });
  $<HTMLInputElement>("log-search-input").addEventListener("input", (e) => {
    state.logKeyword = (e.target as HTMLInputElement).value;
    renderLogs();
  });
  $<HTMLInputElement>("log-only-err").addEventListener("change", (e) => {
    state.logOnlyErr = (e.target as HTMLInputElement).checked;
    renderLogs();
  });
  $<HTMLInputElement>("log-follow").addEventListener("change", (e) => {
    state.logFollow = (e.target as HTMLInputElement).checked;
    logFollowHeld = false;
    renderLogWindow(logEmptyMessage());
  });
  $("terminal-body").addEventListener("scroll", onLogScroll);
  $("btn-copy-logs").addEventListener("click", () => {
    const run = logRuns.find((r) => r.id === state.logRunId);
    if (!run) return;
    const cleared = state.clearedRuns.has(run.id);
    const output = logOutput && logOutput.runId === run.id ? logOutput : null;
    const lines = output && !cleared ? output.lines : [];
    const text = lines.map((l) => `[${l.ts}] [${l.stream}] ${l.text}`).join("\n");
    const btn = $<HTMLButtonElement>("btn-copy-logs");
    const clipboard = navigator.clipboard;
    if (!clipboard) {
      showErrorDialog("复制日志失败", new Error("当前运行环境不支持剪贴板"));
      return;
    }
    void clipboard.writeText(text).then(
      () => {
        btn.textContent = "已复制！";
        if (logCopyResetTimer !== null) window.clearTimeout(logCopyResetTimer);
        logCopyResetTimer = window.setTimeout(() => {
          logCopyResetTimer = null;
          btn.textContent = copyLogLabel();
        }, 1500);
      },
      (err) => showErrorDialog("复制日志失败", err),
    );
  });
  $("btn-clear-logs").addEventListener("click", () => {
    const taskId = state.logTaskId;
    const runId = state.logRunId;
    if (!runId) return;
    openConfirm(
      "清空本次运行输出？",
      "将删除 " + runId + " 的全部输出日志，运行历史记录保留。此操作不可撤销。",
      "清空输出",
      async () => {
        await Pulse.clearLog(taskId, runId);
        state.clearedRuns.add(runId);
        if (state.logTaskId === taskId && state.logRunId === runId) {
          await loadLogOutput();
          renderLogs();
        }
      },
      "清空中…",
      "清空运行输出失败",
    );
  });

  $("sample-chart-v2").addEventListener("click", (e) => {
    const target = e.target as HTMLElement;
    if (target.dataset.sampleIdx !== undefined) {
      state.selectedSampleIdx = Number(target.dataset.sampleIdx);
      renderSampleChart();
    }
  });
  if (typeof ResizeObserver !== "undefined") {
    const chartSvg = $("sample-chart-v2");
    new ResizeObserver(() => {
      if (state.page !== "clock") return;
      const nextW = Math.round(chartSvg.getBoundingClientRect().width);
      if (nextW > 0 && nextW !== lastChartWidth) renderSampleChart();
    }).observe(chartSvg);
  } else {
    window.addEventListener("resize", () => {
      if (state.page === "clock") renderSampleChart();
    });
  }
  $("btn-calibrate").addEventListener("click", () => {
    void runCalibration();
  });
  $("btn-edit-servers").addEventListener("click", () => {
    state.serverDraft = clockData ? clockData.servers.map((s) => s.addr) : [];
    $<HTMLInputElement>("server-new-input").value = "";
    $("server-err").textContent = "";
    renderServerDraft();
    $("modal-servers").classList.add("open");
  });
  $("server-draft-list").addEventListener("input", (e) => {
    const input = e.target as HTMLInputElement;
    if (input.dataset.serverIdx === undefined) return;
    state.serverDraft[Number(input.dataset.serverIdx)] = input.value;
  });
  $("server-draft-list").addEventListener("click", (e) => {
    const target = e.target as HTMLElement;
    if (target.dataset.serverUp !== undefined) {
      const i = Number(target.dataset.serverUp);
      const current = state.serverDraft[i];
      const previous = state.serverDraft[i - 1];
      if (current !== undefined && previous !== undefined) {
        state.serverDraft[i - 1] = current;
        state.serverDraft[i] = previous;
        renderServerDraft();
      }
    }
    if (target.dataset.serverDel !== undefined && state.serverDraft.length > 1) {
      state.serverDraft.splice(Number(target.dataset.serverDel), 1);
      renderServerDraft();
    }
  });
  document.querySelectorAll<HTMLElement>(".preset-server-chip").forEach((chip) => {
    chip.addEventListener("click", () => {
      const addr = chip.dataset.addr;
      if (!addr) return;
      state.serverDraft.push(addr);
      renderServerDraft();
    });
  });
  $("btn-add-server").addEventListener("click", () => {
    const value = $<HTMLInputElement>("server-new-input").value.trim();
    if (!value) return;
    state.serverDraft.push(value);
    $<HTMLInputElement>("server-new-input").value = "";
    renderServerDraft();
  });
  $("btn-cancel-servers").addEventListener("click", () => $("modal-servers").classList.remove("open"));
  $("btn-save-servers").addEventListener("click", () => {
    void saveServerList();
  });

  $<HTMLInputElement>("set-scan-dir").addEventListener("input", (e) => {
    settingsDraft.scanDir = (e.target as HTMLInputElement).value;
    renderSettings();
  });
  $<HTMLInputElement>("set-days").addEventListener("input", (e) => {
    settingsDraft.retentionDays = Number((e.target as HTMLInputElement).value);
    renderSettings();
  });
  $<HTMLTextAreaElement>("set-servers").addEventListener("input", (e) => {
    settingsDraft.servers = (e.target as HTMLTextAreaElement).value.split("\n");
    renderSettings();
  });
  $("set-days-chips").addEventListener("click", (e) => {
    const b = (e.target as HTMLElement).closest<HTMLElement>("[data-days]");
    if (!b?.dataset.days) return;
    settingsDraft.retentionDays = Number(b.dataset.days);
    renderSettings();
  });
  $("set-interval-seg").addEventListener("click", (e) => {
    const b = (e.target as HTMLElement).closest<HTMLElement>(".seg-btn");
    if (b) {
      settingsDraft.calibrateMinutes = Number(b.dataset.min);
      renderSettings();
    }
  });
  $("btn-discard-settings").addEventListener("click", () => {
    if (!settingsView) return;
    settingsDraft = toSettingsInput(settingsView);
    renderSettings();
  });
  $("btn-save-settings").addEventListener("click", () => {
    void saveSettings();
  });
  $("btn-reset-default").addEventListener("click", () => {
    openConfirm(
      "恢复默认设置？",
      "扫描目录、日志保留天数、自动校准间隔与默认 NTP 服务器将填入初始值，保存后生效。",
      "恢复默认",
      () => {
        const view = settingsView;
        if (!view) return;
        settingsDraft = { ...view.defaults, servers: [...view.defaults.servers] };
        renderSettings();
      },
    );
  });

  $("btn-confirm-cancel").addEventListener("click", () => {
    pendingConfirm = null;
    errorDialogOpen = false;
    $("modal-confirm").classList.remove("open");
  });
  $("btn-confirm-ok").addEventListener("click", () => {
    const spec = pendingConfirm;
    errorDialogOpen = false;
    if (!spec) {
      $("modal-confirm").classList.remove("open");
      return;
    }
    if (!spec.busyLabel) {
      pendingConfirm = null;
      $("modal-confirm").classList.remove("open");
      void spec.onOk();
      return;
    }
    void runConfirmAction(spec);
  });
}

export function mountApp(root: HTMLElement): void {
  root.innerHTML = SHELL_HTML;
  wireEvents();
  renderTasks();
  tickClock();
  events.tasksChanged.on(() => {
    void applyTasksChanged().catch((err) => showErrorDialog("刷新任务列表失败", err));
  });
  events.runsChanged.on((ev) => {
    if (state.page === "logs" && ev.taskId === state.logTaskId) {
      void refreshLogRuns().catch((err) => showErrorDialog("刷新运行记录失败", err));
    }
    if (state.page === "clock" && ev.state === "finished") {
      void refreshClock().catch((err) => showErrorDialog("刷新授时状态失败", err));
    }
  });
  events.clockChanged.on(() => {
    void refreshClock().catch((err) => showErrorDialog("刷新授时状态失败", err));
  });
  events.settingsChanged.on(() => {
    void refreshSettings().catch((err) => showErrorDialog("刷新设置失败", err));
  });
  events.pageRequested.on((ev) => {
    const page = ev.page as PageId;
    if (page !== "tasks" && page !== "logs" && page !== "clock" && page !== "settings") return;
    switchPage(page);
  });
  void refreshTasks().catch((err) => showErrorDialog("加载任务列表失败", err));
  void refreshClock().catch((err) => showErrorDialog("加载授时状态失败", err));
  void refreshSettings().catch((err) => showErrorDialog("加载设置失败", err));
  window.setInterval(tickClock, 200);
  window.setInterval(() => {
    if (state.page === "tasks") refreshTaskLive();
  }, 1000);
}
