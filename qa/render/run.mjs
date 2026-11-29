import { execFileSync } from 'node:child_process';
import { mkdir, readFile, readdir, rename, writeFile } from 'node:fs/promises';
import { availableParallelism } from 'node:os';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';
import { serveDist } from './static-server.mjs';

const repo = fileURLToPath(new URL('../../', import.meta.url));
const help = `Usage: node qa/render/run.mjs [--full | --cell SCREEN@DEVICE] [options]

Run the full matrix by default. Each cell gets a fresh browser context.
  --list                      List matching cells without starting browsers
  --screen ID[,ID]            Select exact screen IDs
  --device ID[,ID]            Select exact device IDs
  --browser NAME[,NAME]       chromium, firefox, webkit
  --shard I/N                 Run the Ith of N interleaved shards, starting at 1
  --jobs N                    Concurrent cells (default up to 3, maximum 16)
  --out DIR                   New or empty artifact directory
  --dist DIR                  Production frontend (default web/dist)
  --fixtures FILE             Synthetic data (default qa/render/.cache/fixtures.json)
  --scale css|device          PNG resolution (default css; emulated DPR is preserved)
  --chromium-executable PATH  Compatible Chromium binary
  --firefox-executable PATH   Playwright-compatible Firefox binary
  --webkit-executable PATH    Playwright-compatible WebKit launcher
  --fail-on-warn              Return a failing exit code on geometry warnings
  --help                      Show this help

Use --list to find IDs. Rerun one cell with --cell SCREEN@DEVICE in a fresh
output directory. A shard gets its own output directory and manifest.`;
const flags = Object.fromEntries([
  'cell', 'screen', 'device', 'browser', 'shard', 'jobs', 'out', 'dist', 'fixtures', 'scale',
  'chromium-executable', 'firefox-executable', 'webkit-executable',
].map(name => [name, {type: 'string'}]));
for (const name of ['help', 'list', 'full', 'fail-on-warn']) flags[name] = {type: 'boolean'};
const engines = ['chromium', 'firefox', 'webkit'];
const isoNow = () => new Date().toISOString();
const clockTime = '2025-01-15T12:00:00.000Z';

function pickIds(value, catalog, name) {
  if (value === undefined) return catalog;
  const selected = value.split(',');
  for (const id of selected) {
    if (!catalog.includes(id)) throw Error(`Unknown ${name} "${id}". Use --list for valid IDs.`);
  }
  return selected;
}
function selectCells(args, screens, devices) {
  for (const list of [screens, devices]) {
    const ids = list.map(item => item.id);
    if (new Set(ids).size !== ids.length || ids.some(id => !/^[\w.-]+$/.test(id) || id.startsWith('.'))) {
      throw Error('Catalog IDs must be unique, filename-safe and non-empty');
    }
  }
  const screenIds = pickIds(args.screen, screens.map(s => s.id), 'screen');
  const deviceIds = pickIds(args.device, devices.map(d => d.id), 'device');
  const browserNames = pickIds(args.browser, engines, 'browser');
  const cells = [];
  for (const device of devices) {
    if (!engines.includes(device.engine)) throw Error(`Unsupported engine for ${device.id}: ${device.engine}`);
    for (const screen of screens) {
      const id = screen.id + '@' + device.id;
      if (args.cell && args.cell !== id) continue;
      if (screenIds.includes(screen.id) && deviceIds.includes(device.id) && browserNames.includes(device.engine)) {
        const stem = 'cells/' + screen.id + '/' + device.id;
        cells.push({id, screen, device, metadataPath: stem + '.json', screenshotPath: stem + '.png'});
      }
    }
  }
  if (!cells.length) throw Error('No cells matched the requested filters. Use --list to see available IDs.');
  if (!args.shard) return cells;
  const parts = /^(\d+)\/(\d+)$/.exec(args.shard);
  const i = Number(parts?.[1]), n = Number(parts?.[2]);
  if (!(i >= 1 && i <= n && n <= cells.length)) throw Error(`--shard must be I/N with 1 ≤ I ≤ N ≤ ${cells.length}`);
  return cells.filter((_, j) => j % n === i - 1);
}
async function writeAtomic(path, data) {
  await writeFile(path + '.partial', data);
  await rename(path + '.partial', path);
}
const writeJSON = (path, value) => writeAtomic(path, JSON.stringify(value, null, 2) + '\n');
function expectedPair(cell) {
  return {id: cell.id, screenId: cell.screen.id, deviceId: cell.device.id,
    metadataPath: cell.metadataPath, screenshotPath: cell.screenshotPath};
}
function optionsFor(device, theme) {
  const options = {
    viewport: device.viewport, screen: device.screen || device.viewport, deviceScaleFactor: device.deviceScaleFactor,
    hasTouch: device.hasTouch, locale: 'en-US', timezoneId: 'UTC', colorScheme: theme,
    reducedMotion: 'reduce', serviceWorkers: 'block', acceptDownloads: false,
  };
  if (device.engine !== 'firefox') options.isMobile = device.isMobile;
  if (device.userAgent) options.userAgent = device.userAgent;
  return options;
}
function asError(error) {
  return error instanceof Error ? error.message : String(error);
}

