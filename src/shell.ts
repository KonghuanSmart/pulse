export const SHELL_HTML = `
  <div class="app-shell">
    <!-- 左侧固定导航栏 -->
    <aside class="sidebar" aria-label="主导航">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round"><polyline points="2 12 6 12 9 4 14 20 17 12 22 12"/></svg>
        </span>
        <span class="brand-name">pulse</span>
      </div>

      <nav class="nav-list" id="nav-list">
        <button class="nav-item active" data-page="tasks" type="button">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 9h10M7 13h6"/></svg>
          <span>任务</span>
          <span class="nav-count num" id="nav-running-badge">0</span>
        </button>
        <button class="nav-item" data-page="logs" type="button">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6h16M4 12h16M4 18h10"/></svg>
          <span>日志</span>
        </button>
        <button class="nav-item" data-page="clock" type="button">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><polyline points="12 7 12 12 15 14"/></svg>
          <span>授时</span>
        </button>
        <button class="nav-item" data-page="settings" type="button">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l-.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.08a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51h.08a1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.08a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>
          <span>设置</span>
        </button>
      </nav>

      <div class="side-telemetry" aria-label="授时摘要">
        <div class="side-telemetry-head">
          <span class="status-dot ok"></span>
          <span>NTP 已锁定</span>
        </div>
        <div class="side-telemetry-row">
          <span class="k">NTP 偏移</span>
          <span class="v num" id="side-offset">—</span>
        </div>
        <div class="side-telemetry-row">
          <span class="k">北京时间</span>
          <span class="v num" id="side-beijing">--:--:--</span>
        </div>
      </div>
    </aside>

    <!-- 主工作区 -->
    <main class="main-area">
      <!-- 1. 任务页 -->
      <section class="page active" id="page-tasks" aria-label="任务">
        <header class="page-header">
          <h1 class="page-title">任务</h1>
          <div class="page-actions">
            <button class="btn btn-primary" id="btn-open-add" type="button">添加任务</button>
          </div>
        </header>
        <div class="page-body-fixed">
          <div class="toolbar">
            <input class="input search-input" id="task-search" type="search" placeholder="搜索任务名或文件路径" aria-label="搜索任务名或文件路径">
            <select class="select" id="task-kind" aria-label="任务类型">
              <option value="all">全部类型</option>
              <option value="lua">lua 脚本</option>
              <option value="exe">exe 程序</option>
            </select>
            <div class="segmented" id="task-status-seg" role="tablist" aria-label="状态筛选">
              <button class="seg-btn active" data-status="all" type="button">全部</button>
              <button class="seg-btn" data-status="enabled" type="button">已启用</button>
              <button class="seg-btn" data-status="disabled" type="button">已停用</button>
              <button class="seg-btn" data-status="running" type="button">运行中</button>
              <button class="seg-btn" data-status="failed" type="button">上次失败</button>
            </div>
            <div class="toolbar-right">
              <span id="task-syncing" style="display:none">正在扫描任务目录…</span>
              <span class="num" id="task-count">共 0 / 0 项</span>
            </div>
          </div>
          <div class="surface table-container" id="tasks-table-card">
            <table class="data-table clickable">
              <thead>
                <tr>
                  <th>任务名称</th>
                  <th style="width:72px">类型</th>
                  <th class="col-center" style="width:68px">启用</th>
                  <th class="col-end" style="width:152px">下次触发 / 倒计时</th>
                  <th style="width:124px">上次结果</th>
                  <th class="col-end" style="width:100px">最近偏差</th>
                  <th class="col-end" style="width:88px">耗时</th>
                  <th class="col-end" style="width:182px">操作</th>
                </tr>
              </thead>
              <tbody id="tasks-tbody"></tbody>
            </table>
            <div class="empty-box" id="tasks-empty" style="display:none">
              <div>没有匹配的任务</div>
              <button class="btn btn-sm" id="btn-clear-task-filter" type="button">清除筛选</button>
            </div>
          </div>
        </div>
      </section>

      <!-- 2. 日志页 -->
      <section class="page" id="page-logs" aria-label="日志">
        <header class="page-header">
          <h1 class="page-title">日志</h1>
          <div class="page-actions">
            <span class="surface-meta" id="log-active-hint" style="display:none">运行进行中，结束后才能清空</span>
            <button class="btn" id="btn-copy-logs" type="button">复制全部</button>
            <button class="btn btn-danger" id="btn-clear-logs" type="button">清空本次输出</button>
          </div>
        </header>
        <div class="page-body-fixed">
          <div class="logs-split">
            <div class="surface logs-left">
              <div class="logs-select-wrap">
                <select class="select" id="log-task-select" aria-label="选择任务"></select>
              </div>
              <div class="run-list" id="log-run-list"></div>
            </div>
            <div class="surface logs-right">
              <div class="log-head">
                <div class="log-head-top">
                  <span class="log-run-id" id="log-run-id">—</span>
                  <span id="log-run-badge"></span>
                </div>
                <div class="log-filter-row">
                  <input class="input search-input" id="log-keyword" type="search" placeholder="过滤日志关键字" aria-label="过滤日志关键字">
                  <label class="check-label"><input type="checkbox" id="log-only-err"> 仅看 stderr</label>
                  <label class="check-label"><input type="checkbox" id="log-follow" checked> 自动滚底</label>
                </div>
              </div>
              <div class="log-meta-strip" id="log-meta-strip"></div>
              <div class="console" id="log-console"></div>
            </div>
          </div>
        </div>
      </section>

      <!-- 3. 授时页 -->
      <section class="page" id="page-clock" aria-label="授时">
        <header class="page-header">
          <h1 class="page-title">授时</h1>
          <div class="page-actions">
            <button class="btn btn-primary" id="btn-calibrate" type="button">立即校准</button>
          </div>
        </header>
        <div class="page-scroll">
          <div class="kpi-grid">
            <div class="kpi-card">
              <div class="kpi-label">本机时钟偏差</div>
              <div class="kpi-value num" id="kpi-offset">—</div>
              <div class="kpi-sub" id="kpi-offset-dir">—</div>
            </div>
            <div class="kpi-card">
              <div class="kpi-label">校准后北京时间</div>
              <div class="kpi-value mono num" id="kpi-beijing">--:--:--.---</div>
              <div class="kpi-sub" id="kpi-cal-meta">—</div>
            </div>
            <div class="kpi-card">
              <div class="kpi-label">当前基准源</div>
              <div class="kpi-value mono" id="kpi-base">—</div>
              <div class="kpi-sub num" id="kpi-base-sub">—</div>
            </div>
            <div class="kpi-card">
              <div class="kpi-label">触发偏差 P95</div>
              <div class="kpi-value num" id="kpi-p95">—</div>
              <div class="kpi-sub num" id="kpi-p50">—</div>
            </div>
          </div>

          <!-- 本轮采样曲线 -->
          <div class="surface">
            <div class="surface-head">
              <div>
                <h2 class="surface-title">本轮采样曲线</h2>
                <div class="surface-meta num" id="sample-meta">—</div>
              </div>
              <span class="surface-meta mono" id="sample-hover-readout">Offset (ms)</span>
            </div>
            <div class="chart-wrap">
              <svg class="chart-svg" id="sample-chart" viewBox="0 0 760 204" role="img" aria-label="NTP 偏差采样曲线"></svg>
            </div>
          </div>

          <!-- NTP 服务器明细 -->
          <div class="surface">
            <div class="surface-head">
              <h2 class="surface-title">NTP 服务器</h2>
              <button class="btn btn-sm" id="btn-edit-servers" type="button">编辑服务器列表</button>
            </div>
            <div class="table-scroll">
              <table class="data-table">
                <thead>
                  <tr>
                    <th>地址</th>
                    <th class="col-end" style="width:80px">Stratum</th>
                    <th class="col-end" style="width:110px">Offset</th>
                    <th class="col-end" style="width:92px">RTT</th>
                    <th class="col-end" style="width:92px">抖动</th>
                    <th style="width:92px">状态</th>
                  </tr>
                </thead>
                <tbody id="servers-tbody"></tbody>
              </table>
            </div>
          </div>

          <!-- 最近触发偏差明细 -->
          <div class="surface">
            <div class="surface-head">
              <h2 class="surface-title">最近触发偏差</h2>
              <span class="surface-meta num" id="trigger-meta">—</span>
            </div>
            <div class="table-scroll">
              <table class="data-table">
                <thead>
                  <tr>
                    <th>任务</th>
                    <th style="width:74px">模式</th>
                    <th class="col-end" style="width:160px">目标时刻</th>
                    <th class="col-end" style="width:120px">面板偏差</th>
                    <th class="col-end" style="width:120px">任务自报</th>
                  </tr>
                </thead>
                <tbody id="triggers-tbody"></tbody>
              </table>
            </div>
          </div>
        </div>
      </section>

      <!-- 4. 设置页 -->
      <section class="page" id="page-settings" aria-label="设置">
        <header class="page-header">
          <h1 class="page-title">设置</h1>
          <div class="page-actions">
            <button class="btn" id="btn-reset-default" type="button">恢复默认</button>
          </div>
        </header>
        <div class="page-scroll">
          <div class="settings-col">
            <div class="surface surface-pad form-stack">
              <h2 class="surface-title">任务与日志</h2>
              <div class="field">
                <label class="field-label" for="set-scan-dir">任务扫描目录</label>
                <input class="input mono" id="set-scan-dir" type="text">
                <div class="field-desc">扫描 .lua 脚本与任务二进制</div>
              </div>
              <div class="field">
                <label class="field-label" for="set-days">日志保留天数</label>
                <div class="field-row">
                  <input class="input num" id="set-days" type="number" min="1" max="365" style="width:112px">
                  <span class="muted">天</span>
                  <span id="set-days-chips" style="display:contents"></span>
                </div>
              </div>
            </div>

            <div class="surface surface-pad form-stack">
              <h2 class="surface-title">授时校准</h2>
              <div class="field">
                <span class="field-label">自动校准间隔</span>
                <div class="segmented" id="set-interval-seg"></div>
              </div>
              <div class="field">
                <label class="field-label" for="set-servers">默认 NTP 服务器</label>
                <textarea class="textarea mono" id="set-servers" rows="5"></textarea>
                <div class="field-desc">每行一个地址，采样与自动校准都用这份列表</div>
              </div>
            </div>

            <div class="banner banner-warn banner-col" id="settings-conflict-box" style="display:none">
              <div class="banner-copy">
                <div>该字段已在其他页面被修改：默认 NTP 服务器</div>
                <div class="muted">可以改用已保存的值，或按当前草稿强制覆盖。</div>
              </div>
              <div class="field-row">
                <button class="btn btn-sm" id="btn-adopt-conflict" type="button">采用已保存的值</button>
                <button class="btn btn-sm" id="btn-force-conflict" type="button">强制覆盖</button>
              </div>
            </div>

            <div class="settings-footer">
              <span class="hint" id="settings-hint"></span>
              <button class="btn" id="btn-discard-settings" type="button" style="display:none">放弃修改</button>
              <button class="btn btn-primary" id="btn-save-settings" type="button" disabled>保存更改</button>
            </div>
          </div>
        </div>
      </section>
    </main>
  </div>

  <!-- 任务详情对话框 -->
  <div class="modal-backdrop" id="modal-detail" role="dialog" aria-modal="true" aria-labelledby="detail-title">
    <div class="modal-panel">
      <div class="modal-head">
        <h2 class="modal-title" id="detail-title">任务详情</h2>
        <span id="detail-kind"></span>
        <button class="btn btn-sm" id="btn-close-detail" type="button">关闭</button>
      </div>
      <div class="modal-body" id="detail-body"></div>
      <div class="modal-foot">
        <span class="hint" id="detail-hint"></span>
        <button class="btn" id="btn-discard-detail" type="button" style="display:none">放弃</button>
        <button class="btn btn-primary" id="btn-save-detail" type="button" disabled>保存更改</button>
      </div>
    </div>
  </div>

  <!-- 添加任务对话框 -->
  <div class="modal-backdrop" id="modal-add" role="dialog" aria-modal="true" aria-labelledby="add-title">
    <div class="modal-panel md">
      <div class="modal-head">
        <h2 class="modal-title" id="add-title">添加任务</h2>
        <button class="btn btn-sm btn-ghost" id="btn-close-add-x" type="button">关闭</button>
      </div>
      <div class="modal-body">
        <div class="field">
          <label class="field-label" for="add-path">任务文件路径（.lua 脚本或 .exe 程序）</label>
          <div class="field-row">
            <input class="input mono" id="add-path" style="flex:1" placeholder="例如 D:\\tasks\\daily-report.lua">
            <button class="btn" id="btn-probe-add" type="button">读取元数据</button>
          </div>
          <div class="field-err" id="add-err"></div>
        </div>
        <div class="recessed-panel form-stack" id="add-probed-box" style="display:none">
          <div class="field-row" style="justify-content:space-between">
            <span class="badge badge-ok"><span class="status-dot ok"></span>元数据校验通过</span>
            <div class="field-row" id="add-probed-tags"></div>
          </div>
          <div class="field">
            <label class="field-label" for="add-name">显示名</label>
            <input class="input" id="add-name" maxlength="64">
          </div>
          <div class="obs-grid">
            <div><div class="obs-k">默认 Cron</div><div class="obs-v mono" id="add-probed-cron"></div></div>
            <div><div class="obs-k">参数声明</div><div class="obs-v" id="add-probed-params"></div></div>
            <div class="obs-item full muted" id="add-probed-desc"></div>
          </div>
        </div>
      </div>
      <div class="modal-foot">
        <span class="hint">支持文件头部注释与 describe 子命令</span>
        <button class="btn" id="btn-cancel-add" type="button">取消</button>
        <button class="btn btn-primary" id="btn-confirm-add" type="button" disabled>确认添加</button>
      </div>
    </div>
  </div>

  <!-- 编辑 NTP 服务器列表对话框 -->
  <div class="modal-backdrop" id="modal-servers" role="dialog" aria-modal="true" aria-labelledby="servers-title">
    <div class="modal-panel md">
      <div class="modal-head">
        <h2 class="modal-title" id="servers-title">编辑 NTP 服务器列表</h2>
      </div>
      <div class="modal-body">
        <div class="field-desc">采样与自动校准都使用这份列表，保存后立即生效</div>
        <div class="form-stack" id="server-draft-list" style="gap:8px"></div>
        <div class="field-row">
          <input class="input mono" id="server-new-input" style="flex:1" placeholder="输入 NTP 地址，如 time.windows.com">
          <button class="btn" id="btn-add-server" type="button">添加</button>
        </div>
        <div class="field-err" id="server-err"></div>
      </div>
      <div class="modal-foot">
        <span class="hint"></span>
        <button class="btn" id="btn-cancel-servers" type="button">取消</button>
        <button class="btn btn-primary" id="btn-save-servers" type="button">保存列表</button>
      </div>
    </div>
  </div>

  <!-- 通用高危确认对话框 (AlertDialog) -->
  <div class="modal-backdrop" id="modal-confirm" role="alertdialog" aria-modal="true" aria-labelledby="confirm-title">
    <div class="modal-panel sm">
      <div class="modal-head">
        <h2 class="modal-title" id="confirm-title">确认操作</h2>
      </div>
      <div class="modal-body">
        <div id="confirm-msg" style="color:var(--kumo-ink-secondary);white-space:pre-wrap;word-break:break-all"></div>
      </div>
      <div class="modal-foot">
        <span class="hint"></span>
        <button class="btn" id="btn-confirm-cancel" type="button">取消</button>
        <button class="btn btn-danger-solid" id="btn-confirm-ok" type="button">确认</button>
      </div>
    </div>
  </div>
`;
