import { createHash } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { readFile, rename, stat, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';

const execute = promisify(execFile);
const statusNames = { pass: 'Pass', warn: 'Warning', fail: 'Fail', error: 'Error', missing: 'Missing' };
const recordedStatuses = new Set(['pass', 'warn', 'fail', 'error']);
const h = value => String(value ?? '').replace(/[&<>"']/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char]);
const plain = value => value == null ? '' : typeof value === 'object' ? JSON.stringify(value) : String(value);

function artifact(root, relative) {
  if (typeof relative !== 'string' || !relative) return null;
  const parts = relative.replaceAll('\\', '/').split('/');
  if (parts.some(part => !part || part === '.' || part === '..' || /[:\u0000-\u001f]/.test(part))) return null;
  return { filename: path.join(root, ...parts), relative: parts.join('/'), href: parts.map(encodeURIComponent).join('/') };
}

async function fileExists(file) {
  if (!file) return false;
  try { const info = await stat(file.filename); return info.isFile() && info.size > 0; }
  catch (error) { if (error.code === 'ENOENT') return false; throw error; }
}

async function inspectCell(root, expected, index, commit) {
  const metadataFile = artifact(root, expected.metadataPath);
  let record = null, issue = '', invalid = false;
  const hasMetadata = await fileExists(metadataFile);
  if (hasMetadata) {
    try {
      record = JSON.parse(await readFile(metadataFile.filename, 'utf8'));
      if (record?.id !== expected.id || record?.screenId !== expected.screenId || record?.deviceId !== expected.deviceId || !recordedStatuses.has(record?.status)) {
        throw new Error('The recorded cell identity or status does not match the manifest.');
      }
      if (commit && record.commit && record.commit !== commit) throw new Error('The recorded commit differs from the run manifest.');
      if (record.status === 'pass' && !record.screenshotPath) throw new Error('The pass result did not record a screenshot.');
      if (record.screenshotPath && record.screenshotPath !== expected.screenshotPath) throw new Error('The recorded screenshot path differs from the expected evidence.');
    } catch (error) { invalid = true; issue = error.message; }
  } else { issue = 'The expected result file is missing.'; }
  const shot = artifact(root, expected.screenshotPath);
  const hasScreenshot = await fileExists(shot);
  if (!hasScreenshot) issue += (issue ? ' ' : '') + 'The expected screenshot is missing.';
  const incomplete = !hasMetadata || !hasScreenshot || invalid;
  let status = !hasMetadata ? 'missing' : invalid ? 'error' : record.status;
  if (!hasScreenshot && status === 'pass') status = 'missing';
  return { ...expected, index, record, issue, status, incomplete, shot: hasScreenshot ? shot : null, meta: hasMetadata ? metadataFile : null };
}

async function inBatches(items, work) {
  const result = [];
  for (let start = 0; start < items.length; start += 20) {
    result.push(...await Promise.all(items.slice(start, start + 20).map((item, i) => work(item, start + i))));
  }
  return result;
}

async function checksum(file) {
  const hash = createHash('sha256');
  for await (const chunk of createReadStream(file.filename)) hash.update(chunk);
  return hash.digest('hex') + '  ' + file.relative;
}

async function atomicWrite(filename, value) {
  const temp = filename + '.' + process.pid + '.tmp';
  await writeFile(temp, value);
  await rename(temp, filename);
}

const sharedCSS = `
:root{
  color-scheme:light;
  --paper:#f8f8f4;--surface:#fff;--ink:#14352f;--muted:#455d59;--line:#c8d4ce;--link:#075869;--warn:#795300;--fail:#962b31;--pass:#23633f;--missing:#455460;font:16px/1.48 system-ui,sans-serif}

*{box-sizing:border-box}
body{margin:0;background:var(--paper);color:var(--ink)}
main{max-width:96rem;margin:auto;padding:clamp(1rem,3vw,3rem)}
h1,h2{font-family:Georgia,serif;font-weight:400;line-height:1.15;letter-spacing:-.025em}
h1{font-size:clamp(2.1rem,5vw,3.6rem);margin:0 0 .5rem}
h2{font-size:1.65rem;margin:1.8rem 0 .5rem}
p{margin:.4rem 0 .8rem}
a{color:var(--link);text-underline-offset:.16em}
a:focus-visible,select:focus-visible,summary:focus-visible,button:focus-visible,.scroll:focus-visible{outline:3px solid #9c5800;outline-offset:2px}
code,pre{font: .85em/1.35 ui-monospace,monospace;overflow-wrap:anywhere}
pre{white-space:pre-wrap}
small,.muted{color:var(--muted)}
nav{display:flex;flex-wrap:wrap;gap:.5rem 1.4rem;margin:1rem 0}
.tokens{display:flex;flex-wrap:wrap;gap:.55rem;margin:1rem 0}
.token,.status{padding:.14em .5em;border:1px solid var(--line);border-radius:.3rem;font-weight:650}
.token{background:var(--surface);font-variant-numeric:tabular-nums}
.pass{color:var(--pass)}
.warn{color:var(--warn)}
.fail,.error{color:var(--fail)}
.missing{color:var(--missing)}
.notice{border-left:4px solid var(--warn);padding:.4rem .75rem;background:#fff6da}
.identity{display:grid;grid-template-columns:max-content minmax(0,1fr);gap:.25rem .75rem;font-size:.9rem}
.identity dt{font-weight:650}
.identity dd{margin:0;overflow-wrap:anywhere}
.filters{display:flex;flex-wrap:wrap;gap:.6rem 1rem;align-items:end}
.filters label{display:grid;gap:.2rem;font-size:.9rem;font-weight:600;min-width:0;max-width:100%}
.filters select,.filters button{max-width:100%;min-height:2.5rem;padding:.3rem .5rem;font:inherit;color:var(--ink);background:var(--surface);border:1px solid var(--line);border-radius:.3rem}
.scroll{overflow:auto;max-height:70vh;border:1px solid var(--line);background:var(--surface)}
table{border-collapse:separate;border-spacing:0;font-size:.84rem}
th,td{border-bottom:1px solid var(--line);border-right:1px solid var(--line);padding:.38rem .55rem;text-align:left}
thead th{position:sticky;top:0;background:#eaf1ed;z-index:2}
tbody th{position:sticky;left:0;background:var(--surface);z-index:1}
thead th:first-child{left:0;z-index:3}
tbody th,thead th:first-child{min-width:9rem;max-width:14rem}
thead th{max-width:11rem;min-width:6rem;overflow-wrap:anywhere}
td>a{font-weight:650}
.cell{border-top:1px solid var(--line);padding:.5rem 0;overflow-wrap:anywhere;content-visibility:auto;contain-intrinsic-size:auto 2.8rem}
.cell>summary{cursor:pointer;min-height:2.15rem;padding:.25rem 0}
.cell:target{background:#eaf4ed}
.cell .identity{margin-left:.7rem}
.cell ul{margin:.5rem 0;padding-left:2rem}
.links{display:flex;flex-wrap:wrap;gap:.4rem 1.4rem;margin:.7rem}
.caption{font-size:.85rem;color:var(--muted)}
[hidden]{display:none!important}
details.run{margin:1rem 0}
details.run>summary{width:fit-content;cursor:pointer}
.skip{position:absolute;left:-999em}
.skip:focus{position:static}
.sheet{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,18rem),1fr));gap:1rem}
.sheet figure {margin:0;background:var(--surface);border:1px solid var(--line);border-radius:.45rem;padding:.65rem;break-inside:avoid}
.sheet img{display:block;width:100%;height:17rem;object-fit:contain;background:#eef1ee}
.sheet figcaption{margin-top:.5rem}
.sheet figcaption strong{display:block}
.sheet code{display:block;font-size:.7rem;color:var(--muted)}
@media print {
@page{margin:12mm}
body,main{background:white}
main{padding:0}
.filters,nav,.skip{display:none}
h1{font-size:22pt}
h2{font-size:14pt}
.sheet{grid-template-columns:repeat(2,minmax(0,1fr));gap:6mm}
.sheet img{height:54mm}
.sheet figure {border-radius:0}
a{color:inherit}
.scroll{max-height:none}
.sheet figcaption{font-size:9pt}
}
`;

function document(title, contents, script = '') {
  return '<!doctype html>\n<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>' + h(title) + '</title><style>' + sharedCSS + '</style></head><body><main>' + contents + '</main>' + (script ? '<script>' + script + '</script>' : '') + '</body></html>\n';
}
function identity(entries) {
  return '<dl class="identity">' + entries.filter(([,v]) => v != null && v !== '').map(([k,v]) => '<dt>' + h(k) + '</dt><dd>' + h(plain(v)) + '</dd>').join('') + '</dl>';
}
function unique(items) { return [...new Set(items.filter(Boolean))]; }
function summary(run, cells) {
  const counts = Object.fromEntries(Object.keys(statusNames).map(key => [key, cells.filter(cell => cell.status === key).length]));
  const incomplete = cells.filter(cell => cell.incomplete).length;
  return '<p>' + cells.length + ' scheduled combinations · ' + cells.filter(c => c.shot).length + ' screenshots · ' + incomplete + ' combinations with incomplete evidence.</p>' +
    (run.interrupted ? '<p class="notice">Run interrupted (' + h(plain(run.interrupted)) + ').</p>' : !run.finishedAt ? '<p class="notice">The run has no recorded finish time. This report reflects the evidence present when it was generated.</p>' : '') +
    (run.error ? '<pre class="notice">' + h(plain(run.error)) + '</pre>' : '') +
    '<div class="tokens">' + Object.entries(counts).map(([key,n]) => '<span class="token ' + key + '">' + statusNames[key] + ' ' + n + '</span>').join('') + '</div>';
}
function screenTitle(cell) { return cell.record?.screenTitle || cell.screen?.title || cell.screenId; }
function deviceDescription(cell) {
  const r = cell.record ?? {};
  const viewport = r.viewport?.width && r.viewport?.height ? r.viewport.width + ' × ' + r.viewport.height : '';
  return [r.engine, viewport, r.orientation, r.theme].filter(Boolean).join(' · ');
}
function renderEvidence(cell) {
  const r = cell.record ?? {};
  const findings = Array.isArray(r.findings) ? r.findings : [];
  const context = [];
  if (r.fixtureId) context.push('Fixture ' + r.fixtureId);
  if (r.pose && r.pose !== r.fixtureId) context.push('State ' + r.pose);
  if (r.variant) context.push('Variant ' + r.variant);
  if (r.engine) context.push([r.engine, r.browserVersion].filter(Boolean).join(' '));
  if (r.viewport) context.push(r.viewport.width + ' × ' + r.viewport.height + ' CSS px' + (r.deviceScaleFactor ? ' @ ' + r.deviceScaleFactor + '×' : ''));
  if (r.theme) context.push(r.theme + ' mode');
  if (r.screenshotSize) context.push('PNG ' + r.screenshotSize.width + ' × ' + r.screenshotSize.height + ' px');
  const failures = findings.map(finding => '<li><strong>' + h(finding.check ?? finding.severity ?? 'Check') + '</strong> ' + h(finding.message ?? plain(finding)) + (finding.element ? ' <code>' + h(plain(finding.element)) + '</code>' : '') + '</li>').join('');
  return '<details class="cell" id="cell-' + cell.index + '" data-screen="' + h(cell.screenId) + '" data-device="' + h(cell.deviceId) + '" data-status="' + cell.status + '" data-incomplete="' + cell.incomplete + '"><summary><span class="status ' + cell.status + '">' + statusNames[cell.status] + '</span> ' + h(screenTitle(cell)) + ' · ' + h(cell.deviceId) + '</summary>' +
    '<div class="links">' + (cell.shot ? '<a href="' + h(cell.shot.href) + '">Open screenshot</a>' : '') + (cell.meta ? '<a href="' + h(cell.meta.href) + '">Open recorded JSON</a>' : '') + '</div>' +
    (cell.issue ? '<p class="notice">' + h(cell.issue) + '</p>' : '') + (r.error ? '<pre>' + h(plain(r.error)) + '</pre>' : '') +
    (context.length ? '<p class="caption">' + h(context.join(' · ')) + '</p>' : '') +
    (r.commit ? '<p class="caption">Commit <code>' + h(r.commit) + '</code></p>' : '') +
    (failures ? '<ul>' + failures + '</ul>' : '') + '</details>';
}
function options(ids, labels) { return ids.map(id => '<option value="' + h(id) + '">' + h(labels.get(id) || id) + '</option>').join(''); }
function indexPage(run, cells) {
  const screens = unique(cells.map(c => c.screenId)), devices = unique(cells.map(c => c.deviceId));
  const titles = new Map(cells.filter(c => c.record?.screenTitle).map(c => [c.screenId, c.record.screenTitle]));
  const byScreen = new Map(screens.map(id => [id,new Map()]));
  for (const cell of cells) byScreen.get(cell.screenId).set(cell.deviceId,cell);
  for (const screen of run.screens ?? []) if (!titles.has(screen.id)) titles.set(screen.id,screen.title);
  const profiles = new Map((run.devices ?? []).map(d => [d.id,d]));
  const labels = new Map(devices.map(id => [id, [id, profiles.get(id)?.models?.[0]].filter(Boolean).join(' · ')]));
  const headings = devices.map(d => '<th scope="col" data-device="' + h(d) + '">' + h(d) + '</th>').join('');
  const profileRows = devices.filter(id => profiles.has(id)).map(id => {
    const d = profiles.get(id);
    return '<tr><th scope="row">' + h(id) + '</th><td>' + h(d.models?.join(', ')) + '</td><td>' + h(d.engine) + '</td><td>' + h(d.viewport?.width) + ' × ' + h(d.viewport?.height) + '</td><td>' + h(d.deviceScaleFactor) + '</td></tr>';
  }).join('');
  const rows = screens.map(s => '<tr data-screen="' + h(s) + '"><th scope="row">' + h(titles.get(s) || s) + '</th>' + devices.map(d => {
    const cell = byScreen.get(s).get(d);
    return '<td data-device="' + h(d) + '">' + (cell ? '<a class="' + cell.status + '" href="#cell-' + cell.index + '">' + statusNames[cell.status] + '</a><span class="excluded" hidden aria-label="Outside filter">·</span>' : '<span title="Not scheduled in this run">N/A</span>') + '</td>';
  }).join('') + '</tr>').join('');
  return document('Azul render audit', '<a class="skip" href="#evidence">Skip to individual results</a><h1>Azul render audit</h1>' + summary(run,cells) +
    '<nav aria-label="Audit files"><a href="overview.html">Printable visual overview</a><a href="run.json">Run manifest</a><a href="evidence.sha256">Evidence checksums</a></nav>' +
    '<details class="run"><summary>Run details</summary>' + identity([['Commit',run.commit],['Application commit',run.applicationCommit],['Application worktree',run.applicationDirty == null ? '' : run.applicationDirty ? 'Contains local edits' : 'Clean'],['Started',run.startedAt],['Finished',run.finishedAt],['Browsers',run.browserVersions],['Filters',run.filters],['Command',Array.isArray(run.command) ? run.command.join(' ') : run.command]]) + '</details>' +
    (profileRows ? '<details class="run"><summary>Devices and represented models</summary><div class="scroll" role="region" tabindex="0" aria-label="Device profile definitions"><table><thead><tr><th scope="col">Device profile</th><th scope="col">Represented models</th><th scope="col">Engine</th><th scope="col">Viewport (CSS px)</th><th scope="col">DPR</th></tr></thead><tbody>' + profileRows + '</tbody></table></div></details>' : '') +
    '<h2 id="coverage">Screen coverage</h2><form class="filters" id="filters" hidden><label>Result<select id="status"><option value="">All results</option><option value="problems">Failures and errors</option><option value="warn">Warnings</option><option value="incomplete">Missing or incomplete evidence</option><option value="pass">Passes</option></select></label>' +
    '<label>Screen<select id="screen"><option value="">All screens</option>' + options(screens,titles) + '</select></label><label>Device profile<select id="device"><option value="">All device profiles</option>' + options(devices,labels) + '</select></label><button type="reset">Clear filters</button></form>' +
    '<p id="matches" aria-live="polite"></p><p class="caption">Select a result for its screenshot, checks, and capture settings. Pass means the recorded checks succeeded. N/A marks a combination outside this run’s schedule.</p><div class="scroll" tabindex="0" role="region" aria-labelledby="coverage"><table id="matrix"><thead><tr><th scope="col">Screen / device profile</th>' + headings + '</tr></thead><tbody>' + rows + '</tbody></table></div>' +
    '<h2 id="evidence">Individual results</h2>' + cells.map(renderEvidence).join(''), filterScript);
}

const filterScript = `
const form = document.getElementById('filters'), entries = [...document.querySelectorAll('details.cell')];
const screen = document.getElementById('screen'), device = document.getElementById('device'), status = document.getElementById('status');
function update() {
  const shown = new Set(), screens = new Set(), devices = new Set();
  for (const item of entries) {
    const d = item.dataset;
    const outcome = !status.value || (status.value === 'problems' ? d.status === 'fail' || d.status === 'error' : status.value === 'incomplete' ? d.incomplete === 'true' : d.status === status.value);
    item.hidden = !outcome || (screen.value && screen.value !== d.screen) || (device.value && device.value !== d.device);
    if (!item.hidden) { shown.add('#' + item.id); screens.add(d.screen); devices.add(d.device); }
  }
  for (const row of document.querySelectorAll('#matrix tbody tr')) row.hidden = !screens.has(row.dataset.screen);
  for (const col of document.querySelectorAll('#matrix th[data-device],#matrix td[data-device]')) {
    col.hidden = !devices.has(col.dataset.device);
    const link = col.querySelector('a');
    if (link) { link.hidden = !shown.has(link.getAttribute('href')); col.querySelector('.excluded').hidden = !link.hidden; }
  }
  document.getElementById('matches').textContent = shown.size + ' of ' + entries.length + ' scheduled combinations shown.';
}
function openTarget() {
  const target = document.getElementById(location.hash.slice(1));
  if (target?.matches('details.cell')) { target.open = true; if (target.hidden) { form.reset(); update(); } target.scrollIntoView({block:'start'}); }
}
form.hidden = false; form.addEventListener('change',update); form.addEventListener('reset',() => setTimeout(update,0));
document.getElementById('matrix').addEventListener('click',event => { const link = event.target.closest('a'); if (link) { const target = document.getElementById(link.hash.slice(1)); if (target) target.open = true; } });
addEventListener('hashchange',openTarget); update(); openTarget();`;

function overviewCandidates(cells) {
  const available = cells.filter(c => c.shot);
  const picked = [], screens = new Set(), devices = new Set(), engines = new Set();
  const add = c => { picked.push(c); screens.add(c.screenId); devices.add(c.deviceId); engines.add(c.record?.engine); };
  // Show up to four distinct problematic screens first. Spread the rest across the scheduled screens and profiles.
  for (const status of ['error', 'fail', 'warn']) {
    for (const c of available) if (picked.length < 4 && c.status === status && !screens.has(c.screenId)) add(c);
  }
  const remaining = unique(available.map(c => c.screenId)).filter(id => !screens.has(id));
  const count = Math.min(remaining.length, 24 - picked.length);
  for (let i = 0; i < count; i++) {
    const id = remaining[count <= 1 ? 0 : Math.round(i * (remaining.length - 1) / (count - 1))];
    const candidates = available.filter(c => c.screenId === id);
    const next = candidates.find(c => !engines.has(c.record?.engine) && !devices.has(c.deviceId)) ?? candidates.find(c => !devices.has(c.deviceId)) ?? candidates[0];
    add(next);
  }
  for (const c of available) if (picked.length < 24 && !devices.has(c.deviceId)) add(c);
  return picked;
}

async function imageTool() {
  for (const command of ['magick', 'convert']) {
    try { const { stdout } = await execute(command, ['-version'], { timeout: 4000 }); if (stdout.includes('ImageMagick')) return command; }
    catch { /* ImageMagick is optional. The standalone overview can embed a bounded sample of originals. */ }
  }
  return null;
}

async function overviewPage(run, cells) {
  const candidates = overviewCandidates(cells);
  const thumbnails = candidates.length ? await imageTool() : null;
  const figures = [];
  let remainingBytes = 2_000_000;
  for (const c of candidates) {
    let buffer, mime;
    if (thumbnails) {
      try {
        const result = await execute(thumbnails, ['png:' + c.shot.filename, '-thumbnail', '400x380>', '-background', 'white', '-alpha', 'remove', '-strip', '-quality', '78', 'jpeg:-'], { encoding: 'buffer', maxBuffer: 2_000_000, timeout: 15_000 });
        buffer = result.stdout;
        mime = 'image/jpeg';
      } catch { /* Retain available originals when a specific image conversion fails. */ }
    }
    if (!buffer) {
      if ((await stat(c.shot.filename)).size > remainingBytes) continue;
      buffer = await readFile(c.shot.filename);
      mime = 'image/png';
    }
    if (buffer.length > remainingBytes) continue;
    remainingBytes -= buffer.length;
    const label = screenTitle(c) + ' on ' + c.deviceId;
    figures.push('<figure><img alt="' + h(label) + '" src="data:' + mime + ';base64,' + buffer.toString('base64') + '"><figcaption><strong>' + h(screenTitle(c)) + '</strong>' + h(c.deviceId) + ' · <span class="' + c.status + '">' + statusNames[c.status] + '</span><br><small>' + h(deviceDescription(c)) + '</small><code>' + h(c.shot.relative) + '</code></figcaption></figure>');
  }
  const explanation = figures.length ? 'Showing ' + figures.length + ' representative captures. The selection includes available findings first, then spans scheduled screens and device profiles.' : 'No screenshot could be embedded in this overview.';
  return document('Azul visual overview', '<h1>Azul visual overview</h1>' + summary(run, cells) + '<p>' + h(explanation) + '</p>' +
    identity([['Commit',run.commit],['Run started',run.startedAt]]) + '<nav aria-label="Companion files"><a href="index.html">Full evidence index</a></nav><div class="sheet">' + figures.join('') + '</div>');
}

export async function generateReport(outDir) {
  const root = path.resolve(outDir);
  const manifest = artifact(root, 'run.json');
  const run = JSON.parse(await readFile(manifest.filename, 'utf8'));
  if (!Array.isArray(run.expected)) throw new Error('run.json must list the expected screen and device combinations.');
  const screens = new Map((run.screens ?? []).map(screen => [screen.id,screen]));
  const cells = await inBatches(run.expected, (expected, index) => inspectCell(root, {...expected, screen: screens.get(expected.screenId)}, index, run.commit));
  const files = new Map([[manifest.relative,manifest]]);
  for (const cell of cells) for (const file of [cell.meta,cell.shot]) if (file) files.set(file.relative,file);
  const sums = await inBatches([...files.values()].sort((a,b) => a.relative.localeCompare(b.relative)), checksum);
  await atomicWrite(path.join(root, 'evidence.sha256'), sums.join('\n') + '\n');
  await atomicWrite(path.join(root, 'overview.html'), await overviewPage(run,cells));
  await atomicWrite(path.join(root, 'index.html'), indexPage(run,cells));
  return { expected: cells.length, screenshots: cells.filter(c => c.shot).length, incomplete: cells.filter(c => c.incomplete).length };
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  const [directory,extra] = process.argv.slice(2);
  if (!directory || extra) {
    console.error('Usage: node qa/render/report.mjs <output-directory>');
    process.exitCode = 2;
  } else {
    try { const counts = await generateReport(directory); console.log('Wrote index.html and overview.html for ' + counts.expected + ' scheduled combinations (' + counts.incomplete + ' with incomplete evidence).'); }
    catch (error) { console.error(error.message); process.exitCode = 1; }
  }
}
