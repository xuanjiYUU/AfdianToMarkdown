const state = { tasks: [], logs: [], status: null, logPage: { page: 1, page_size: 50, total: 0, total_pages: 0 } };
const $ = (selector) => document.querySelector(selector);

async function api(path, options = {}) {
  const response = await fetch(path, { headers: { 'Content-Type': 'application/json', ...(options.headers || {}) }, ...options });
  if (response.status === 204) return null;
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(data.error || `请求失败 (${response.status})`);
  return data;
}

function escapeHTML(value = '') {
  return String(value).replace(/[&<>'"]/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;' })[char]);
}

function formatTime(value) {
  if (!value) return '—';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString('zh-CN', { hour12: false });
}

function relativeTime(value) {
  if (!value) return '未安排';
  const seconds = Math.round((new Date(value).getTime() - Date.now()) / 1000);
  if (seconds <= 0) return '即将执行';
  if (seconds < 60) return `${seconds} 秒后`;
  if (seconds < 3600) return `${Math.ceil(seconds / 60)} 分钟后`;
  if (seconds < 86400) return `${Math.ceil(seconds / 3600)} 小时后`;
  return `${Math.ceil(seconds / 86400)} 天后`;
}

function statusLabel(status) {
  return ({ never: '未运行', running: '运行中', paused: '已暂停', success: '正常', partial: '部分失败', failed: '失败' })[status] || status || '未知';
}

function sourceLabel(task) {
  return task.source_type === 'creator_plan' ? `档位：${task.plan_name || '未知档位'}` : '作品集';
}

function formatBytes(value) {
  const bytes = Number(value) || 0;
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KiB', 'MiB', 'GiB', 'TiB'];
  let size = bytes / 1024;
  let index = 0;
  while (size >= 1024 && index < units.length - 1) { size /= 1024; index++; }
  return `${size >= 100 ? size.toFixed(0) : size.toFixed(1)} ${units[index]}`;
}

function formatDuration(seconds) {
  const value = Math.max(0, Math.round(Number(seconds) || 0));
  if (value < 60) return `${value} 秒`;
  if (value < 3600) return `${Math.floor(value / 60)}分${value % 60}秒`;
  return `${Math.floor(value / 3600)}小时${Math.ceil((value % 3600) / 60)}分`;
}

function liveActivity(runner) {
  const progress = runner.download;
  const stats = runner.stats || {};
  const statLine = `已检查 ${stats.checked_posts || 0} · 新发现 ${stats.new_posts || 0} · 本轮下载 ${stats.downloaded || 0} · 跳过 ${stats.skipped || 0} · 失败 ${stats.failed || 0}`;
  let progressHTML = '';
  if (progress) {
    const knownTotal = progress.total_bytes > 0;
    const width = knownTotal ? Math.max(0, Math.min(100, progress.percent || 0)) : 100;
    const amount = knownTotal
      ? `${formatBytes(progress.downloaded_bytes)} / ${formatBytes(progress.total_bytes)} · ${(progress.percent || 0).toFixed(1)}%`
      : `${formatBytes(progress.downloaded_bytes)} · 总大小未知`;
    const eta = knownTotal && progress.eta_seconds > 0 ? ` · 剩余约 ${formatDuration(progress.eta_seconds)}` : '';
    progressHTML = `<div class="download-progress">
      <div class="progress-head"><strong title="${escapeHTML(progress.file_name)}">${escapeHTML(progress.file_name)}</strong><span>${amount}</span></div>
      <div class="progress-track ${knownTotal ? '' : 'indeterminate'}"><span style="width:${width}%"></span></div>
      <p>${formatBytes(progress.bytes_per_second)}/s${eta} · 已用 ${formatDuration(progress.elapsed_seconds)}</p>
    </div>`;
  }
  return `<div class="live-activity">
    <div class="live-title"><span class="pulse-dot"></span><strong>${escapeHTML(runner.message || '正在运行')}</strong></div>
    ${runner.current_post ? `<p class="live-post" title="${escapeHTML(runner.current_post)}">当前：${escapeHTML(runner.current_post)}</p>` : ''}
    ${progressHTML}<p class="live-stats">${statLine}</p>
  </div>`;
}

