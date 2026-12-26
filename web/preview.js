'use strict';

let customBatchOptions = false;

function batchFormat() {
  return byId('batch-format').value || state.preferences?.download?.format || 'mp4';
}

function parseClipTime(input) {
  const text = input.trim().replaceAll('：', ':');
  if (!text) return 0;
  if (!/^(?:\d+:){0,2}\d+(?:\.\d{1,3})?$/.test(text)) return NaN;
  const [clock, fraction = ''] = text.split('.');
  const parts = clock.split(':');
  if (parts.slice(1).some(n => n.length > 2 || Number(n) >= 60)) return NaN;
  return parts.reduce((s, n) => s * 60 + Number(n), 0) * 1000 + Number(fraction.padEnd(3, '0'));
}

function clockTime(ms = 0) {
  const time = previewDuration(ms / 1000) || '0:00';
  const fraction = String(ms % 1000).padStart(3, '0').replace(/0+$/, '');
  return fraction ? time + '.' + fraction : time;
}

function clipLabel({startMs, endMs}) {
  return clockTime(startMs) + ' – ' + (endMs ? clockTime(endMs) : '结尾');
}

function readClip(items = []) {
  const startMs = parseClipTime(byId('clip-start').value);
  const endText = byId('clip-end').value.trim();
  const endMs = parseClipTime(endText);
  const limit = 3600000000;
  if (!Number.isSafeInteger(startMs) || startMs >= limit) return {error: '起点时间无效，请输入秒数或时分秒。', field: 'clip-start'};
  if (!Number.isSafeInteger(endMs) || endMs > limit) return {error: '终点时间无效，请输入秒数或时分秒。', field: 'clip-end'};
  if (endText && endMs <= startMs) return {error: '终点必须晚于起点，留空可截到结尾。', field: 'clip-end'};
  const bad = items.find(item => item.duration > 0 && startMs >= item.duration * 1000);
  if (bad) return {error: '起点超出第 ' + bad.index + ' 项的时长。', field: 'clip-start'};
  return {startMs, endMs};
}

function clearClip() {
  display(byId('preview-dialog').open ? 'preview-error' : 'input-error', '');
  byId('clip-start').value = byId('clip-end').value = '';
  byId('preview-chapter').value = '';
  syncBatchOptions();
}

function separateSubtitles() {
  return !isAudioFormat(batchFormat()) && batchFormat() !== 'srt' && byId('batch-separate').checked;
}

function splittingChapters() {
  return byId('preview-dialog').open && !byId('split-control').hidden && byId('split-chapters').checked;
}

function outputCount(count) {
  if (splittingChapters()) return count;
  const languages = batchExtras().subtitleLanguages.split(',').filter(Boolean).length;
  if (batchFormat() === 'srt') return count * Math.max(1, languages);
  return count * (separateSubtitles() ? languages + 1 : 1);
}

function batchExtras() {
  const audio = isAudioFormat(batchFormat());
  return {
    audioLanguage: batchFormat() === 'srt' ? '' : languageInput('batch-audio-language'),
    subtitleLanguages: audio ? '' : languageInput('batch-subtitles'),
    autoSubtitles: !audio && byId('batch-auto').checked,
    metadata: batchFormat() !== 'srt' && byId('batch-metadata').checked,
    audioBitrate: audio ? Number(byId('batch-bitrate').value) : 0,
  };
}

