'use strict';

let customBatchOptions = false;

function batchExtras() {
  const audio = byId('batch-quality').disabled;
  return {
    subtitleLanguages: audio ? '' : languageInput('batch-subtitles'),
    autoSubtitles: !audio && byId('batch-auto').checked,
    metadata: byId('batch-metadata').checked,
    audioBitrate: audio ? Number(byId('batch-bitrate').value) : 0,
  };
}

function syncBatchOptions(audio) {
  const defaults = state.preferences?.download || {};
  if (!customBatchOptions) {
    const field = byId('batch-subtitles');
    if (field.value !== (defaults.subtitleLanguages || '')) field.value = defaults.subtitleLanguages || '';
    byId('batch-auto').checked = !!defaults.autoSubtitles;
    byId('batch-metadata').checked = !!defaults.metadata;
    byId('batch-bitrate').value = defaults.audioBitrate || 0;
  }
  for (const id of ['subtitle-label', 'auto-label', 'subtitle-help']) byId(id).hidden = audio;
  byId('bitrate-label').hidden = !audio;
  const extra = batchExtras();
  const options = [audio ? (extra.audioBitrate ? extra.audioBitrate + ' kbps' : '自动码率')
    : extra.subtitleLanguages ? '字幕 ' + extra.subtitleLanguages : '不嵌入字幕',
    extra.subtitleLanguages && extra.autoSubtitles && '允许自动字幕', extra.metadata && '媒体信息'];
  byId('batch-summary').textContent = options.filter(Boolean).join(' · ');
  byId('reset-batch').disabled = !customBatchOptions;
  const codes = extra.subtitleLanguages.toLowerCase().split(',');
  for (const button of byId('preview-languages').querySelectorAll('[data-language]')) {
    button.setAttribute('aria-pressed', String(codes.includes(button.dataset.language.toLowerCase())));
  }
}

byId('batch-options').addEventListener('input', () => {
  customBatchOptions = true;
  syncBatchOptions(byId('batch-quality').disabled);
});
byId('reset-batch').addEventListener('click', () => {
  customBatchOptions = false;
  syncBatchOptions(byId('batch-quality').disabled);
});

function previewDuration(seconds) {
  if (!seconds || seconds <= 0) return '';
  const minutes = Math.floor(seconds / 60);
  const pad = n => String(n).padStart(2, '0');
  return [minutes >= 60 && Math.floor(minutes / 60), minutes >= 60 ? pad(minutes % 60) : minutes,
    pad(Math.floor(seconds % 60))].filter(n => n !== false).join(':');
}

