export const SHELL_HTML = `
  <div class="app-shell">
    <!-- 左侧固定导航栏 -->
    <aside class="sidebar" aria-label="主导航">
      <div class="sidebar-brand">
        <div class="brand-icon" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><polyline points="2 12 6 12 9 4 14 20 17 12 22 12"/></svg>
        </div>
        <div class="brand-info">
          <div class="brand-title">pulse<span class="brand-version">v2.0</span></div>
          <div class="brand-desc">毫秒级高精调度中枢</div>
        </div>
      </div>

      <nav class="nav-list" id="nav-list" aria-label="页面切换">
        <button class="nav-item active" data-page="tasks" type="button">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 9h10M7 13h6"/></svg>
          <span>任务运控</span>
          <span class="nav-count num" id="nav-running-badge">0</span>
        </button>
        <button class="nav-item" data-page="logs" type="button">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6h16M4 12h16M4 18h10"/></svg>
          <span>执行日志</span>
        </button>
        <button class="nav-item" data-page="clock" type="button">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><polyline points="12 7 12 12 15 14"/></svg>
          <span>高精授时</span>
        </button>
        <button class="nav-item" data-page="settings" type="button">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l-.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.08a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51h.08a1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.08a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>
          <span>系统设置</span>
        </button>
      </nav>

      <div class="side-telemetry" aria-label="授时心跳盒">
        <div class="side-telemetry-head">
          <span>原子校准时钟</span>
          <span class="side-sync-badge"><span class="status-dot ok"></span>已锁定</span>
        </div>
        <div class="side-live-clock">
          <span id="side-live-time">--:--:--</span>
          <span class="side-clock-ms num" id="side-live-ms">.000</span>
        </div>
        <div class="side-drift-row">
          <span>NTP 偏移量</span>
          <span class="side-drift-val num" id="side-live-drift">—</span>
        </div>
      </div>
    </aside>

    <!-- 主工作区 -->
    <main class="main-area">
      <!-- 1. 任务运控 -->
      <section class="page active" id="page-tasks" aria-label="任务运控">
        <header class="page-header">
          <div class="page-header-lead">
            <h1 class="page-title">任务运控中心</h1>
            <p class="page-subtitle">按 Cron 秒级触发 · Lua 脚本与已编译 Executable · NTP 多轮滤波压低抖动</p>
          </div>
          <div class="page-actions">
            <button class="btn btn-primary" id="btn-open-add" type="button">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/></svg>
              添加任务
            </button>
          </div>
        </header>

        <div class="page-scroll">
          <!-- 顶置脉冲指标条 -->
          <div class="telemetry-deck">
            <div class="telemetry-card brand-top">
              <div class="telemetry-header">
                <span class="telemetry-label"><span class="status-dot run"></span>当前活跃任务</span>
                <span class="telemetry-badge badge-run" id="task-kpi-running">0 运行中</span>
              </div>
              <div class="telemetry-value num" id="task-kpi-active">0 / 0 项</div>
              <div class="telemetry-sub" id="task-kpi-active-sub">—</div>
            </div>

            <div class="telemetry-card accent-top">
              <div class="telemetry-header">
                <span class="telemetry-label">最近脉冲倒计时</span>
                <span class="telemetry-badge badge-ok">准时待命</span>
              </div>
              <div class="telemetry-value num accent-text" id="task-kpi-next">—</div>
              <div class="telemetry-sub" id="task-kpi-next-name">—</div>
            </div>

            <div class="telemetry-card ok-top">
              <div class="telemetry-header">
                <span class="telemetry-label">触发偏差 P95</span>
                <span class="telemetry-badge badge-ok">微秒级对齐</span>
              </div>
              <div class="telemetry-value num ok-text" id="task-kpi-p95">—</div>
              <div class="telemetry-sub" id="task-kpi-p50">—</div>
            </div>

            <div class="telemetry-card purple-top">
              <div class="telemetry-header">
                <span class="telemetry-label">授时基准同步源</span>
                <span class="telemetry-badge badge-brand" id="task-kpi-base-badge">未锁定</span>
              </div>
              <div class="telemetry-value mono" id="task-kpi-base">—</div>
              <div class="telemetry-sub" id="task-kpi-base-sub">—</div>
            </div>
          </div>

          <!-- 工具栏：过滤与视图切换 -->
          <div class="task-toolbar">
            <div class="task-filter-group">
              <input class="input search-input" id="task-search" type="search" placeholder="搜索任务名称或文件路径..." aria-label="搜索任务">
              <select class="select" id="task-kind-select" aria-label="类型筛选">
                <option value="all">全部类型 (Lua / Exe)</option>
                <option value="lua">Lua 脚本</option>
                <option value="exe">Exe 原生程序</option>
              </select>
              <div class="segmented" id="task-status-seg" role="tablist" aria-label="状态筛选">
                <button class="seg-btn active" data-status="all" type="button">全部 <span class="seg-count">0</span></button>
                <button class="seg-btn" data-status="enabled" type="button">已启用 <span class="seg-count">0</span></button>
                <button class="seg-btn" data-status="running" type="button">运行中 <span class="seg-count">0</span></button>
                <button class="seg-btn" data-status="failed" type="button">异常 <span class="seg-count">0</span></button>
                <button class="seg-btn" data-status="disabled" type="button">已停用 <span class="seg-count">0</span></button>
              </div>
            </div>

            <div class="task-toolbar-actions">
              <span class="muted" id="task-syncing" style="display:none;font-size:13px">正在扫描任务目录…</span>
              <span class="muted num" id="task-count" style="font-size:13px">共 0 / 0 项</span>
              <div class="view-mode-toggle" aria-label="视图模式切换">
                <button class="view-btn active" id="btn-view-matrix" title="看板矩阵视图" type="button">
                  <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="7" height="7"/><rect x="14" y="3" width="7" height="7"/><rect x="14" y="14" width="7" height="7"/><rect x="3" y="14" width="7" height="7"/></svg>
                </button>
                <button class="view-btn" id="btn-view-streamline" title="流式精简视图" type="button">
                  <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><line x1="3" y1="6" x2="21" y2="6"/><line x1="3" y1="12" x2="21" y2="12"/><line x1="3" y1="18" x2="21" y2="18"/></svg>
                </button>
              </div>
            </div>
          </div>

          <!-- 看板矩阵视图 -->
          <div class="task-matrix-grid" id="task-matrix-container"></div>

          <!-- 流式精简视图 -->
          <div class="task-streamline-deck" id="task-streamline-container" style="display:none"></div>

          <!-- 空结果 -->
          <div class="empty-deck" id="task-empty-container" style="display:none">
            <div>没有找到匹配的任务项</div>
            <button class="btn btn-sm" id="btn-clear-task-filter" type="button">清除当前筛选条件</button>
          </div>
        </div>
      </section>

      <!-- 2. 执行日志 -->
      <section class="page" id="page-logs" aria-label="执行日志">
        <header class="page-header">
          <div class="page-header-lead">
            <h1 class="page-title">执行时序与日志工作台</h1>
            <p class="page-subtitle">毫秒级触发点实测回报 · 标准输出与标准错误实时流</p>
          </div>
          <div class="page-actions">
            <span class="muted" id="log-active-hint" style="display:none;font-size:12px">运行进行中，结束后才能清空</span>
            <button class="btn btn-sm" id="btn-copy-logs" type="button">复制全部</button>
            <button class="btn btn-sm btn-danger" id="btn-clear-logs" type="button">清空本次输出</button>
          </div>
        </header>

        <div class="logs-layout">
          <aside class="run-timeline-rail">
            <div class="rail-head">
              <div class="rail-title">
                <span>目标任务</span>
                <span class="muted num" style="font-size:11px">近 50 次运行</span>
              </div>
              <select class="select rail-search-select" id="log-task-select" aria-label="选择任务"></select>
            </div>
            <div class="run-cards-stream" id="log-run-list"></div>
          </aside>

          <section class="terminal-station">
            <div class="terminal-chrome">
              <div class="terminal-title-block">
                <div class="terminal-mac-dots">
                  <span class="terminal-mac-dot red"></span>
                  <span class="terminal-mac-dot yellow"></span>
                  <span class="terminal-mac-dot green"></span>
                </div>
                <span class="terminal-run-id" id="terminal-run-id">—</span>
              </div>
              <div class="terminal-controls">
                <input class="terminal-search" id="log-search-input" type="search" placeholder="在日志中查找关键字..." aria-label="在日志中查找关键字">
                <label class="terminal-check"><input type="checkbox" id="log-only-err"> 仅看 stderr</label>
                <label class="terminal-check"><input type="checkbox" id="log-follow" checked> 自动滚底</label>
              </div>
            </div>

            <div class="terminal-telemetry-ribbon" id="log-telemetry-ribbon"></div>

            <div class="terminal-body" id="terminal-body"></div>
          </section>
        </div>
      </section>

      <!-- 3. 高精授时 -->
      <section class="page" id="page-clock" aria-label="高精授时">
        <header class="page-header">
          <div class="page-header-lead">
            <h1 class="page-title">高精授时与时钟对齐</h1>
            <p class="page-subtitle">多轮多源连续 NTP 采样 · 消除本机时钟漂移 · 为毫秒级触发提供基准时钟</p>
          </div>
          <div class="page-actions">
            <button class="btn btn-primary" id="btn-calibrate" type="button">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21.5 2v6h-6M21.34 15.57a10 10 0 1 1-.57-8.38l5.67-5.67"/></svg>
              立即多轮校准
            </button>
          </div>
        </header>
        <div class="page-scroll">
          <div class="clock-deck">
            <div class="hero-clock-card">
              <div class="hero-clock-lead">
                <span class="hero-clock-tag"><span class="status-dot ok"></span>NTP 校准标准北京时间</span>
                <span class="muted" id="hero-accuracy" style="font-size:12px;color:#94a3b8">误差范围 —</span>
              </div>
              <div class="hero-live-digits">
                <span id="hero-live-time">--:--:--</span>
                <span class="hero-digits-ms num" id="hero-live-ms">.---</span>
              </div>
              <div class="hero-drift-status">
                <span>本机时钟状态：</span>
                <span class="hero-drift-pill num" id="hero-drift-pill">—</span>
                <span id="hero-drift-rate" style="margin-left:auto;font-size:12px">漂移率 —</span>
              </div>
            </div>

            <div class="kpi-mini-card">
              <span class="kpi-mini-label">当前最优基准源</span>
              <div class="kpi-mini-value mono" id="kpi-base" style="font-size:18px">—</div>
              <div class="kpi-mini-sub" id="kpi-base-sub">—</div>
            </div>

            <div class="kpi-mini-card">
              <span class="kpi-mini-label">触发偏差 P95 实测</span>
              <div class="kpi-mini-value num ok-text" id="kpi-p95">—</div>
              <div class="kpi-mini-sub" id="kpi-p50">—</div>
            </div>

            <div class="kpi-mini-card">
              <span class="kpi-mini-label">本机时钟偏差</span>
              <div class="kpi-mini-value num" id="kpi-offset">—</div>
              <div class="kpi-mini-sub" id="kpi-offset-dir">—</div>
              <div class="kpi-mini-sub muted" id="kpi-cal-meta" style="font-size:11px;margin-top:2px">—</div>
            </div>
          </div>

          <!-- 本轮多轮滤波采样曲线 -->
          <div class="waveform-card">
            <div class="surface-card-head">
              <h2 class="surface-card-title">
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="22 12 18 12 15 21 9 3 6 12 2 12"/></svg>
                多轮连续采样与抗抖动滤波波形
              </h2>
              <span class="muted mono num" id="waveform-readout" style="font-size:12px">—</span>
            </div>
            <div class="chart-stage">
              <svg class="chart-svg-v2" id="sample-chart-v2" viewBox="0 0 760 200" role="img" aria-label="NTP 采样波形"></svg>
            </div>
          </div>

          <!-- 授时集群健康矩阵 -->
          <div class="waveform-card">
            <div class="surface-card-head">
              <h2 class="surface-card-title">
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><line x1="2" y1="12" x2="22" y2="12"/><path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"/></svg>
                授时服务器集群状态
              </h2>
              <button class="btn btn-sm" id="btn-edit-servers" type="button">编辑服务器集群</button>
            </div>
            <div class="server-cards-grid" id="server-cards-container"></div>
          </div>

          <!-- 近期定时触发实测偏差 -->
          <div class="waveform-card">
            <div class="surface-card-head">
              <h2 class="surface-card-title">
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/></svg>
                近期定时触发实测偏差
              </h2>
              <span class="muted num" style="font-size:12px">对齐效果实测明细</span>
            </div>
            <div class="trigger-feed-list">
              <div class="trigger-feed-header">
                <span>任务名称</span>
                <span>运行模式</span>
                <span>目标时刻</span>
                <span>面板触发偏差</span>
                <span>任务自报偏差</span>
                <span>对齐评价</span>
              </div>
              <div id="trigger-feed-list"></div>
            </div>
          </div>
        </div>
      </section>

      <!-- 4. 系统设置 -->
      <section class="page" id="page-settings" aria-label="系统设置">
        <header class="page-header">
          <div class="page-header-lead">
            <h1 class="page-title">系统调度与授时配置</h1>
            <p class="page-subtitle">任务发现目录、日志生命周期管理与 NTP 校准集群</p>
          </div>
          <div class="page-actions">
            <button class="btn btn-sm" id="btn-reset-default" type="button">恢复默认配置</button>
          </div>
        </header>
        <div class="page-scroll">
          <div class="settings-deck">
            <!-- 区块 1: 任务与日志 -->
            <div class="settings-section-card">
              <div class="settings-section-head">
                <h2 class="settings-section-title">任务发现与日志保留</h2>
                <span class="settings-section-desc">配置本地任务文件扫描源路径及运行记录保存期限</span>
              </div>

              <div class="field">
                <label class="field-label" for="set-scan-dir">任务扫描源目录 <span class="muted">(绝对路径)</span></label>
                <input class="input mono" id="set-scan-dir" type="text">
                <div class="field-desc">自动扫描该目录下的 .lua 脚本及带元数据的可执行二进制文件</div>
              </div>

              <div class="field">
                <label class="field-label" for="set-days">运行日志保留周期</label>
                <div style="display:flex;align-items:center;gap:12px">
                  <input class="input num" id="set-days" type="number" min="1" max="365" style="width:110px">
                  <span class="muted">天</span>
                  <div class="chips-row" id="set-days-chips"></div>
                </div>
                <div class="field-desc">超出期限的历史运行输出文件将由后台引擎自动清理</div>
              </div>
            </div>

            <!-- 区块 2: 授时与时钟同步策略 -->
            <div class="settings-section-card">
              <div class="settings-section-head">
                <h2 class="settings-section-title">NTP 授时同步策略</h2>
                <span class="settings-section-desc">设定自动周期采样频次及默认参考源集群</span>
              </div>

              <div class="field">
                <span class="field-label">自动校准轮询间隔</span>
                <div class="segmented" id="set-interval-seg"></div>
                <div class="field-desc">推荐 15 分钟，在保持毫秒级精度与降低外网请求间取得平衡</div>
              </div>

              <div class="field">
                <label class="field-label" for="set-servers">默认 NTP 服务器集群列表 <span class="muted">(每行一个地址)</span></label>
                <textarea class="textarea mono" id="set-servers" rows="6"></textarea>
                <div class="field-desc">多源采样将自动剔除离群抖动，选择中位数对齐本机时钟</div>
              </div>
            </div>

            <!-- 底部保存停靠条 -->
            <div class="settings-sticky-dock">
              <div class="dirty-indicator" id="settings-dirty-indicator">
                <span class="status-dot ok"></span>
                <span>配置已是最新状态</span>
              </div>
              <div style="display:flex;gap:10px">
                <button class="btn" id="btn-discard-settings" type="button" style="display:none">放弃修改</button>
                <button class="btn btn-primary" id="btn-save-settings" type="button" disabled>保存更改</button>
              </div>
            </div>
          </div>
        </div>
      </section>
    </main>
  </div>

  <!-- 任务详情对话框 -->
  <div class="modal-backdrop" id="modal-detail" role="dialog" aria-modal="true" aria-labelledby="detail-title">
    <div class="modal-dialog lg">
      <div class="modal-head">
        <div class="modal-title-group">
          <h2 class="modal-title" id="detail-title">任务详情</h2>
          <span id="detail-kind"></span>
          <span id="detail-status"></span>
        </div>
        <button class="btn btn-sm btn-ghost" id="btn-close-detail" type="button">关闭</button>
      </div>
      <div class="modal-tabs-bar">
        <div class="modal-tabs" id="detail-tabs">
          <button class="m-tab active" data-tab="overview" type="button">运行概况</button>
          <button class="m-tab" data-tab="schedule" type="button">调度与模式</button>
          <button class="m-tab" data-tab="params" type="button">启动参数</button>
        </div>
      </div>
      <div class="modal-body" id="detail-body"></div>
      <div class="modal-foot">
        <span class="hint" id="detail-hint"></span>
        <div class="foot-actions">
          <button class="btn btn-sm" id="btn-discard-detail" type="button" style="display:none">放弃更改</button>
          <button class="btn btn-sm btn-primary" id="btn-save-detail" type="button" disabled>保存配置</button>
        </div>
      </div>
    </div>
  </div>

  <!-- 添加任务对话框 -->
  <div class="modal-backdrop" id="modal-add" role="dialog" aria-modal="true" aria-labelledby="add-title">
    <div class="modal-dialog">
      <div class="modal-head">
        <h2 class="modal-title" id="add-title">添加定时任务</h2>
        <button class="btn btn-sm btn-ghost" id="btn-close-add-x" type="button">关闭</button>
      </div>
      <div class="modal-body">
        <div class="field">
          <label class="field-label" for="add-path">任务文件路径 (.lua 脚本或已编译 exe)</label>
          <div class="field-row" style="flex-wrap:nowrap">
            <input class="input mono" id="add-path" style="flex:1" placeholder="例如 D:\\tasks\\daily-report.lua">
            <button class="btn" id="btn-probe-add" type="button">读取元数据</button>
          </div>
          <div class="field-desc">自动检测文件头部注释声明或执行 describe 子命令</div>
          <div class="field-err" id="add-err"></div>
        </div>

        <div class="probe-box" id="add-probed-box" style="display:none">
          <div class="probe-box-head">
            <span class="badge badge-ok"><span class="status-dot ok"></span>元数据解析通过</span>
            <div class="probe-box-tags" id="add-probed-tags"></div>
          </div>
          <div class="field">
            <label class="field-label" for="add-name">任务显示名</label>
            <input class="input" id="add-name" maxlength="64">
          </div>
          <div class="detail-obs-grid">
            <div class="obs-cell"><span class="obs-k">默认 Cron</span><span class="obs-v mono" id="add-probed-cron">—</span></div>
            <div class="obs-cell"><span class="obs-k">参数声明</span><span class="obs-v" id="add-probed-params">—</span></div>
            <div class="obs-cell full"><span class="obs-k">说明描述</span><span class="obs-v muted" id="add-probed-desc">—</span></div>
          </div>
        </div>
      </div>
      <div class="modal-foot">
        <span class="hint">添加后可随时修改调度规则</span>
        <div class="foot-actions">
          <button class="btn btn-sm" id="btn-cancel-add" type="button">取消</button>
          <button class="btn btn-sm btn-primary" id="btn-confirm-add" type="button" disabled>确认添加</button>
        </div>
      </div>
    </div>
  </div>

  <!-- 编辑 NTP 服务器列表对话框 -->
  <div class="modal-backdrop" id="modal-servers" role="dialog" aria-modal="true" aria-labelledby="servers-title">
    <div class="modal-dialog">
      <div class="modal-head">
        <h2 class="modal-title" id="servers-title">编辑授时服务器集群</h2>
      </div>
      <div class="modal-body">
        <div class="muted" style="font-size:13px">优先级自上而下，首个有效节点将优先作为基准源：</div>
        <div class="server-draft-stack" id="server-draft-list"></div>

        <div class="field-row" style="flex-wrap:nowrap;margin-top:4px">
          <input class="input mono" id="server-new-input" style="flex:1" placeholder="输入 NTP 域名或 IP 地址，如 ntp.tencent.com">
          <button class="btn" id="btn-add-server" type="button">添加</button>
        </div>

        <div style="display:flex;flex-direction:column;gap:6px;margin-top:6px">
          <span class="muted" style="font-size:12px">常用公用高可用 NTP 节点快速添加：</span>
          <div class="chips-row">
            <button class="chip-btn preset-server-chip" data-addr="ntp.aliyun.com" type="button">+ 阿里 NTP</button>
            <button class="chip-btn preset-server-chip" data-addr="time1.cloud.tencent.com" type="button">+ 腾讯 NTP</button>
            <button class="chip-btn preset-server-chip" data-addr="time.apple.com" type="button">+ 苹果 NTP</button>
            <button class="chip-btn preset-server-chip" data-addr="time.cloudflare.com" type="button">+ Cloudflare</button>
          </div>
        </div>

        <div class="danger-text" id="server-err" style="font-size:12px"></div>
      </div>
      <div class="modal-foot">
        <span class="muted" style="font-size:12px">保存后下次轮询自动生效</span>
        <div class="foot-actions">
          <button class="btn btn-sm" id="btn-cancel-servers" type="button">取消</button>
          <button class="btn btn-sm btn-primary" id="btn-save-servers" type="button">保存服务器列表</button>
        </div>
      </div>
    </div>
  </div>

  <!-- 高危操作确认对话框 -->
  <div class="modal-backdrop" id="modal-confirm" role="alertdialog" aria-modal="true" aria-labelledby="confirm-title">
    <div class="modal-dialog sm">
      <div class="modal-head">
        <h2 class="modal-title" id="confirm-title">确认操作</h2>
      </div>
      <div class="modal-body">
        <div id="confirm-msg" style="color:var(--kumo-ink-secondary);line-height:22px;word-break:break-all"></div>
      </div>
      <div class="modal-foot">
        <button class="btn btn-sm" id="btn-confirm-cancel" type="button">取消操作</button>
        <button class="btn btn-sm btn-danger-solid" id="btn-confirm-ok" type="button">确认执行</button>
      </div>
    </div>
  </div>
`;
