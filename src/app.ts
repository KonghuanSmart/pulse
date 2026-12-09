import type {
  ClockState,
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
import { $, badgeHTML, fmtCountdown, fmtSkew, signed } from "./ui";

type PageId = "tasks" | "logs" | "clock" | "settings";

interface AppState {
  page: PageId;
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

let settingsView: SettingsView | null = null;
let settingsDraft: SettingsInput = { scanDir: "", retentionDays: 0, calibrateMinutes: 0, servers: [] };
let settingsConflict = false;
let pendingConfirm: ConfirmSpec | null = null;
let lastChartWidth = 0;
let taskList: TaskList = { tasks: [], runningCount: 0, syncing: false };
let listSeq = 0;
let clockData: ClockState | null = null;
let triggerRuns: RunRow[] = [];
let logRuns: RunRow[] = [];
let logOutput: RunOutput | null = null;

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

function renderTasks(): void {
  updateRunningBadge();
  $("task-syncing").style.display = taskList.syncing ? "" : "none";
  const q = state.search.trim().toLowerCase();
  const rows = taskList.tasks.filter((t) => {
    if (state.kind !== "all" && t.kind !== state.kind) return false;
    if (state.status === "enabled" && !t.enabled) return false;
    if (state.status === "disabled" && t.enabled) return false;
    if (state.status === "running" && !t.running) return false;
    if (state.status === "failed" && t.status !== "failed" && t.status !== "serve_abnormal") return false;
    if (q && !t.name.toLowerCase().includes(q) && !t.path.toLowerCase().includes(q)) return false;
    return true;
  });
  $("task-count").textContent = "共 " + rows.length + " / " + taskList.tasks.length + " 项";
  const tbody = $("tasks-tbody");
  $("tasks-empty").style.display = rows.length === 0 ? "flex" : "none";
  tbody.innerHTML = rows
    .map((t) => {
      const upcoming = t.nextAtMs > 0;
      const nextSub = t.enabled ? (upcoming ? fmtCountdown(remainingSec(t)) : "—") : "已停用";
      const nextCls = t.enabled && upcoming ? "accent-text" : "muted";
      const status = t.running ? "running" : t.status;
      const dur = t.running ? "进行中" : t.duration;
      const runBtn = t.running
        ? `<button class="btn btn-xs btn-danger" data-act="stop" data-id="${t.id}" type="button">停止</button>`
        : `<button class="btn btn-xs" data-act="run" data-id="${t.id}" type="button">运行</button>`;
      return (
        `<tr data-id="${t.id}" class="${state.selectedTaskId === t.id ? "selected" : ""}">` +
        `<td><div class="task-cell-title"><span>${t.name}</span><span class="mode-tag">${t.mode}</span></div>` +
        `<div class="task-cell-cron">${t.cron}</div></td>` +
        `<td><span class="kind-tag ${t.kind}">${t.kind}</span></td>` +
        `<td class="col-center"><button class="switch ${t.enabled ? "on" : ""}" data-act="toggle" data-id="${t.id}" type="button" aria-label="切换启用"></button></td>` +
        `<td class="col-end"><div class="mono num">${t.enabled ? t.next : "—"}</div><div class="next-sub mono num ${nextCls}">${nextSub}</div></td>` +
        `<td>${badgeHTML(status)}</td>` +
        `<td class="col-end">${fmtSkew(t.skewMs)}</td>` +
        `<td class="col-end mono num">${dur}</td>` +
        `<td class="col-end"><div class="row-actions">${runBtn}` +
        `<button class="btn btn-xs btn-accent-soft" data-act="logs" data-id="${t.id}" type="button">日志</button>` +
        `<button class="btn btn-xs btn-danger" data-act="del" data-id="${t.id}" type="button">删除</button></div></td>` +
        `</tr>`
      );
    })
    .join("");
}

async function loadLogOutput(): Promise<void> {
  const taskId = state.logTaskId;
  const runId = state.logRunId;
  if (!runId) {
    logOutput = null;
    return;
  }
  const out = await Pulse.runOutput(taskId, runId);
  if (state.logTaskId === taskId && state.logRunId === runId) logOutput = out;
}

async function selectLogRun(runId: string): Promise<void> {
  state.logRunId = runId;
  await loadLogOutput();
  renderLogs();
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
    renderLogs();
    return;
  }
  const runs = await Pulse.listRuns(taskId, LOG_RUN_LIMIT);
  if (state.logTaskId !== taskId) return;
  logRuns = runs;
  if (!logRuns.some((r) => r.id === state.logRunId)) state.logRunId = logRuns[0]?.id ?? "";
  await loadLogOutput();
  if (state.logTaskId !== taskId) return;
  renderLogs();
}

function renderLogs(): void {
  const select = $<HTMLSelectElement>("log-task-select");
  select.innerHTML = taskList.tasks
    .map(
      (t) => `<option value="${t.id}"${t.id === state.logTaskId ? " selected" : ""}>${t.name}</option>`,
    )
    .join("");
  const taskRuns = logRuns;
  $("log-run-list").innerHTML = taskRuns.length
    ? taskRuns
        .map((r) => {
          const sum = r.active
            ? "实时追加中"
            : r.manual
              ? r.duration + " · 手动触发"
              : r.skew === null
                ? r.duration
                : r.duration + " · Δ" + signed(r.skew, 1) + "ms";
          return (
            `<div class="run-item ${r.id === state.logRunId ? "active" : ""}" data-run="${r.id}">` +
            `<div class="run-item-top"><span class="run-item-time num">${r.time}</span>${badgeHTML(r.status)}</div>` +
            `<div class="run-item-sub"><span class="mono">${r.mode}</span><span class="num">${sum}</span></div>` +
            `</div>`
          );
        })
        .join("")
    : '<div class="empty-box">' +
      (taskList.tasks.length ? "这个任务还没有运行记录" : "还没有任务") +
      "</div>";

  const run = taskRuns.find((r) => r.id === state.logRunId);
  $("log-run-id").textContent = run ? run.id : "—";
  $("log-run-badge").innerHTML = run ? badgeHTML(run.status) : "";
  $("log-active-hint").style.display = run && run.active ? "" : "none";
  const cleared = run !== undefined && state.clearedRuns.has(run.id);
  const output = run && logOutput && logOutput.runId === run.id ? logOutput : null;
  const rawLines: RunOutput["lines"] = output && !cleared ? output.lines : [];
  const kw = state.logKeyword.trim().toLowerCase();
  const visible = rawLines
    .map((l, idx) => ({ no: idx + 1, ...l }))
    .filter((l) => {
      if (state.logOnlyErr && l.stream !== "err") return false;
      if (kw && !l.text.toLowerCase().includes(kw)) return false;
      return true;
    });
  $<HTMLButtonElement>("btn-copy-logs").disabled = visible.length === 0;
  $<HTMLButtonElement>("btn-clear-logs").disabled = !run || run.active || rawLines.length === 0;

  if (run) {
    let meta =
      `<span class="meta-kv"><span class="k">模式</span><span class="v mono">${run.mode}</span></span>` +
      `<span class="meta-kv"><span class="k">开始</span><span class="v mono num">${run.time}</span></span>` +
      `<span class="meta-kv"><span class="k">耗时</span><span class="v mono num">${run.duration}</span></span>` +
      `<span class="meta-kv"><span class="k">退出码</span><span class="v mono num">${run.code}</span></span>` +
      `<span class="meta-kv"><span class="k">触发</span><span class="v">${run.manual ? "手动触发" : "定时触发"}</span></span>`;
    if (!run.manual) {
      meta += `<span class="meta-kv"><span class="k">面板偏差</span><span class="v">${fmtSkew(run.skew)}</span></span>`;
    }
    if (run.taskSkew !== null) {
      meta += `<span class="meta-kv"><span class="k">任务自报</span><span class="v">${fmtSkew(run.taskSkew)}</span></span>`;
    }
    $("log-meta-strip").innerHTML = meta;
  } else {
    $("log-meta-strip").innerHTML = "";
  }

  const consoleEl = $("log-console");
  if (visible.length === 0) {
    const msg = cleared ? "本次运行日志已清空" : rawLines.length ? "无匹配日志行" : "这次运行还没有输出";
    consoleEl.innerHTML = '<div class="console-empty">' + msg + "</div>";
  } else {
    consoleEl.innerHTML = visible
      .map(
        (l) =>
          `<div class="console-line ${l.stream === "err" ? "err" : ""}">` +
          `<span class="console-no num">${l.no}</span>` +
          `<span class="console-ts num">${l.ts}</span>` +
          `<span class="console-stream">${l.stream}</span>` +
          `<span class="console-text">${l.text}</span></div>`,
      )
      .join("");
  }
}

function fmtMs(v: number | undefined): string {
  return v === undefined ? "—" : v.toFixed(2) + " ms";
}

function renderCalibrateButton(busy: boolean): void {
  const btn = $<HTMLButtonElement>("btn-calibrate");
  btn.disabled = busy;
  btn.textContent = busy ? "校准中…" : "立即校准";
}

function renderClock(): void {
  const c = clockData;
  if (!c) return;
  const base = c.servers.find((s) => s.state === "base");
  $("kpi-offset").textContent = Math.abs(c.offsetMs).toFixed(2) + " ms";
  $("kpi-offset-dir").textContent =
    c.offsetMs > 0 ? "本机时钟慢于标准时间" : c.offsetMs < 0 ? "本机时钟快于标准时间" : "与标准时间一致";
  $("kpi-cal-meta").textContent = "上次校准：" + c.lastCalibration + " · 自动校准间隔 " + c.interval;
  $("kpi-base").textContent = base ? base.addr : "—";
  $("kpi-base-sub").textContent = base
    ? "Stratum " + base.stratum + " · RTT " + base.rttMs.toFixed(1) + " ms"
    : c.servers.length > 0
      ? "本轮没有可用基准源"
      : "还没有配置 NTP 服务器";
  $("kpi-p95").textContent = fmtMs(c.p95Ms);
  $("kpi-p50").textContent = "P50 " + fmtMs(c.p50Ms) + " · P99 " + fmtMs(c.p99Ms);
  const sampleMeta = $("sample-meta");
  sampleMeta.textContent = c.error
    ? c.error
    : (base ? base.addr + " · " : "") +
      c.samples.length +
      " 次采样" +
      (base ? " · 抖动 " + base.jitterMs.toFixed(2) + " ms" : "");
  sampleMeta.className = "surface-meta num" + (c.error ? " danger-text" : "");
  $("trigger-meta").textContent =
    "样本 " + c.skewCount + " 次 · P50 " + fmtMs(c.p50Ms) + " · P95 " + fmtMs(c.p95Ms);
  renderSampleChart();
  renderServerRows(c.servers);
  renderTriggerRows();
  renderCalibrateButton(c.busy);
}

function renderServerRows(servers: ServerRow[]): void {
  if (servers.length === 0) {
    $("servers-tbody").innerHTML =
      '<tr><td colspan="6"><div class="empty-box">还没有配置 NTP 服务器</div></td></tr>';
    return;
  }
  $("servers-tbody").innerHTML = servers
    .map((s) => {
      let badge = '<span class="badge badge-ok"><span class="status-dot ok"></span>可用</span>';
      if (s.state === "base") {
        badge = '<span class="badge badge-brand"><span class="status-dot brand"></span>基准源</span>';
      }
      if (s.state === "err") {
        badge = `<span class="badge badge-err" title="${s.err ?? ""}"><span class="status-dot err"></span>不可用</span>`;
      }
      if (s.state === "pending") {
        badge = '<span class="badge badge-muted"><span class="status-dot muted"></span>待采样</span>';
      }
      const ok = s.state === "base" || s.state === "ok";
      return (
        `<tr><td class="mono">${s.addr}</td>` +
        `<td class="col-end mono num">${ok ? String(s.stratum) : '<span class="muted">—</span>'}</td>` +
        `<td class="col-end mono num">${ok ? signed(s.offsetMs) + " ms" : '<span class="muted">—</span>'}</td>` +
        `<td class="col-end mono num">${ok ? s.rttMs.toFixed(1) + " ms" : '<span class="muted">—</span>'}</td>` +
        `<td class="col-end mono num">${ok ? s.jitterMs.toFixed(2) + " ms" : '<span class="muted">—</span>'}</td>` +
        `<td>${badge}</td></tr>`
      );
    })
    .join("");
}

function renderTriggerRows(): void {
  const rows = triggerRuns.filter((r) => r.skew !== null);
  if (rows.length === 0) {
    $("triggers-tbody").innerHTML =
      '<tr><td colspan="5"><div class="empty-box">还没有定时触发的偏差样本</div></td></tr>';
    return;
  }
  $("triggers-tbody").innerHTML = rows
    .map((r) => {
      const task = taskList.tasks.find((t) => t.id === r.taskId);
      return (
        `<tr><td>${task ? task.name : r.taskId}</td><td><span class="mode-tag">${r.mode}</span></td>` +
        `<td class="col-end mono num">${fmtTarget(r.scheduledMs)}</td>` +
        `<td class="col-end">${fmtSkew(r.skew)}</td>` +
        `<td class="col-end">${fmtSkew(r.taskSkew)}</td></tr>`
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

function renderSampleChart(): void {
  const svg = $("sample-chart");
  const rectW = Math.round(svg.getBoundingClientRect().width);
  const w = rectW > 0 ? rectW : lastChartWidth || 760;
  const h = 204;
  lastChartWidth = w;
  svg.setAttribute("viewBox", "0 0 " + w + " " + h);
  const pad = { l: 44, r: 20, t: 18, b: 26 };
  const pw = Math.max(w - pad.l - pad.r, 1);
  const ph = h - pad.t - pad.b;
  const samples = clockData ? clockData.samples : [];
  const count = samples.length;
  if (count === 0) {
    svg.innerHTML = `<text x="${(w / 2).toFixed(1)}" y="${(h / 2).toFixed(1)}" text-anchor="middle" fill="#71717a" font-size="11">本轮还没有采样数据</text>`;
    $("sample-hover-readout").textContent = "Offset (ms)";
    return;
  }
  const reference = clockData ? clockData.offsetMs : 0;
  const values = samples.map((s) => s.offsetMs).concat(reference);
  let lo = Math.min(...values);
  let hi = Math.max(...values);
  if (hi - lo < 0.2) {
    const mid = (lo + hi) / 2;
    lo = mid - 0.1;
    hi = mid + 0.1;
  } else {
    const margin = (hi - lo) * 0.15;
    lo -= margin;
    hi += margin;
  }
  const yOf = (v: number) => pad.t + ph * (1 - (v - lo) / (hi - lo));
  const xOf = (i: number) => (count > 1 ? pad.l + (pw * i) / (count - 1) : pad.l + pw / 2);
  const decimals = hi - lo >= 2 ? 1 : 2;
  let out = "";
  for (let i = 0; i < 4; i += 1) {
    const tv = lo + ((hi - lo) * i) / 3;
    const y = yOf(tv);
    out += `<line x1="${pad.l}" y1="${y}" x2="${w - pad.r}" y2="${y}" stroke="#e4e4e7" stroke-width="1"/>`;
    out += `<text x="${pad.l - 8}" y="${y + 4}" text-anchor="end" fill="#71717a" font-size="11">${tv.toFixed(decimals)}</text>`;
  }
  const baseY = yOf(reference);
  out += `<line x1="${pad.l}" y1="${baseY}" x2="${w - pad.r}" y2="${baseY}" stroke="#a1a1aa" stroke-width="1" stroke-dasharray="4 4"/>`;
  const pts = samples.map((s, i) => xOf(i).toFixed(1) + "," + yOf(s.offsetMs).toFixed(1)).join(" ");
  out += `<polyline fill="none" stroke="#056dff" stroke-width="2" stroke-linejoin="round" stroke-linecap="round" points="${pts}"/>`;
  const hitW = count > 1 ? Math.min(96, Math.max(40, pw / (count - 1))) : pw;
  samples.forEach((s, i) => {
    const x = xOf(i);
    const y = yOf(s.offsetMs);
    out += `<text x="${x.toFixed(1)}" y="${h - 6}" text-anchor="middle" fill="#71717a" font-size="11">#${s.idx}</text>`;
    if (i === state.selectedSampleIdx) {
      out += `<line x1="${x.toFixed(1)}" y1="${pad.t}" x2="${x.toFixed(1)}" y2="${h - pad.b}" stroke="#a1a1aa" stroke-width="1"/>`;
      out += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="4.5" fill="#056dff" stroke="#ffffff" stroke-width="2"/>`;
      const bw = 76;
      const bh = 20;
      const bx = Math.min(Math.max(x - bw / 2, pad.l), w - pad.r - bw);
      const by = y - bh - 8 >= 4 ? y - bh - 8 : y + 10;
      out += `<rect x="${bx.toFixed(1)}" y="${by.toFixed(1)}" width="${bw}" height="${bh}" rx="4" fill="#ffffff" stroke="#d4d4d8"/>`;
      out += `<text x="${(bx + bw / 2).toFixed(1)}" y="${(by + 14).toFixed(1)}" text-anchor="middle" fill="#18181b" font-size="11">${signed(s.offsetMs)} ms</text>`;
    } else {
      out += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="3.5" fill="#ffffff" stroke="#056dff" stroke-width="2"/>`;
    }
    out += `<rect data-sample="${i}" x="${(x - hitW / 2).toFixed(1)}" y="${pad.t}" width="${hitW.toFixed(1)}" height="${ph}" fill="transparent" style="cursor:pointer"/>`;
  });
  svg.innerHTML = out;
  const sel = samples[state.selectedSampleIdx];
  $("sample-hover-readout").textContent = sel
    ? "采样 #" + sel.idx + " · Offset " + signed(sel.offsetMs) + " ms · RTT " + sel.rttMs.toFixed(1) + " ms"
    : "Offset (ms)";
}

function applyClock(next: ClockState): void {
  clockData = next;
  const count = next.samples.length;
  if (state.selectedSampleIdx > count - 1) state.selectedSampleIdx = Math.max(count - 1, 0);
  $("side-offset").textContent = signed(next.offsetMs) + " ms";
  if (state.page === "clock") renderClock();
}

async function refreshClock(): Promise<void> {
  const [next, runs] = await Promise.all([Pulse.clockState(), Pulse.listRuns("", TRIGGER_RUN_LIMIT)]);
  triggerRuns = runs;
  applyClock(next);
}

async function runCalibration(): Promise<void> {
  const btn = $<HTMLButtonElement>("btn-calibrate");
  btn.disabled = true;
  btn.textContent = "校准中…";
  try {
    applyClock(await Pulse.sampleNow());
  } catch (err) {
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
        .map((days) => `<button class="btn btn-sm" data-days="${days}" type="button">${days} 天</button>`)
        .join("")
    : "";
  document.querySelectorAll<HTMLElement>("#set-days-chips [data-days]").forEach((b) => {
    b.classList.toggle("btn-chip-active", Number(b.dataset.days) === settingsDraft.retentionDays);
  });
  $("set-interval-seg").innerHTML = view
    ? view.intervalChoices
        .map(
          (minutes) =>
            `<button class="seg-btn" data-min="${minutes}" type="button">${intervalLabel(minutes)}</button>`,
        )
        .join("")
    : "";
  document.querySelectorAll<HTMLElement>("#set-interval-seg .seg-btn").forEach((b) => {
    b.classList.toggle("active", Number(b.dataset.min) === settingsDraft.calibrateMinutes);
  });
  const dirty = settingsDirty();
  $("settings-conflict-box").style.display = settingsConflict ? "flex" : "none";
  const hint = $("settings-hint");
  hint.textContent = view?.configError ? view.configError : dirty ? "有未保存的更改" : "";
  hint.className = view?.configError ? "hint danger-text" : "hint";
  $("btn-discard-settings").style.display = dirty ? "" : "none";
  $<HTMLButtonElement>("btn-save-settings").disabled = !dirty || settingsConflict;
}

async function openTaskDetail(id: string): Promise<void> {
  state.selectedTaskId = id;
  state.detailError = "";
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
  const recent = state.detailRuns.slice(0, 3);
  const runAction = t.running
    ? '<button class="btn btn-sm btn-danger" id="detail-stop" type="button">停止运行</button>'
    : '<button class="btn btn-sm" id="detail-run" type="button">立即运行一次</button>';
  let body =
    '<div class="field-row" style="justify-content:space-between">' +
    `<div class="field-row">${runAction}<button class="btn btn-sm" id="detail-logs" type="button">查看运行日志</button>` +
    '<button class="btn btn-sm btn-danger" id="detail-delete" type="button">删除任务</button></div>' +
    `<div class="field-row"><span class="muted">启用调度</span><button class="switch ${t.enabled ? "on" : ""}" id="detail-enable" type="button"></button></div></div>`;
  if (t.status === "serve_abnormal") {
    body +=
      '<div class="banner banner-danger" style="justify-content:space-between"><span class="banner-main"><span class="status-dot err"></span><span>serve 进程连续失败，已暂停并等待手动恢复</span></span><button class="btn btn-xs" id="detail-resume-serve" type="button">恢复 serve</button></div>';
  }
  body +=
    '<div class="obs-grid">' +
    `<div><div class="obs-k">任务类型</div><div class="obs-v mono">${t.kind}</div></div>` +
    `<div><div class="obs-k">元数据来源</div><div class="obs-v">${t.kind === "exe" ? "describe 子命令" : "文件头部注释"}</div></div>` +
    `<div><div class="obs-k">上次结果</div><div class="obs-v">${badgeHTML(t.running ? "running" : t.status)}</div></div>` +
    `<div><div class="obs-k">上次耗时</div><div class="obs-v mono num">${t.running ? "进行中" : t.duration}</div></div>` +
    (t.serveState ? `<div><div class="obs-k">serve 状态</div><div class="obs-v">${t.serveState}</div></div>` : "") +
    `<div class="obs-item full"><div class="obs-k">任务文件</div><div class="obs-v mono">${t.path}</div></div></div>`;
  if (recent.length) {
    body +=
      '<div class="detail-section"><h3 class="section-kicker">最近运行</h3><div class="mini-runs">' +
      recent
        .map(
          (r) =>
            `<div class="mini-run-row"><span class="mono num">${r.time}</span>${badgeHTML(r.status)}` +
            `<span class="mono num muted" style="margin-left:auto">${r.duration}</span>` +
            `<button class="btn btn-xs btn-accent-soft" data-jump-run="${r.id}" type="button">输出</button></div>`,
        )
        .join("") +
      "</div></div>";
  }
  body +=
    '<div class="detail-section"><h3 class="section-kicker">基本配置</h3>' +
    `<div class="field"><label class="field-label" for="d-name">显示名</label><input class="input" id="d-name" value="${d.name}" maxlength="64"></div>` +
    `<div class="field"><label class="field-label" for="d-cron">Cron 表达式</label><input class="input mono" id="d-cron" value="${d.cron}">` +
    '<div class="field-desc">6 段：秒 分 时 日 月 周（按本机时区）；5 段等价于秒位补 0</div></div>';
  if (t.modeCap === "both") {
    body +=
      '<div class="field"><span class="field-label">运行模式</span><div class="segmented" id="d-mode-seg">' +
      `<button class="seg-btn ${d.mode === "serve" ? "active" : ""}" data-dmode="serve" type="button">常驻 serve</button>` +
      `<button class="seg-btn ${d.mode === "exec" ? "active" : ""}" data-dmode="exec" type="button">按次 exec</button></div></div>`;
  }
  body += '</div><div class="detail-section"><h3 class="section-kicker">运行参数</h3>';
  if (t.params.length === 0) {
    body += '<div class="muted">该任务未声明参数</div>';
  } else {
    t.params.forEach((p, idx) => {
      const req = p.required ? " *" : "";
      const value = draftValue(d, p);
      let ctrl: string;
      if (p.type === "bool") {
        ctrl = `<button class="switch ${value === "true" ? "on" : ""}" data-pbool="${idx}" type="button"></button>`;
      } else if (p.type === "select") {
        ctrl = `<select class="select" data-pidx="${idx}">${(p.options ?? [])
          .map((o) => `<option value="${o}"${o === value ? " selected" : ""}>${o}</option>`)
          .join("")}</select>`;
      } else {
        const revealed = state.detailReveal.has(p.key);
        const type = p.secret && !revealed ? "password" : "text";
        ctrl =
          `<div class="field-row"><input class="input" style="flex:1" data-pidx="${idx}" type="${type}" value="${value}">` +
          (p.secret
            ? `<button class="btn btn-sm" data-preveal="${idx}" type="button">${revealed ? "隐藏" : "显示"}</button>`
            : "") +
          "</div>";
      }
      body += `<div class="field"><label class="field-label">${p.label}${req}</label>${ctrl}</div>`;
    });
  }
  body += "</div>";
  $("detail-body").innerHTML = body;
  $("detail-hint").textContent = state.detailError || (dirty ? "有未保存的更改" : "");
  $("detail-hint").className = "hint" + (state.detailError ? " danger-text" : "");
  $("btn-discard-detail").style.display = dirty ? "" : "none";
  $<HTMLButtonElement>("btn-save-detail").disabled = !dirty;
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
  pendingConfirm = { title, message: msg, okLabel, busyLabel, failureTitle, onOk };
  $("confirm-title").textContent = title;
  $("confirm-msg").textContent = msg;
  $("btn-confirm-ok").textContent = okLabel;
  $("btn-confirm-cancel").style.display = "";
  setConfirmBusy(false);
  $("modal-confirm").classList.add("open");
}

function showErrorDialog(title: string, err: unknown): void {
  openConfirm(title, errorText(err), "关闭", () => {});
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
      cron: d.cron.trim() || t.cron,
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
        '<div class="server-row">' +
        `<input class="input mono" data-sidx="${idx}" value="${addr}">` +
        `<button class="btn btn-sm" data-sup="${idx}" ${idx === 0 ? "disabled" : ""} type="button">上移</button>` +
        `<button class="btn btn-sm" data-sdel="${idx}" ${state.serverDraft.length <= 1 ? "disabled" : ""} type="button">移除</button></div>`,
    )
    .join("");
}

function tickClock(): void {
  const now = new Date();
  const bj = new Date(now.getTime() + (now.getTimezoneOffset() + 480) * 60000);
  const hh = String(bj.getHours()).padStart(2, "0");
  const mm = String(bj.getMinutes()).padStart(2, "0");
  const ss = String(bj.getSeconds()).padStart(2, "0");
  $("side-beijing").textContent = hh + ":" + mm + ":" + ss;
  const calibrated = new Date(bj.getTime() + (clockData ? clockData.offsetMs : 0));
  $("kpi-beijing").textContent =
    String(calibrated.getHours()).padStart(2, "0") +
    ":" +
    String(calibrated.getMinutes()).padStart(2, "0") +
    ":" +
    String(calibrated.getSeconds()).padStart(2, "0") +
    "." +
    String(calibrated.getMilliseconds()).padStart(3, "0");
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
  $<HTMLSelectElement>("task-kind").addEventListener("change", (e) => {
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
    $<HTMLSelectElement>("task-kind").value = "all";
    document
      .querySelectorAll<HTMLElement>("#task-status-seg .seg-btn")
      .forEach((x, i) => x.classList.toggle("active", i === 0));
    renderTasks();
  });
  $("tasks-tbody").addEventListener("click", (e) => {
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
      const t = taskList.tasks.find((x) => x.id === id);
      if (!t) return;
      if (act === "toggle") {
        void callOrReport("切换启用状态失败", () => Pulse.setEnabled(id, !t.enabled));
      }
      if (act === "run") {
        void callOrReport("运行任务失败", () => Pulse.runNow(id));
      }
      if (act === "stop") {
        void callOrReport("停止任务失败", () => Pulse.stop(id));
      }
      return;
    }
    const tr = target.closest<HTMLElement>("tr[data-id]");
    if (tr?.dataset.id) void openTaskDetail(tr.dataset.id);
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
    const item = (e.target as HTMLElement).closest<HTMLElement>(".run-item");
    if (item?.dataset.run) {
      void selectLogRun(item.dataset.run).catch((err) => showErrorDialog("读取运行输出失败", err));
    }
  });
  $<HTMLInputElement>("log-keyword").addEventListener("input", (e) => {
    state.logKeyword = (e.target as HTMLInputElement).value;
    renderLogs();
  });
  $<HTMLInputElement>("log-only-err").addEventListener("change", (e) => {
    state.logOnlyErr = (e.target as HTMLInputElement).checked;
    renderLogs();
  });
  $<HTMLInputElement>("log-follow").addEventListener("change", (e) => {
    state.logFollow = (e.target as HTMLInputElement).checked;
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

  $("sample-chart").addEventListener("click", (e) => {
    const target = e.target as HTMLElement;
    if (target.dataset.sample !== undefined) {
      state.selectedSampleIdx = Number(target.dataset.sample);
      renderSampleChart();
    }
  });
  if (typeof ResizeObserver !== "undefined") {
    const chartSvg = $("sample-chart");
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
    if (input.dataset.sidx === undefined) return;
    state.serverDraft[Number(input.dataset.sidx)] = input.value;
  });
  $("server-draft-list").addEventListener("click", (e) => {
    const target = e.target as HTMLElement;
    if (target.dataset.sup !== undefined) {
      const i = Number(target.dataset.sup);
      const current = state.serverDraft[i];
      const previous = state.serverDraft[i - 1];
      if (current !== undefined && previous !== undefined) {
        state.serverDraft[i - 1] = current;
        state.serverDraft[i] = previous;
        renderServerDraft();
      }
    }
    if (target.dataset.sdel !== undefined && state.serverDraft.length > 1) {
      state.serverDraft.splice(Number(target.dataset.sdel), 1);
      renderServerDraft();
    }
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
    settingsConflict = false;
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
    $("modal-confirm").classList.remove("open");
  });
  $("btn-confirm-ok").addEventListener("click", () => {
    const spec = pendingConfirm;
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
  void refreshTasks().catch((err) => showErrorDialog("加载任务列表失败", err));
  void refreshClock().catch((err) => showErrorDialog("加载授时状态失败", err));
  void refreshSettings().catch((err) => showErrorDialog("加载设置失败", err));
  window.setInterval(tickClock, 200);
  window.setInterval(() => {
    if (state.page === "tasks") renderTasks();
  }, 1000);
}