async function loadAll(showError = false) {
  try {
    const taskFilter = $('#log-task-filter').value || '0';
    const levelFilter = $('#log-level-filter').value || '';
    const pageSize = Number($('#log-page-size').value) || 50;
    const params = new URLSearchParams({ task_id: taskFilter, level: levelFilter, page: String(state.logPage.page || 1), page_size: String(pageSize) });
    const [status, tasks, logPage] = await Promise.all([
      api('/api/status'), api('/api/tasks'), api(`/api/logs?${params}`)
    ]);
    state.status = status; state.tasks = tasks; state.logs = logPage.items; state.logPage = logPage;
    render();
  } catch (error) {
    setServiceOffline(error.message);
    if (showError) toast(error.message, true);
  }
}

function render() {
  renderStatus(); renderTasks(); renderFilters(); renderLogs(); renderLogPagination();
}

function renderStatus() {
  const status = state.status;
  const service = $('#service-status');
  service.className = 'service-pill online';
  service.innerHTML = '<span></span>服务正常';
  $('#task-count').textContent = state.tasks.length;
  $('#running-count').textContent = status.runner.running_task_id ? '1' : '0';
  $('#download-count').textContent = state.tasks.reduce((sum, task) => sum + task.downloaded, 0);
  const uptime = Math.max(0, Date.now() - new Date(status.started_at).getTime());
  const hours = Math.floor(uptime / 3600000);
  $('#uptime').textContent = hours < 24 ? `${hours}h` : `${Math.floor(hours / 24)}d`;
  $('#version').textContent = status.version || 'dev';
}

function setServiceOffline(message) {
  const service = $('#service-status');
  service.className = 'service-pill offline';
  service.innerHTML = `<span></span>${escapeHTML(message || '连接失败')}`;
}

function renderTasks() {
  const list = $('#task-list');
  const runningID = state.status?.runner?.running_task_id || 0;
  list.innerHTML = state.tasks.map(task => {
    const running = runningID === task.id;
    const displayName = task.name || (task.source_type === 'creator_plan' ? task.plan_name : `相册 ${task.album_id.slice(0, 8)}`);
    const sourceURL = task.source_url || task.album_url;
    return `<article class="task-card ${running ? 'running' : ''}">
      <div class="task-top">
        <div class="task-title"><h3 title="${escapeHTML(displayName)}">${escapeHTML(displayName)}</h3>
          <a href="${escapeHTML(sourceURL)}" target="_blank" rel="noreferrer">${escapeHTML(sourceURL)}</a></div>
        <span class="badge ${running ? 'running' : task.last_status}">${running ? '运行中' : statusLabel(task.last_status)}</span>
      </div>
      <div class="task-metrics">
        <div class="metric"><span>来源</span><strong>${escapeHTML(sourceLabel(task))}</strong></div>
        <div class="metric"><span>周期</span><strong>${task.interval_minutes} 分钟</strong></div>
        <div class="metric"><span>下载间隔</span><strong>${task.download_delay_seconds} 秒</strong></div>
        <div class="metric"><span>已缓存</span><strong>${task.seen_posts}</strong></div>
        <div class="metric"><span>已下载</span><strong>${task.downloaded}</strong></div>
        <div class="metric"><span>下次检查</span><strong>${task.enabled ? relativeTime(task.next_run_at) : '已停用'}</strong></div>
      </div>
      <p class="task-path" title="${escapeHTML(task.video_dir)}">下载到：${escapeHTML(task.video_dir)}</p>
      ${running ? liveActivity(state.status.runner) : ''}
      <p class="task-message">${escapeHTML(task.last_message || (task.full_scan_done ? '增量缓存已就绪' : '等待首次扫描'))}<br><small>上次：${formatTime(task.last_run_at)}</small></p>
      <div class="task-actions">
        ${running ? `<button class="button small warning" data-action="pause-current" data-id="${task.id}">暂停当前工作</button>` : ''}
        <button class="button small primary" data-action="run" data-id="${task.id}" ${running ? 'disabled' : ''}>立即检查</button>
        <button class="button small secondary" data-action="edit" data-id="${task.id}" ${running ? 'disabled' : ''}>编辑</button>
        <button class="button small secondary" data-action="toggle" data-id="${task.id}">${task.enabled ? '暂停定时' : '启用定时'}</button>
        <button class="button small danger" data-action="delete" data-id="${task.id}" ${running ? 'disabled' : ''}>删除</button>
      </div>
    </article>`;
  }).join('');
  $('#task-empty').classList.toggle('visible', state.tasks.length === 0);
}

function renderFilters() {
  const select = $('#log-task-filter');
  const current = select.value;
  select.innerHTML = '<option value="0">全部任务</option>' + state.tasks.map(task =>
    `<option value="${task.id}">${escapeHTML(task.name || task.album_id.slice(0, 8))}</option>`).join('');
  select.value = [...select.options].some(option => option.value === current) ? current : '0';
}

