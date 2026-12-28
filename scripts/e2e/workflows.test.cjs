// Exercises the actual bundled UI and download tools against loopback fixtures.
const {test, before, after} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const {once} = require('node:events');
const {createInterface} = require('node:readline');
const {execFileSync, spawn} = require('node:child_process');
const {randomUUID} = require('node:crypto');
const {chromium} = require('playwright-core');

let root, core, browser, source, origin, list;
const requests = [];
before(async () => {
  root = await fs.mkdtemp(path.join(os.tmpdir(), 'ytd-workflows-'));
  core = path.join(root, process.platform === 'win32' ? 'core.exe' : 'core');
  for (const tool of ['yt-dlp', 'deno', 'ffmpeg', 'ffprobe']) {
    execFileSync(tool, [tool.startsWith('ff') ? '-version' : '--version']);
  }
  execFileSync('go', ['build', '-o', core, '.'], {cwd: path.resolve(__dirname, '../..')});
  const fixture = path.join(root, 'movie.mp4');
  execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-f', 'lavfi', '-i', 'testsrc2=s=96x64:r=25',
    '-f', 'lavfi', '-i', 'anullsrc=r=32000:cl=mono', '-f', 'lavfi', '-i', 'anullsrc=r=48000:cl=mono',
    '-map', '0:v', '-map', '1:a', '-map', '2:a', '-c:v', 'libx264', '-g', '200', '-c:a', 'aac',
    '-metadata:s:a:0', 'language=eng', '-metadata:s:a:1', 'language=fra', '-t', '5', fixture]);
  const media = await fs.readFile(fixture);
  source = http.createServer((req, res) => {
    requests.push(req.url);
    const send = (type, data) => {
      res.writeHead(200, {'Content-Type': type, 'Content-Length': Buffer.byteLength(data)});
      res.end(data);
    };
    if (req.url.startsWith('/movie.mp4')) return send('video/mp4', media);
    if (req.url.endsWith('.vtt')) return send('text/vtt', 'WEBVTT\n\n00:00:00.250 --> 00:00:03.500\nTest\n');
    if (req.url === '/one') return send('text/html', '<html><title>Fixture</title><video src="movie.mp4">' +
      '<track kind="subtitles" srclang="en" src="en.vtt"><track kind="subtitles" srclang="zh-Hans" src="zh.vtt"></video></html>');
    if (req.url === '/list') return send('text/html', '<html><title>Collection</title>' +
      list.map(n => '<video src="movie.mp4?i=' + n + '"></video>').join('') + '</html>');
    if (req.url === '/chapters') {
      const data = {'@context': 'https://schema.org', '@type': 'VideoObject', name: 'Chapters',
        contentUrl: origin + '/movie.mp4', duration: 'PT5S', hasPart: [
          {'@type': 'Clip', name: 'First', startOffset: 0, endOffset: 1.2},
          {'@type': 'Clip', name: 'Second', startOffset: 1.2, endOffset: 5},
        ]};
      return send('text/html', '<html><title>Chapters</title><script type="application/ld+json">' +
        JSON.stringify(data) + '</script></html>');
    }
    res.writeHead(404).end();
  });
  source.listen(0, '127.0.0.1');
  await once(source, 'listening');
  origin = 'http://127.0.0.1:' + source.address().port;
  browser = await chromium.launch({channel: 'chrome', headless: true});
});

after(async () => {
  await browser?.close();
  source?.close();
  if (root) await fs.rm(root, {recursive: true, force: true});
});

