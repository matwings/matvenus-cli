'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const path = require('node:path');
const fs = require('node:fs');

const root = path.resolve(process.env.MATVENUS_PACKAGE_ROOT || path.join(__dirname, '..'));
const pkg = require(path.join(root, 'package.json'));
const run = (...args) => spawnSync(process.execPath, [path.join(root, pkg.bin.matvenus), ...args], {
  encoding: 'utf8', env: { ...process.env, MATVENUS_API_URL: '://', MATVENUS_API_KEY: '' }
});

test('all five executables and public notices are present', () => {
  assert.equal(pkg.name, '@matwings/matvenus-cli');
  const dirs = ['darwin-amd64', 'darwin-arm64', 'linux-amd64', 'linux-arm64', 'windows-amd64'];
  assert.deepEqual(fs.readdirSync(path.join(root, 'binaries')).sort(), dirs);
  for (const dir of dirs) {
    const file = dir.startsWith('windows') ? 'matvenus.exe' : 'matvenus';
    const info = fs.statSync(path.join(root, 'binaries', dir, file));
    assert.ok(info.isFile() && info.size > 0);
    if (process.platform !== 'win32') assert.ok(info.mode & 0o100);
  }
  for (const name of ['LICENSE', 'THIRD_PARTY_NOTICES.txt', 'README.md', 'skills/matvenus/SKILL.md']) {
    assert.ok(fs.statSync(path.join(root, name)).isFile());
  }
});

test('version matches the package and the requested release', () => {
  const result = run('--json', '--version');
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stderr, '');
  assert.deepEqual(JSON.parse(result.stdout), {name: 'matvenus', version: pkg.version});
  if (process.env.EXPECTED_VERSION) assert.equal(pkg.version, process.env.EXPECTED_VERSION);
});

test('help, JSON, argument boundaries and failure exit codes survive the launcher', () => {
  assert.match(run('--help').stdout, /Usage: matvenus/);
  const { commands } = JSON.parse(run('--json', '--help').stdout);
  for (const command of ['jobs list', 'jobs validate', 'jobs submit', 'license', 'notices']) {
    assert.ok(commands.includes(command), command);
  }
  assert.ok(!commands.includes('quotes create'));
  for (const args of [['quotes', 'create', 'example'], ['tools', 'show', 'example', '--tool-version', 'v1']]) {
    const removed = run('--json', ...args);
    assert.equal(removed.status, 2);
    assert.equal(JSON.parse(removed.stdout).error.code, 'CLI_USAGE_ERROR');
  }
  const invalid = run('--json', 'jobs list');
  assert.equal(invalid.status, 2);
  assert.equal(JSON.parse(invalid.stdout).error.code, 'CLI_USAGE_ERROR');
  const config = run('--json', 'jobs', 'list');
  assert.equal(config.status, 2);
  assert.equal(JSON.parse(config.stdout).error.code, 'CLI_CONFIG_ERROR');
});