function renderLogs() {
  $('#log-list').innerHTML = state.logs.map(log => `<tr>
    <td>${formatTime(log.timestamp)}</td><td>${escapeHTML(log.task_name || '系统')}</td>
    <td><span class="level ${escapeHTML(log.level)}">${escapeHTML(log.level)}</span></td>
    <td>${escapeHTML(log.event)}</td>
    <td class="message">${log.post_title ? `<strong>${escapeHTML(log.post_title)}</strong><br>` : ''}${escapeHTML(log.message)}</td>
  </tr>`).join('');
  $('#log-empty').style.display = state.logs.length ? 'none' : 'block';
}

function renderLogPagination() {
  const page = state.logPage.page || 1;
  const totalPages = state.logPage.total_pages || 0;
  $('#log-total').textContent = `共 ${state.logPage.total || 0} 条`;
  $('#log-page-label').textContent = `第 ${totalPages ? page : 0} / ${totalPages} 页`;
  $('#log-prev-page').disabled = page <= 1 || totalPages === 0;
  $('#log-next-page').disabled = totalPages === 0 || page >= totalPages;
  $('#delete-logs-button').disabled = (state.logPage.total || 0) === 0;
}

function openTaskDialog(task = null) {
  $('#dialog-title').textContent = task ? '编辑相册任务' : '添加相册任务';
  $('#task-id').value = task?.id || '';
  $('#task-name').value = task?.name || '';
  $('#source-type').value = task?.source_type || 'album';
  $('#source-url').value = task?.source_url || task?.album_url || '';
  if (task?.source_type === 'creator_plan') {
    $('#creator-plan').innerHTML = `<option value="${escapeHTML(task.plan_id)}">${escapeHTML(task.plan_name)}</option>`;
    $('#creator-plan').value = task.plan_id;
  } else {
    $('#creator-plan').innerHTML = '<option value="">请先读取档位</option>';
  }
  $('#video-dir').value = task?.video_dir || state.status?.default_video_dir || '';
  $('#interval-minutes').value = task?.interval_minutes || 60;
  $('#download-delay-seconds').value = task?.download_delay_seconds ?? 5;
  $('#task-enabled').checked = task ? task.enabled : true;
  $('#run-now').checked = !task;
  $('#form-error').textContent = '';
  syncSourceFields();
  $('#task-dialog').showModal();
}

function syncSourceFields() {
  const creatorPlan = $('#source-type').value === 'creator_plan';
  $('#creator-plan-field').classList.toggle('hidden', !creatorPlan);
  $('#source-url-label').textContent = creatorPlan ? '创作者主页地址' : '相册地址';
  $('#source-url').placeholder = creatorPlan ? 'https://ifdian.net/a/创作者标识' : 'https://ifdian.net/album/...';
  $('#creator-plan').required = creatorPlan;
}

async function loadCreatorPlans() {
  const creatorURL = $('#source-url').value.trim();
  if (!creatorURL) { $('#form-error').textContent = '请先输入创作者主页地址'; return; }
  const button = $('#load-plans-button');
  button.disabled = true; button.textContent = '读取中…'; $('#form-error').textContent = '';
  try {
    const plans = await api(`/api/creator-plans?creator_url=${encodeURIComponent(creatorURL)}`);
    $('#creator-plan').innerHTML = plans.length ? plans.map(plan =>
      `<option value="${escapeHTML(plan.plan_id)}">${escapeHTML(plan.name)} · ￥${escapeHTML(plan.price)} · ${plan.post_count} 条动态</option>`).join('')
      : '<option value="">没有可用档位</option>';
    $('#plan-help').textContent = plans.length ? `已读取 ${plans.length} 个可用档位；数量由爱发电分类接口返回。` : '该创作者没有可用档位。';
  } catch (error) { $('#form-error').textContent = error.message; }
  finally { button.disabled = false; button.textContent = '读取档位'; }
}

async function saveTask(event) {
  event.preventDefault();
  const id = $('#task-id').value;
  const payload = {
    name: $('#task-name').value.trim(), source_type: $('#source-type').value,
    source_url: $('#source-url').value.trim(), plan_id: $('#creator-plan').value,
    video_dir: $('#video-dir').value.trim(),
    interval_minutes: Number($('#interval-minutes').value), enabled: $('#task-enabled').checked,
    download_delay_seconds: Number($('#download-delay-seconds').value),
    run_now: $('#run-now').checked
  };
  try {
    await api(id ? `/api/tasks/${id}` : '/api/tasks', { method: id ? 'PUT' : 'POST', body: JSON.stringify(payload) });
    $('#task-dialog').close(); toast(id ? '任务已更新' : '任务已创建'); await loadAll();
  } catch (error) { $('#form-error').textContent = error.message; }
}

