'use strict';

function initCollections(openPreview) {
  const dialog = byId('collections-dialog');
  const list = byId('collections-list');
  let requestID = 0;

  function render(entries) {
    list.replaceChildren();
    display('collections-status', entries.length ? '' : '还没有收藏。粘贴列表链接，在「预览 / 选集」中选择「收藏并记住本页」。');
    for (const entry of entries) {
      const row = element('article', 'collection-row');
      const main = element('div', 'collection-main');
      const title = element('h3', 'job-title', entry.title || entry.url);
      title.title = entry.url;
      const updated = jobDate.format(new Date(entry.updated));
      main.append(title, element('p', 'help', [new URL(entry.url).host, '已看 ' + entry.seenCount + ' 项', '上次标记 ' + updated].join(' · ')));
      const open = element('button', 'action', '检查新增');
      open.type = 'button';
      open.addEventListener('click', () => {
        dialog.close();
        openPreview(entry.url, true);
      });
      const remove = element('button', 'quiet', '移除');
      remove.type = 'button';
      remove.addEventListener('click', async () => {
        if (!confirm('移除此收藏和已看记录？下载任务和文件将保留。')) return;
        const id = requestID;
        list.inert = true;
        display('collections-error', '');
        try {
          await request('/api/collections/remove', {collectionId: entry.id});
          if (id === requestID) render(entries.filter(e => e.id !== entry.id));
        } catch (err) {
          if (id === requestID) display('collections-error', err.message);
        } finally {
          if (id === requestID) list.inert = false;
        }
      });
      row.append(main, open, remove);
      list.append(row);
    }
  }

  byId('collections-open').addEventListener('click', async () => {
    if (!loaded || pendingSubmission || !hasPermission('jobs.create')) return;
    const id = ++requestID;
    list.inert = false;
    list.replaceChildren();
    display('collections-status', '正在读取收藏…');
    display('collections-error', '');
    dialog.showModal();
    try {
      const response = await request('/api/collections');
      const entries = await response.json();
      if (id === requestID) render(entries);
    } catch (err) {
      if (id !== requestID) return;
      display('collections-status', '');
      display('collections-error', err.message);
    }
  });
  byId('collections-close').addEventListener('click', () => dialog.close());
}