function syncBatchOptions() {
  const audio = isAudioFormat(batchFormat());
  const srt = batchFormat() === 'srt';
  const defaults = state.preferences?.download || {};
  if (!customBatchOptions) {
    const audioField = byId('batch-audio-language');
    if (audioField.value !== (defaults.audioLanguage || '')) audioField.value = defaults.audioLanguage || '';
    const field = byId('batch-subtitles');
    if (field.value !== (defaults.subtitleLanguages || '')) field.value = defaults.subtitleLanguages || '';
    byId('batch-auto').checked = !!defaults.autoSubtitles;
    byId('batch-metadata').checked = !!defaults.metadata;
    byId('batch-bitrate').value = defaults.audioBitrate || 0;
  }
  for (const id of ['subtitle-label', 'auto-label', 'subtitle-help']) byId(id).hidden = audio;
  byId('bitrate-label').hidden = !audio;
  byId('audio-language-label').hidden = byId('batch-audio-help').hidden = srt;
  byId('metadata-label').hidden = srt;
  byId('separate-label').hidden = srt || audio;
  byId('subtitle-caption').textContent = srt ? '字幕语言' : '嵌入字幕';
  byId('subtitle-help').textContent = srt ? '填写 1 到 3 种语言，逗号分隔。每种语言生成一个 SRT 文件，仅下载字幕。'
    : '留空不嵌入。最多 3 种语言，用逗号分隔。缺少所选语言时对应任务会失败。';
  const split = splittingChapters();
  byId('clip-controls').hidden = byId('clip-help').hidden = split;
  byId('split-help').hidden = !split;
  byId('preview-chapter').disabled = split;
  byId('separate-caption').textContent = split ? 'ZIP 内附每章 SRT' : '同时另存 SRT';
  const clip = split ? {} : readClip();
  const cutting = !!(clip.startMs || clip.endMs);
  byId('clip-reset').disabled = !byId('clip-start').value && !byId('clip-end').value;
  byId('clip-length').textContent = clip.error || (clip.endMs ? '时长 ' + clockTime(clip.endMs - clip.startMs) : '');
  byId('clip-length').classList.toggle('invalid', !!clip.error);
  const extra = batchExtras();
  const options = [extra.audioLanguage && '音轨 ' + extra.audioLanguage, audio ? (extra.audioBitrate ? extra.audioBitrate + ' kbps' : '自动码率')
    : extra.subtitleLanguages ? '字幕 ' + extra.subtitleLanguages : srt ? '待选语言' : '不嵌入字幕',
    split && '按章拆分为 ZIP',
    separateSubtitles() && (split ? '附每章 SRT' : '另存 SRT'),
    clip.error ? '时间待修正' : cutting && '截取 ' + clipLabel(clip),
    extra.subtitleLanguages && extra.autoSubtitles && '允许自动字幕', extra.metadata && '媒体信息'];
  byId('batch-summary').textContent = options.filter(Boolean).join(' · ');
  byId('reset-batch').disabled = !customBatchOptions && byId('clip-reset').disabled;
  for (const button of byId('preview-audio').querySelectorAll('[data-audio]')) {
    button.setAttribute('aria-pressed', String(extra.audioLanguage.toLowerCase() === button.dataset.audio.toLowerCase()));
  }
  const codes = extra.subtitleLanguages.toLowerCase().split(',');
  for (const button of byId('preview-languages').querySelectorAll('[data-language]')) {
    button.setAttribute('aria-pressed', String(codes.includes(button.dataset.language.toLowerCase())));
  }
}

