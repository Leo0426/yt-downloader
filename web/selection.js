'use strict';

let selectingJobs = false;
let selectionPending = false;
let selectable = [];
const selectedJobs = new Set();
const bulkStates = {
  pause: new Set(['running', 'queued']),
  resume: new Set(['paused']),
  retry: new Set(['failed', 'canceled']),
  cancel: active,
};

function canControlJob(job) {
  return hasPermission('jobs.control') && (job.ownerId === accountUserID() || hasPermission('jobs.controlAll'));
}

function canCollectJob(job) {
  return isWebDeployment() && hasPermission('jobs.files') && finished.has(job.status) && !!job.path;
}

function bulkTargets(action) {
  const eligible = action === 'archives' ? canCollectJob : canControlJob;
  return selectable.filter(job => selectedJobs.has(job.id) && eligible(job) && (!bulkStates[action] || bulkStates[action].has(job.status)));
}

function syncSelection(visible) {
  selectable = visible.filter(job => canControlJob(job) || canCollectJob(job));
  const toggle = byId('toggle-selection');
  toggle.hidden = !selectable.length && !selectingJobs;
  toggle.disabled = selectionPending;
  toggle.setAttribute('aria-expanded', String(selectingJobs));
  toggle.textContent = selectingJobs ? '退出多选' : '批量操作';
  byId('selection-tools').hidden = !selectingJobs;
  if (!selectingJobs) return;
  const ids = new Set(selectable.map(job => job.id));
  for (const id of selectedJobs) if (!ids.has(id)) selectedJobs.delete(id);
  const all = byId('select-visible');
  all.checked = selectedJobs.size > 0 && selectedJobs.size === selectable.length;
  all.indeterminate = !all.checked && selectedJobs.size > 0;
  all.disabled = !selectable.length || selectionPending;
  byId('selection-count').textContent = '已选 ' + selectedJobs.size + ' 项';
  for (const button of document.querySelectorAll('[data-bulk]')) {
    button.hidden = button.dataset.bulk === 'archives'
      ? !isWebDeployment() || !hasPermission('jobs.files') : !hasPermission('jobs.control');
    const count = bulkTargets(button.dataset.bulk).length;
    button.dataset.label ||= button.textContent;
    button.textContent = button.dataset.label + (count ? ' (' + count + ')' : '');
    button.disabled = !count || selectionPending;
  }
}

byId('toggle-selection').addEventListener('click', () => {
  selectingJobs = !selectingJobs;
  selectedJobs.clear();
  renderJobs();
});
byId('select-visible').addEventListener('change', event => {
  selectedJobs.clear();
  if (event.target.checked) {
    for (const job of selectable.slice(0, 500)) selectedJobs.add(job.id);
    if (selectable.length > 500) notify('每次最多选择 500 项，已选中前 500 项。');
  }
  for (const check of document.querySelectorAll('.select-job')) check.checked = selectedJobs.has(check.closest('.job-row').dataset.id);
  syncSelection(selectable);
});
byId('jobs').addEventListener('change', event => {
  if (!event.target.matches('.select-job')) return;
  const id = event.target.closest('.job-row').dataset.id;
  if (event.target.checked && selectedJobs.size >= 500) {
    event.target.checked = false;
    notify('每次最多选择 500 项。');
    return;
  }
  if (event.target.checked) selectedJobs.add(id);
  else selectedJobs.delete(id);
  syncSelection(selectable);
});
byId('selection-tools').addEventListener('click', async event => {
  const button = event.target.closest('[data-bulk]');
  if (!button || selectionPending) return;
  const action = button.dataset.bulk;
  const ids = bulkTargets(action).map(job => job.id);
  if (!ids.length) return;
  if (action === 'delete' && !confirm(`删除所选的 ${ids.length} 条任务记录？进行中的任务会停止，已保存的媒体文件会保留。`)) return;
  if (action === 'cancel' && !confirm(`取消所选的 ${ids.length} 个未完成任务？`)) return;
  selectionPending = true;
  syncSelection(selectable);
  try {
    const response = await request('/api/' + action, {ids});
    if (action === 'archives') {
      const {ticket} = await response.json();
      const link = element('a');
      link.href = './api/archive?' + new URLSearchParams({ticket});
      link.download = 'YT-Downloads.zip';
      document.body.append(link);
      link.click();
      link.remove();
    }
    await refreshing;
    for (const id of ids) selectedJobs.delete(id);
    selectingJobs = selectedJobs.size > 0;
    if (action === 'archives') notify(`正在打包下载 ${ids.length} 份成品。`);
    else notify(`已对 ${ids.length} 项执行「${button.dataset.label}」。`);
  } catch (error) {
    notify(error.message);
  } finally {
    selectionPending = false;
    await refresh();
    renderJobs();
  }
});
