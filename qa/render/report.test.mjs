import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { generateReport } from './report.mjs';

const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=', 'base64');
const pair = (screenId,deviceId) => ({
  id: screenId + '@' + deviceId, screenId, deviceId,
  metadataPath: 'cells/' + screenId + '/' + deviceId + '.json',
  screenshotPath: 'cells/' + screenId + '/' + deviceId + '.png',
});

test('regenerates offline evidence from incomplete, failed and subsequently recovered cells', async t => {
  const out = await mkdtemp(path.join(os.tmpdir(),'azul-render-report-'));
  t.after(() => rm(out,{recursive:true,force:true}));
  const pairs = [pair('lobby','phone'),pair('lobby','tablet'),pair('board','phone'),pair('board','tablet'),pair('history','phone')];
  const [pass,fail,missing,broken,stale] = pairs;
  await Promise.all(['lobby','board','history'].map(screen => mkdir(path.join(out,'cells',screen),{recursive:true})));
  const writeJSON = (name,value) => writeFile(path.join(out,name),JSON.stringify(value));
  const run = {schemaVersion:1,startedAt:'2026-11-29T03:00:00Z',finishedAt:null,commit:'abc123',expected:pairs};
  await writeJSON('run.json',run);
  await writeJSON(pass.metadataPath,{...pass,status:'pass',screenTitle:'Lobby',commit:run.commit});
  await writeFile(path.join(out,pass.screenshotPath),pixel);
  await writeJSON(fail.metadataPath,{...fail,status:'fail',findings:[{check:'overlap',message:'A < B & C'}]});
  await writeFile(path.join(out,missing.screenshotPath),pixel);
  await writeFile(path.join(out,broken.metadataPath),'{broken');
  await writeJSON(stale.metadataPath,{...stale,status:'pass',commit:'wrong'});
  const counts = await generateReport(out);
  assert.deepEqual(counts,{expected:5,screenshots:2,incomplete:4});
  const index = await readFile(path.join(out,'index.html'),'utf8');
  const sheet = await readFile(path.join(out,'overview.html'),'utf8');
  assert.match(index,/no recorded finish time/);
  assert.match(index,/A &lt; B &amp; C/);
  assert.match(index,/differs from the run manifest/);
  assert.match(index,/Not scheduled/);
  assert.match(index,/href="cells\/lobby\/phone\.png"/);
  assert.match(sheet,/src="data:image\/(jpeg|png);base64,/);
  assert.ok(!sheet.includes('<script>'));
  const sha = createHash('sha256').update(pixel).digest('hex');
  assert.ok((await readFile(path.join(out,'evidence.sha256'),'utf8')).includes(sha + '  ' + pass.screenshotPath));

  await writeJSON(missing.metadataPath,{...missing,status:'pass',commit:run.commit});
  await writeJSON('run.json',{...run,finishedAt:'2026-11-29T03:03:00Z',interrupted:'SIGTERM'});
  const updated = await generateReport(out);
  assert.equal(updated.incomplete,3);
  assert.match(await readFile(path.join(out,'index.html'),'utf8'),/Run interrupted \(SIGTERM\)/);
});