byId('batch-options').addEventListener('input', event => {
  display(byId('preview-dialog').open ? 'preview-error' : 'input-error', '');
  if (event.target.id.startsWith('clip-')) byId('preview-chapter').value = '';
  else customBatchOptions = true;
  syncBatchOptions();
});
byId('clip-reset').addEventListener('click', clearClip);
byId('reset-batch').addEventListener('click', () => {
  customBatchOptions = false;
  byId('batch-separate').checked = false;
  clearClip();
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
  let source, controller, start, wasOpen, more, fromSaved;
  let collectionId = '', marking = false, pageTitle = '';
  const onlyNew = byId('only-new');
  const mark = byId('collection-mark');
  let rows = [];
  const chapter = byId('preview-chapter');
  let chapters = [];
  const split = byId('split-chapters');
  split.addEventListener('change', () => {
    display('preview-error', '');
    syncBatchOptions();
    syncChecks();
  });
  chapter.addEventListener('change', () => {
    display('preview-error', '');
    const choice = chapters[chapter.value];
    if (!choice) return clearClip();
    byId('clip-start').value = clockTime(choice.startMs);
    byId('clip-end').value = clockTime(choice.endMs);
    options.open = true;
    syncBatchOptions();
  });

  function syncChecks() {
    const visible = rows.filter(row => !row.label.hidden);
    const checked = visible.filter(row => row.check.checked).length;
    all.checked = checked > 0 && checked === visible.length;
    all.indeterminate = checked > 0 && checked < visible.length;
    all.disabled = !visible.length;
    const count = rows.filter(row => row.check.checked).length;
    const outputs = outputCount(count);
    submit.disabled = !count || outputs > 500 || pendingSubmission || marking;
    mark.disabled = !rows.length || pendingSubmission || marking || (collectionId && rows.every(r => r.seen));
    display('preview-limit', outputs > 500 ? '共 ' + outputs + ' 个任务，单批上限为 500，请减少勾选数量或字幕语言。' : '');
    const action = more ? '加入并翻页' : '加入队列';
    submit.textContent = count ? action + '（' + outputs + '）' : action;
  }

  options.addEventListener('input', () => { if (dialog.open) syncChecks(); });
  byId('reset-batch').addEventListener('click', () => { if (dialog.open) syncChecks(); });

  function showAudio(codes) {
    const target = byId('preview-audio');
    target.replaceChildren();
    if (!codes?.length || batchFormat() === 'srt') return;
    const group = element('div', 'language-group');
    group.append(element('span', 'help', '音轨'));
    for (const code of ['', ...codes]) {
      const button = element('button', 'action', code || '来源默认');
      button.type = 'button';
      button.dataset.audio = code;
      button.addEventListener('click', () => {
        const input = byId('batch-audio-language');
        input.value = code;
        input.dispatchEvent(new Event('input', {bubbles: true}));
      });
      group.append(button);
    }
    target.append(group);
  }

  function showLanguages(label, codes, automatic) {
    if (!codes?.length || isAudioFormat(batchFormat())) return;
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

  function filterResults() {
    const q = search.value.trim().toLowerCase();
    for (const row of rows) {
      row.label.hidden = !row.search.includes(q) || (onlyNew.checked && row.seen);
    }
    const noneNew = onlyNew.checked && rows.every(row => row.seen);
    items.dataset.empty = noneNew ? '本页没有新增，取消「仅看新增」可查看所有条目。' : '没有匹配的条目';
    syncChecks();
  }

  function syncCollection(truncated) {
    const count = rows.filter(row => !row.seen).length;
    byId('only-new-label').hidden = !collectionId;
    mark.textContent = collectionId ? '标记本页已看' : '收藏并记住本页';
    byId('collection-count').textContent = collectionId ? '本页新增 ' + count + ' 项' : '跟进列表更新';
    byId('collection-help').textContent = collectionId
      ? '已看包括手动标记和从此列表加入队列的条目。' + (truncated ? '仅保留最近 5000 项记录，较早条目可能重新显示为新增。' : '')
      : '收藏会将本页全部条目标记为已看。以后可在「我的收藏」中手动检查新增。';
    for (const row of rows) {
      row.flag.textContent = collectionId ? (row.seen ? '已看' : '新增') : '';
      row.flag.hidden = !collectionId;
      row.flag.classList.toggle('fresh', !row.seen);
    }
    filterResults();
  }

  mark.addEventListener('click', async () => {
    if (marking || pendingSubmission || !rows.length) return;
    marking = true;
    syncChecks();
    display('preview-error', '');
    display('preview-feedback', '');
    byId('preview-results').inert = true;
    try {
      const response = await request('/api/collections', {
        collectionId, urls: [source], title: pageTitle, items: rows.map(row => ({url: row.item.url})),
      });
      const saved = await response.json();
      display('preview-feedback', collectionId ? '本页已标记为已看。' : '已收藏并记住本页。');
      collectionId = saved.id;
      for (const row of rows) row.seen = true;
      if (rows.some(row => row.check.checked)) onlyNew.checked = false;
      syncCollection(saved.truncated);
    } catch (err) {
      display('preview-error', err.message);
    } finally {
      marking = false;
      byId('preview-results').inert = false;
      syncChecks();
    }
  });

  async function loadPage(offset) {
    if (pendingSubmission || marking) return;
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
      collectionId = data.collectionId || '';
      pageTitle = data.title || '';
      const seenIndices = new Set(data.seenIndices || []);
      byId('collection-bar').hidden = !data.collection;
      onlyNew.checked = !!collectionId && (start === 1 ? fromSaved : onlyNew.checked);
      byId('preview-tools').hidden = !data.collection;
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
        const flag = element('span', 'item-flag');
        const caption = element('bdi', '', name);
        caption.prepend(flag);
        label.append(check, element('span', 'item-number', item.index), caption,
          element('span', 'item-duration', previewDuration(item.duration)));
        return {label, check, item, flag, seen: seenIndices.has(item.index), search: (item.index + ' ' + name).toLowerCase()};
      });
      items.replaceChildren(...rows.map(row => row.label));
      items.scrollTop = 0;
      syncCollection(data.truncated);
      showAudio(data.audioLanguages);
      showLanguages('原字幕', data.subtitles, false);
      showLanguages('自动字幕', data.automatic?.filter(code => !data.subtitles?.includes(code)), true);
      byId('preview-number-label').hidden = !data.collection;
      byId('preview-options').append(options);
      chapters = data.chapters || [];
      split.checked = false;
      byId('split-control').hidden = !data.canSplit || batchFormat() === 'srt';
      byId('split-label').textContent = '按章拆分为 ZIP（共 ' + chapters.length + ' 章）';
      byId('chapter-label').hidden = !chapters.length;
      chapter.replaceChildren(new Option('选择一个章节…', ''), ...chapters.map((ch, i) =>
        new Option((i + 1) + ' · ' + (ch.title || '未命名') + '  ' + clipLabel(ch), i)));
      syncBatchOptions();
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
    openPreview(urls[0], false);
  });
  function openPreview(link, saved) {
    source = link;
    fromSaved = saved;
    onlyNew.checked = saved;
    display('preview-feedback', '');
    byId('preview-number').checked = false;
    wasOpen = options.open;
    display('input-error', '');
    const format = byId('batch-format').value || state.preferences.download.format || 'mp4';
    const quality = byId('batch-quality');
    byId('preview-format').textContent = [format.toUpperCase(), !quality.disabled && quality.selectedOptions[0].textContent].filter(Boolean).join(' · ');
    dialog.showModal();
    loadPage(1);
  }
  initCollections(openPreview);
  byId('next-items').addEventListener('click', () => loadPage(start + 500));
  byId('previous-items').addEventListener('click', () => loadPage(start - 500));
  all.addEventListener('change', () => {
    for (const row of rows) if (!row.label.hidden) row.check.checked = all.checked;
    syncChecks();
  });
  search.addEventListener('input', filterResults);
  onlyNew.addEventListener('change', () => {
    if (onlyNew.checked) {
      for (const row of rows) if (row.seen) row.check.checked = false;
    }
    filterResults();
  });
  items.addEventListener('change', syncChecks);
  submit.addEventListener('click', async () => {
    const selected = rows.filter(row => row.check.checked).map(row => row.item);
    if (marking || !selected.length) return;
    submit.disabled = true;
    const numbered = !byId('preview-number-label').hidden && byId('preview-number').checked;
    const saved = await submitBatch({items: selected, numbered, collectionId, splitChapters: splittingChapters()}, 0, more, fromSaved);
    if (saved && more && dialog.open) {
      rows = [];
      await loadPage(start + 500);
    } else syncChecks();
  });
  for (const id of ['cancel-preview', 'close-preview']) {
    byId(id).addEventListener('click', () => { if (!pendingSubmission && !marking) dialog.close(); });
  }
  dialog.addEventListener('cancel', event => { if (pendingSubmission || marking) event.preventDefault(); });
  dialog.addEventListener('close', () => {
    controller?.abort();
    rows = [];
    items.replaceChildren();
    languages.replaceChildren();
    byId('batch-options-home').append(options);
    options.open = wasOpen;
    split.checked = false;
    syncBatchOptions();
  });
}
initPreview();