async function workspace(t, web) {
  const testDir = await fs.mkdtemp(path.join(root, 'data-'));
  const downloads = await fs.mkdtemp(path.join(root, 'media-'));
  const env = {...process.env, YTDL_SETUP_TOKEN: randomUUID(), YTDL_PUBLIC_URL: '', YTDL_OIDC_CONFIG: ''};
  const mode = web ? ['-web', '-listen', '127.0.0.1:0', '-download-root', downloads] : ['-no-browser'];
  const service = spawn(core, [...mode, '-parent-pipe', '-data-dir', testDir], {env, stdio: ['pipe', 'pipe', 'inherit']});
  const exited = once(service, 'exit');
  t.after(async () => {
    service.stdin.end();
    const timeout = setTimeout(() => service.kill(), 6000);
    const [code] = await exited;
    clearTimeout(timeout);
    assert.equal(code, 0);
  });
  const page = await browser.newPage();
  const errors = [];
  page.on('pageerror', err => errors.push(err.message));
  t.after(async () => {
    await page.close();
    assert.deepEqual(errors, []);
  });
  const lines = createInterface({input: service.stdout});
  let entry;
  for await (const line of lines) {
    entry = line.match(/http:\/\/127\.0\.0\.1:\d+\S*/)?.[0];
    if (entry) break;
  }
  assert(entry, 'Go service did not start');
  await page.goto(entry);
  const field = id => page.locator('#' + id);
  const password = randomUUID();
  await field('gate-username').fill('admin');
  await field('gate-password').fill(password);
  await field('gate-confirm').fill(password);
  if (web) await field('gate-token').fill(env.YTDL_SETUP_TOKEN);
  await field('gate-submit').click();
  await page.locator('#add:enabled').waitFor();
  if (!web) {
    await field('nav-settings').click();
    await field('out-dir').fill(downloads);
    await field('save-settings').click();
    await page.waitForFunction(dir => document.querySelector('#folder-path').textContent === dir, downloads);
    await field('nav-queue').click();
  }
  async function complete(count) {
    await page.waitForFunction(n => document.querySelectorAll('.job-row:is([data-status=done],[data-status=cached],[data-status=failed])').length === n, count);
    const state = await (await page.request.get(new URL('/api/state', entry).href)).json();
    assert.equal(state.jobs.length, count);
    for (const job of state.jobs) {
      assert(['done', 'cached'].includes(job.status), job.message);
      assert.equal(await fs.realpath(path.dirname(job.path)), await fs.realpath(downloads));
    }
    return state.jobs;
  }
  return {page, field, complete};
}