async function runCell(cell, env) {
  const {screen, device} = cell;
  const theme = screen.theme || 'light';
  const result = {...expectedPair(cell), screenshotPath: null, screenTitle: screen.title || screen.id,
    family: screen.family, variant: screen.variant ?? null, fixtureId: screen.fixtureId || screen.id,
    pose: screen.pose || screen.title || screen.id, fixtureStage: screen.fixture?.stage || null, engine: device.engine, browserVersion: env.versions[device.engine] || null,
    viewport: device.viewport, screen: device.screen || device.viewport, orientation: device.orientation, deviceScaleFactor: device.deviceScaleFactor,
    models: device.models, isMobile: device.isMobile, hasTouch: device.hasTouch, theme,
    commit: env.commit, startedAt: isoNow(), screenshotScale: env.scale, status: 'error', findings: [], metrics: {},
  };
  let context, page, guard, deadline;
  const exceptional = [];
  async function capture() {
    const data = await page.screenshot({animations: 'disabled', caret: 'hide', scale: env.scale, timeout: 10_000});
    await writeAtomic(resolve(env.out, cell.screenshotPath), data);
    result.screenshotPath = cell.screenshotPath;
    result.screenshotSize = {width: data.readUInt32BE(16), height: data.readUInt32BE(20)};
  }
  try {
    await mkdir(dirname(resolve(env.out, cell.metadataPath)), {recursive: true});
    const browser = await env.getBrowser(device.engine);
    result.browserVersion = browser.version();
    context = await browser.newContext(optionsFor(device, theme));
    // Bound expensive browser evaluations as well as locator and routing waits.
    deadline = setTimeout(() => {
      context.close({reason: 'Render cell exceeded 90 seconds'}).catch(() => {});
    }, 90_000);
    deadline.unref();
    context.setDefaultTimeout(8_000);
    context.setDefaultNavigationTimeout(15_000);
    // The synthetic API handler is registered later and gets first refusal. Any
    // request that falls through can reach only this run's static loopback host.
    await context.route('**/*', async route => {
      const url = new URL(route.request().url());
      if (url.origin !== env.baseURL || /^\/api(?:\/|$)/.test(url.pathname)) {
        exceptional.push('Unexpected request: ' + route.request().method() + ' ' + url.origin + url.pathname);
        return route.abort('blockedbyclient');
      }
      return route.continue();
    });
    await context.routeWebSocket('**/*', socket => {
      exceptional.push('Unexpected WebSocket: ' + new URL(socket.url()).origin);
      return socket.close({code: 1008, reason: 'Offline render fixture'});
    });
    page = await context.newPage();
    page.on('response', response => {
      if (response.status() >= 400 && ['script', 'stylesheet', 'font', 'image'].includes(response.request().resourceType())) {
        exceptional.push('Missing client asset: ' + response.status() + ' ' + new URL(response.url()).pathname);
      }
    });
    page.on('pageerror', error => exceptional.push('Uncaught page exception: ' + asError(error)));
    await page.clock.setFixedTime(new Date(clockTime));
    guard = await env.prepareScreen(page, screen, env.baseURL, env.fixtures);
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all([...document.images].filter(img => img.currentSrc).map(img => img.decode().catch(() => {})));
      await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
    });
    result.observed = await page.evaluate(() => ({path: location.pathname + location.search + location.hash,
      viewport: {width: innerWidth, height: innerHeight}, screen: {width: window.screen.width, height: window.screen.height}, deviceScaleFactor: devicePixelRatio,
      scroll: {x: scrollX, y: scrollY}, userAgent: navigator.userAgent, fontStatus: document.fonts.status,
      maxTouchPoints: navigator.maxTouchPoints, coarsePointer: matchMedia('(pointer: coarse)').matches,
      orientation: matchMedia('(orientation: portrait)').matches ? 'portrait' : 'landscape',
      colorScheme: matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'}));
    await capture();
    const audit = await env.auditGeometry(page, {screen, device});
    result.findings = audit.findings;
    result.metrics = audit.metrics;
    if (result.observed.viewport.width !== device.viewport.width ||
        result.observed.viewport.height !== device.viewport.height ||
        Math.abs(result.observed.deviceScaleFactor - device.deviceScaleFactor) > 0.01) {
      result.findings.push({check: 'emulation', severity: 'fail', element: 'window',
        message: 'Observed viewport or DPR differs from the selected device', details: result.observed});
    }
    const pixelRatio = env.scale === 'device' ? device.deviceScaleFactor : 1;
    const expectedPNG = {width: device.viewport.width * pixelRatio, height: device.viewport.height * pixelRatio};
    if (Math.abs(result.screenshotSize.width - expectedPNG.width) >= 1 ||
        Math.abs(result.screenshotSize.height - expectedPNG.height) >= 1) {
      result.findings.push({check: 'capture-size', severity: 'fail', element: 'screenshot',
        message: 'PNG size differs from the requested viewport and capture scale',
        details: {expected: expectedPNG, actual: result.screenshotSize}});
    }
    await guard.assertClean();
    if (exceptional.length) throw Error(exceptional.join('\n'));
    result.status = result.findings.some(f => f.severity === 'fail') ? 'fail' :
      result.findings.some(f => f.severity === 'warn') ? 'warn' : 'pass';
  } catch (error) {
    result.error = asError(error);
    if (exceptional.length) result.runtimeErrors = exceptional;
    if (page && !page.isClosed() && !result.screenshotPath) {
      try { await capture(); } catch (captureError) { result.captureError = asError(captureError); }
    }
  } finally {
    clearTimeout(deadline);
    if (context) await context.close().catch(() => {});
    result.finishedAt = isoNow();
    await writeJSON(resolve(env.out, cell.metadataPath), result);
  }
  return result;
}

async function main() {
  const {values: args} = parseArgs({options: flags, strict: true});
  if (args.help) return console.log(help);
  const [{screens, prepareScreen}, {devices}] = await Promise.all([import('./screens.mjs'), import('./devices.mjs')]);
  const cells = selectCells(args, screens, devices);
  if (args.list) return console.log(cells.map(cell => cell.id).join('\n'));
  const jobs = Number(args.jobs ?? Math.min(3, availableParallelism()));
  if (!Number.isInteger(jobs) || jobs < 1 || jobs > 16) throw Error('--jobs must be an integer from 1 to 16');
  const scale = args.scale || 'css';
  if (!['css','device'].includes(scale)) throw Error('--scale must be css or device');
  const startedAt = isoNow();
  const out = args.out ? resolve(args.out) : resolve(repo, 'qa/render/out', startedAt.replace(/:/g, '-') + '-' + process.pid);
  await mkdir(out, {recursive: true});
  if ((await readdir(out)).length) throw Error(`Output directory must be empty: ${out}`);
  const git = (...args) => execFileSync('git', ['-C', repo, ...args], {encoding: 'utf8'}).trim();
  const appPaths = ['web/src', 'web/public', 'web/index.html', 'web/package.json', 'web/package-lock.json', 'web/tsconfig.json', 'web/vite.config.ts'];
  const commit = git('rev-parse', 'HEAD');
  let baseCommit = null;
  try {
    baseCommit = execFileSync('git', ['-C', repo, 'merge-base', 'HEAD', 'origin/master'],
      {encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore']}).trim();
  } catch {
    const supplied = process.env.RENDER_BASE_SHA || process.env.GITHUB_BASE_SHA;
    if (/^[a-f0-9]{40}$/i.test(supplied || '')) baseCommit = supplied;
  }
  const workflowURL = process.env.GITHUB_ACTIONS === 'true' && process.env.GITHUB_REPOSITORY && process.env.GITHUB_RUN_ID ?
    `${process.env.GITHUB_SERVER_URL || 'https://github.com'}/${process.env.GITHUB_REPOSITORY}/actions/runs/${process.env.GITHUB_RUN_ID}` : null;
  const counts = {pass: 0, warn: 0, fail: 0, error: 0, missing: cells.length};
  const versions = {};
  const manifest = {
    schemaVersion: 1, startedAt, finishedAt: null, commit, baseCommit, tree: git('rev-parse', 'HEAD^{tree}'),
    dirty: Boolean(git('status', '--porcelain')), applicationCommit: git('log', '-1', '--format=%H', '--', ...appPaths),
    applicationDirty: Boolean(git('status', '--porcelain', '--', ...appPaths)), workflowURL,
    command: ['node', 'qa/render/run.mjs', ...process.argv.slice(2)], filters: args,
    browserVersions: versions, jobs, screenshotScale: scale, fixedClock: clockTime,
    screens: screens.map(({id, title, family, variant, pose, fixtureId, theme}) =>
      ({id, title, family, variant, pose: pose || title || id, fixtureId: fixtureId || id, theme: theme || 'light'})),
    devices, expected: cells.map(expectedPair), counts,
  };
  // Exclusive creation also prevents two shards racing to claim the same directory.
  await writeFile(resolve(out, 'run.json'), JSON.stringify(manifest, null, 2) + '\n', {flag: 'wx'});
  console.log(`Render audit: ${cells.length} cells, ${jobs} workers. Artifacts: ${out}`);
  let server, signal, completed = 0;
  const launches = new Map();
  const live = new Set();
  function onSignal(name) {
    signal = name;
    console.error(`${name}: finishing active cells and preserving the partial report.`);
  }
  process.on('SIGINT', onSignal);
  process.on('SIGTERM', onSignal);
  try {
    const [{auditGeometry}, playwright, {createHash}] = await Promise.all([
      import('./geometry.mjs'), import('playwright'), import('node:crypto'),
    ]);
    const fixtureBytes = await readFile(args.fixtures ? resolve(args.fixtures) : resolve(repo, 'qa/render/.cache/fixtures.json'));
    const fixtures = JSON.parse(fixtureBytes);
    const dist = args.dist ? resolve(args.dist) : resolve(repo, 'web/dist');
    const index = await readFile(resolve(dist, 'index.html'));
    const digest = data => createHash('sha256').update(data).digest('hex');
    manifest.fixtureSHA256 = digest(fixtureBytes);
    manifest.indexSHA256 = digest(index);
    manifest.playwrightVersion = JSON.parse(await readFile(new URL(import.meta.resolve('playwright/package.json')))).version;
    await writeJSON(resolve(out, 'run.json'), manifest);
    server = await serveDist(dist);
    function getBrowser(engine) {
      if (!launches.has(engine)) {
        const override = args[engine + '-executable'];
        const promise = playwright[engine].launch({headless: true, timeout: 30_000,
          ...(override ? {executablePath: resolve(override)} : {})}).then(browser => {
          versions[engine] = browser.version();
          live.add(browser);
          browser.on('disconnected', () => { launches.delete(engine); live.delete(browser); });
          return browser;
        });
        launches.set(engine, promise);
      }
      return launches.get(engine);
    }
    const env = {out, commit, versions, getBrowser, scale, fixtures, baseURL: server.baseURL, prepareScreen, auditGeometry};
    let next = 0;
    async function worker() {
      while (next < cells.length && !signal) {
        const cell = cells[next++];
        const result = await runCell(cell, env);
        counts[result.status]++;
        counts.missing--;
        completed++;
        if ((result.status === 'error' || result.status === 'fail') && counts.fail + counts.error <= 8) {
          const reason = result.error || result.findings.find(f => f.severity === 'fail')?.message;
          console.error(`[${result.status}] ${cell.id}: ${reason}`);
        }
        if (completed % 50 === 0 || completed === cells.length) console.log(`${completed}/${cells.length} captured or accounted for`);
      }
    }
    const workers = await Promise.allSettled(Array.from({length: Math.min(jobs, cells.length)}, worker));
    const rejected = workers.find(w => w.status === 'rejected');
    if (rejected) throw rejected.reason;
  } catch (error) {
    manifest.error = asError(error);
    console.error(manifest.error);
  } finally {
    await Promise.allSettled([...live].map(browser => browser.close()));
    if (server) await server.close();
    process.removeListener('SIGINT', onSignal);
    process.removeListener('SIGTERM', onSignal);
    manifest.finishedAt = isoNow();
    if (signal) manifest.interrupted = signal;
    await writeJSON(resolve(out, 'run.json'), manifest);
    const {generateReport} = await import('./report.mjs');
    await generateReport(out);
  }
  console.log(`Pass ${counts.pass}, warn ${counts.warn}, fail ${counts.fail}, error ${counts.error}, missing ${counts.missing}. ${out}/index.html`);
  if (signal) process.exitCode = signal === 'SIGINT' ? 130 : 143;
  else if (counts.fail || counts.error || counts.missing || manifest.error || (args['fail-on-warn'] && counts.warn)) process.exitCode = 1;
}
main().catch(error => { console.error(asError(error)); process.exitCode = 1; });
