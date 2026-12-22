'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const path = require('node:path');
const os = require('node:os');
const fs = require('node:fs');

function release(t, tag, prerelease, ref = tag) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'matvenus-version-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const event = path.join(dir, 'event.json');
  const out = path.join(dir, 'out');
  fs.writeFileSync(event, JSON.stringify({ release: { tag_name: tag, prerelease } }));
  const result = spawnSync(process.execPath, ['scripts/version.js'], {
    env: { ...process.env, GITHUB_REF: 'refs/tags/' + ref, GITHUB_EVENT_PATH: event, GITHUB_OUTPUT: out }
  });
  if (result.status === 0) return fs.readFileSync(out, 'utf8');
  assert.equal(fs.existsSync(out), false);
  return null;
}

test('release tags select the matching npm channel', (t) => {
  assert.equal(release(t, 'v1.0.0', false), 'version=1.0.0\ntag=latest\n');
  assert.equal(release(t, 'v1.0.0-rc.1', true), 'version=1.0.0-rc.1\ntag=next\n');
  assert.equal(release(t, 'v1.0.0-rc.1', false), null);
  assert.equal(release(t, 'v1.0.0', true), null);
  assert.equal(release(t, 'v1.0.0', false, 'v0.2.4'), null);
  assert.equal(release(t, 'v1.00.1', false), null);
  assert.equal(release(t, '1.0.0', false), null);
});