function initPreview() {
  const dialog = byId('preview-dialog');
  const options = byId('batch-options');
  const submit = byId('submit-preview');
  const all = byId('preview-all');
  const search = byId('preview-search');
  const items = byId('preview-items');
  const languages = byId('preview-languages');
  let source, controller, start, wasOpen, more;
  let rows = [];

  function syncChecks() {
    const visible = rows.filter(row => !row.label.hidden);
    const checked = visible.filter(row => row.check.checked).length;
    all.checked = checked > 0 && checked === visible.length;
    all.indeterminate = checked > 0 && checked < visible.length;
    all.disabled = !visible.length;
    const count = rows.filter(row => row.check.checked).length;
    submit.disabled = !count || pendingSubmission;
    const action = more ? '加入并翻页' : '加入队列';
    submit.textContent = count ? action + '（' + count + '）' : action;
  }

  function showLanguages(label, codes, automatic) {
    if (!codes?.length || byId('batch-quality').disabled) return;
    const group = element('div', 'language-group');
    group.append(element('span', 'help', label));
    for (const code of codes) {
      const button = element('button', 'action', code);
      button.type = 'button';
      button.dataset.language = code;
      button.addEventListener('click', () => {
        const input = byId('batch-subtitles');
        const chosen = languageInput(input.id).split(',').filter(Boolean);
        const index = chosen.findIndex(c => c.toLowerCase() === code.toLowerCase());
        if (index >= 0) chosen.splice(index, 1);
        else if (chosen.length < 3) {
          chosen.push(code);
          if (automatic) byId('batch-auto').checked = true;
        } else {
          display('preview-error', '最多可选 3 种语言，请先取消一种。');
          return;
        }
        display('preview-error', '');
        input.value = chosen.join(',');
        options.open = true;
        input.dispatchEvent(new Event('input', {bubbles: true}));
      });
      group.append(button);
    }
    languages.append(group);
  }

  async function loadPage(offset) {
    if (pendingSubmission) return;
    if (rows.some(row => row.check.checked) && !confirm('切换页面将取消当前勾选，继续吗？')) return;
    controller?.abort();
    const probe = new AbortController();
    controller = probe;
    start = offset;
    more = false;
    rows = [];
    items.replaceChildren();
    languages.replaceChildren();
    search.value = '';
    syncChecks();
    byId('preview-heading').textContent = '预览与选集';
    byId('preview-status').textContent = '正在解析链接，关闭窗口可停止预览…';
    byId('preview-results').hidden = byId('preview-pagination').hidden = true;
    display('preview-error', '');
    try {
      const response = await request('/api/preview', {urls: [source], start}, probe.signal);
      const data = await response.json();
      if (probe.signal.aborted || !dialog.open) return;
      more = data.more;
      byId('preview-heading').textContent = data.title || '预览与选集';
      const info = [data.items.length + ' 项可选', data.skipped && '跳过 ' + data.skipped + ' 个重复或不可用条目',
        data.more && '还有下一页', data.resolutions?.length && '源画质 ' + data.resolutions.map(n => n + 'p').join(' / ')];
      byId('preview-status').textContent = info.filter(Boolean).join(' · ');
      rows = data.items.map(item => {
        const label = element('label', 'preview-item');
        const check = element('input');
        check.type = 'checkbox';
        check.checked = !data.collection;
        const name = item.title || item.url;
        label.title = item.url;
        label.append(check, element('span', 'item-number', item.index), element('bdi', '', name),
          element('span', 'item-duration', previewDuration(item.duration)));
        return {label, check, item, search: (item.index + ' ' + name).toLowerCase()};
      });
      items.replaceChildren(...rows.map(row => row.label));
      items.scrollTop = 0;
      showLanguages('原字幕', data.subtitles, false);
      showLanguages('自动字幕', data.automatic?.filter(code => !data.subtitles?.includes(code)), true);
      byId('preview-number-label').hidden = !data.collection;
      byId('preview-options').append(options);
      syncBatchOptions(byId('batch-quality').disabled);
      byId('preview-results').hidden = false;
      byId('preview-pagination').hidden = !data.more && start === 1;
      byId('previous-items').disabled = start === 1;
      byId('next-items').disabled = !data.more;
      syncChecks();
    } catch (error) {
      if (probe.signal.aborted) return;
      byId('preview-status').textContent = '';
      display('preview-error', error.message);
      byId('preview-pagination').hidden = start === 1;
      byId('previous-items').disabled = start === 1;
      byId('next-items').disabled = true;
    }
  }

  byId('preview-link').addEventListener('click', () => {
    if (!loaded || pendingSubmission || !hasPermission('jobs.create')) return;
    const {urls, invalid} = inspectLinks(urlInput.value);
    if (invalid || urls.length !== 1) {
      display('input-error', '请先粘贴一个视频、播放列表或频道链接，再预览选集。');
      urlInput.focus();
      return;
    }
    source = urls[0];
    display('preview-feedback', '');
    byId('preview-number').checked = false;
    wasOpen = options.open;
    display('input-error', '');
    const format = byId('batch-format').value || state.preferences.download.format || 'mp4';
    const quality = byId('batch-quality');
    byId('preview-format').textContent = [format.toUpperCase(), !quality.disabled && quality.selectedOptions[0].textContent].filter(Boolean).join(' · ');
    dialog.showModal();
    loadPage(1);
  });
  byId('next-items').addEventListener('click', () => loadPage(start + 500));
  byId('previous-items').addEventListener('click', () => loadPage(start - 500));
  all.addEventListener('change', () => {
    for (const row of rows) if (!row.label.hidden) row.check.checked = all.checked;
    syncChecks();
  });
  search.addEventListener('input', () => {
    const q = search.value.trim().toLowerCase();
    for (const row of rows) row.label.hidden = !row.search.includes(q);
    syncChecks();
  });
  items.addEventListener('change', syncChecks);
  submit.addEventListener('click', async () => {
    const selected = rows.filter(row => row.check.checked).map(row => row.item);
    if (!selected.length) return;
    submit.disabled = true;
    const numbered = !byId('preview-number-label').hidden && byId('preview-number').checked;
    byId('preview-results').inert = true;
    const saved = await submitBatch({items: selected, numbered}, 0, more);
    byId('preview-results').inert = false;
    if (saved && more && dialog.open) {
      rows = [];
      await loadPage(start + 500);
    } else syncChecks();
  });
  for (const id of ['cancel-preview', 'close-preview']) {
    byId(id).addEventListener('click', () => { if (!pendingSubmission) dialog.close(); });
  }
  dialog.addEventListener('cancel', event => { if (pendingSubmission) event.preventDefault(); });
  dialog.addEventListener('close', () => {
    controller?.abort();
    rows = [];
    items.replaceChildren();
    languages.replaceChildren();
    byId('batch-options-home').append(options);
    options.open = wasOpen;
  });
}
initPreview();