test('Web clips, captions, ZIP downloads, playlist updates and chapters', async t => {
  const {page, field, complete} = await workspace(t, true);
  const before = requests.length;
  await field('urls').fill(origin + '/one');
  await field('preview-link').click();
  await page.locator('[data-language="en"]').click();
  await page.locator('[data-language="zh-Hans"]').click();
  await field('batch-separate').check();
  await field('clip-start').fill('0:01.25');
  await field('clip-end').fill('1');
  await field('submit-preview').click();
  assert.match(await field('preview-error').innerText(), /终点必须晚于起点/);
  await field('clip-end').fill('4.5');
  assert(await field('preview-error').isHidden());
  assert.match(await field('submit-preview').innerText(), /3/);
  await field('submit-preview').click();
  const clips = await complete(3);
  assert.deepEqual(clips.map(j => j.status), ['done', 'cached', 'cached']);
  assert.equal(await field('clip-start').inputValue(), '');
  for (const name of ['/en.vtt', '/zh.vtt']) assert.equal(requests.slice(before).filter(n => n === name).length, 1);
  await field('toggle-selection').click();
  await field('select-visible').check();
  const downloading = page.waitForEvent('download');
  await page.locator('[data-bulk="archives"]').click();
  const zip = await fs.readFile(await (await downloading).path());
  assert.equal(zip.subarray(0, 2).toString(), 'PK');
  for (const {path: file} of clips) assert(zip.includes(await fs.readFile(file)), 'missing stored attachment');
  await field('selection-tools').waitFor({state: 'hidden'});

  if (await field('reset-batch').isHidden()) await page.locator('#batch-options summary').click();
  await field('reset-batch').click();
  list = [1, 2];
  await field('urls').fill(origin + '/list');
  await field('preview-link').click();
  await field('collection-mark').click();
  await field('only-new').waitFor();
  await field('close-preview').click();
  list = [3, 2, 1];
  await field('urls').fill(origin + '/one');
  await field('collections-open').click();
  await page.locator('.collection-row .action').click();
  await field('only-new').waitFor();
  assert(await field('only-new').isChecked());
  assert.equal(await page.locator('.preview-item:visible').count(), 1);
  await field('preview-number').check();
  await field('preview-all').check();
  await field('submit-preview').click();
  const update = (await complete(4)).at(-1);
  assert.equal(update.url, origin + '/movie.mp4?i=3');
  assert.match(path.basename(update.path), /^0001 - /);
  assert.equal(await field('urls').inputValue(), origin + '/one');

  await field('urls').fill(origin + '/chapters');
  await field('batch-format').selectOption('m4a');
  await field('preview-link').click();
  await field('preview-chapter').selectOption('1');
  assert.equal(await field('clip-start').inputValue(), '0:01.2');
  await field('batch-audio-language').fill('fr');
  await field('split-chapters').check();
  assert(await field('clip-controls').isHidden());
  await field('submit-preview').click();
  const split = (await complete(5)).at(-1);
  assert.equal(split.options.audioLanguage, 'fr');
  assert.equal(split.options.splitChapters, true);
  const result = await fs.readFile(split.path);
  for (const name of ['0001 - First.m4a', '0002 - Second.m4a']) assert(result.includes(name));
  await page.setViewportSize({width: 320, height: 720});
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

test('Desktop standalone SRT needs no video download', async t => {
  const {page, field, complete} = await workspace(t, false);
  const n = requests.length;
  await field('urls').fill(origin + '/one');
  await field('batch-format').selectOption('srt');
  assert(await field('batch-quality').isDisabled());
  await field('add').click();
  assert.match(await field('input-error').innerText(), /字幕语言/);
  await field('batch-subtitles').fill('zh,en');
  await field('clip-start').fill('1.25');
  await field('clip-end').fill('4.5');
  await field('add').click();
  const jobs = await complete(2);
  assert(!requests.slice(n).some(name => name.startsWith('/movie.mp4')));
  for (const j of jobs) assert((await fs.readFile(j.path, 'utf8')).includes('00:00:00,000 --> 00:00:02,250'));
  await field('toggle-selection').click();
  assert(await page.locator('[data-bulk="archives"]').isHidden());
  assert.equal(await page.locator('[data-action="open"]').first().innerText(), '打开字幕');
});

test('Public prefix hides local sign-in hints while LAN retains both methods', async t => {
  const page = await browser.newPage({viewport: {width: 390, height: 780}});
  t.after(() => page.close());
  for (const ssoOnly of [true, false]) {
    const prefix = ssoOnly ? '/downloader/' : '/';
    const entry = 'https://media.example' + prefix;
    await page.route('**/*', async route => {
      const url = route.request().url();
      if (!url.startsWith(entry)) return route.abort();
      const file = url.slice(entry.length);
      if (file === 'api/auth/session') {
        return route.fulfill({json: {user: null, setupRequired: false, oidcLogin: entry + 'auth/oidc', ssoOnly}});
      }
      if (!/^[\w.-]*$/.test(file)) return route.abort();
      return route.fulfill({path: path.join(__dirname, '../../web', file || 'index.html')});
    });
    await page.goto(entry);
    await page.waitForSelector('#gate-oidc:visible', {timeout: 4000});
    assert.equal(await page.locator('#gate-form').isVisible(), !ssoOnly);
    assert.equal(await page.locator('.gate-divider').isVisible(), !ssoOnly);
    assert.equal(await page.locator('#gate-oidc').getAttribute('href'), entry + 'auth/oidc');
    await page.unrouteAll({behavior: 'wait'});
  }
});
