#!/usr/bin/env node
'use strict';

const { spawn } = require('node:child_process');
const path = require('node:path');

const os = process.platform === 'win32' ? 'windows' : process.platform;
const arch = process.arch === 'x64' ? 'amd64' : process.arch;
const target = os + '-' + arch;
if (!['linux-amd64', 'linux-arm64', 'darwin-amd64', 'darwin-arm64', 'windows-amd64'].includes(target)) {
  console.error('matvenus does not support ' + target);
  process.exit(1);
}

const name = os === 'windows' ? 'matvenus.exe' : 'matvenus';
const executable = path.join(__dirname, '..', 'binaries', target, name);
const child = spawn(executable, process.argv.slice(2), { stdio: 'inherit' });
child.on('error', (err) => {
  console.error('Cannot start matvenus: ' + err.message);
  process.exitCode = 1;
});
if (os !== 'windows') {
  for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
    process.on(signal, () => child.kill(signal));
  }
}
child.on('exit', (code, signal) => {
  if (signal) {
    process.removeAllListeners(signal);
    process.kill(process.pid, signal);
  } else {
    process.exitCode = code;
  }
});
