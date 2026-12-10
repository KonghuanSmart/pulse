import type { Status } from "./mygo";

export function $<T extends HTMLElement = HTMLElement>(id: string): T {
  const el = document.getElementById(id);
  if (!el) throw new Error(`missing #${id}`);
  return el as T;
}

export function signed(v: number, digits = 2): string {
  return (v >= 0 ? "+" : "") + v.toFixed(digits);
}

export function badgeHTML(status: Status): string {
  switch (status) {
    case "running":
      return '<span class="badge badge-run"><span class="status-dot run"></span>运行中</span>';
    case "ok":
      return '<span class="badge badge-ok"><span class="status-dot ok"></span>成功</span>';
    case "failed":
      return '<span class="badge badge-err"><span class="status-dot err"></span>失败</span>';
    case "canceled":
      return '<span class="badge badge-muted"><span class="status-dot muted"></span>已取消</span>';
    case "serve_abnormal":
      return '<span class="badge badge-err"><span class="status-dot err"></span>serve 异常</span>';
    case "":
      return '<span class="badge badge-muted"><span class="status-dot muted"></span>未运行</span>';
    default:
      return '<span class="badge badge-warn"><span class="status-dot warn"></span>' + status + "</span>";
  }
}

export function fmtCountdown(sec: number): string {
  if (sec <= 0) return "即将触发";
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (h > 0) return h + "h " + m + "m 后";
  if (m > 0) return m + "分 " + s + "秒后";
  return s + " 秒后";
}

export function escapeHTML(value: string): string {
  const map: Record<string, string> = {
    "&": "&amp;",
    "<": "&lt;",
    ">": "&gt;",
    "'": "&#39;",
    '"': "&quot;",
  };
  return value.replace(/[&<>'"]/g, (ch) => map[ch] ?? ch);
}