async function taskAction(event) {
  const button = event.target.closest('[data-action]');
  if (!button) return;
  const task = state.tasks.find(item => item.id === Number(button.dataset.id));
  if (!task) return;
  try {
    if (button.dataset.action === 'edit') return openTaskDialog(task);
    if (button.dataset.action === 'run') { await api(`/api/tasks/${task.id}/run`, { method: 'POST', body: '{}' }); toast('任务已加入队列'); }
    if (button.dataset.action === 'pause-current') { await api(`/api/tasks/${task.id}/pause`, { method: 'POST', body: '{}' }); toast('正在暂停当前工作'); }
    if (button.dataset.action === 'toggle') {
      await api(`/api/tasks/${task.id}`, { method: 'PUT', body: JSON.stringify({ name: task.name, source_type: task.source_type, source_url: task.source_url || task.album_url, plan_id: task.plan_id || '', video_dir: task.video_dir, interval_minutes: task.interval_minutes, download_delay_seconds: task.download_delay_seconds, enabled: !task.enabled, run_now: false }) });
      toast(task.enabled ? '任务已暂停' : '任务已启用');
    }
    if (button.dataset.action === 'delete') {
      if (!confirm(`确认删除“${task.name || task.album_id}”及其缓存和日志？已下载视频不会删除。`)) return;
      await api(`/api/tasks/${task.id}`, { method: 'DELETE' }); toast('任务已删除');
    }
    await loadAll();
  } catch (error) { toast(error.message, true); }
}

async function deleteFilteredLogs() {
  const taskSelect = $('#log-task-filter');
  const levelSelect = $('#log-level-filter');
  const taskID = taskSelect.value || '0';
  const level = levelSelect.value || '';
  const taskLabel = taskID === '0' ? '全部任务' : `任务“${taskSelect.selectedOptions[0]?.textContent || taskID}”`;
  const levelLabel = level ? `的“${levelSelect.selectedOptions[0]?.textContent || level}”级别` : '的全部级别';
  if (!confirm(`确认删除${taskLabel}${levelLabel}日志？此操作不可撤销。`)) return;
  try {
    const params = new URLSearchParams({ task_id: taskID, level });
    const result = await api(`/api/logs?${params}`, { method: 'DELETE' });
    state.logPage.page = 1;
    toast(`已删除 ${result.deleted} 条日志`);
    await loadAll();
  } catch (error) { toast(error.message, true); }
}

let toastTimer;
function toast(message, error = false) {
  const element = $('#toast');
  element.textContent = message; element.className = `toast visible${error ? ' error' : ''}`;
  clearTimeout(toastTimer); toastTimer = setTimeout(() => element.className = 'toast', 3000);
}

$('#new-task-button').addEventListener('click', () => openTaskDialog());
$('#refresh-button').addEventListener('click', () => loadAll(true));
$('#task-list').addEventListener('click', taskAction);
$('#task-form').addEventListener('submit', saveTask);
$('#source-type').addEventListener('change', syncSourceFields);
$('#load-plans-button').addEventListener('click', loadCreatorPlans);
$('#close-dialog').addEventListener('click', () => $('#task-dialog').close());
$('#cancel-dialog').addEventListener('click', () => $('#task-dialog').close());
$('#log-task-filter').addEventListener('change', () => { state.logPage.page = 1; loadAll(true); });
$('#log-level-filter').addEventListener('change', () => { state.logPage.page = 1; loadAll(true); });
$('#log-page-size').addEventListener('change', () => { state.logPage.page = 1; loadAll(true); });
$('#log-prev-page').addEventListener('click', () => { if (state.logPage.page > 1) { state.logPage.page--; loadAll(true); } });
$('#log-next-page').addEventListener('click', () => { if (state.logPage.page < state.logPage.total_pages) { state.logPage.page++; loadAll(true); } });
$('#delete-logs-button').addEventListener('click', deleteFilteredLogs);
loadAll();
setInterval(async () => {
  try {
    state.status = await api('/api/status');
    renderStatus(); renderTasks();
  } catch (error) { setServiceOffline(error.message); }
}, 1000);
setInterval(() => loadAll(false), 10000);
