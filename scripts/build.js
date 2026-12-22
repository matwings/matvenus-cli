'use strict';
const { execFileSync } = require('node:child_process');
const { version } = require('../package.json');
execFileSync('go', ['run', './scripts/release', '--npm-binaries', '--version', version, '--output', 'binaries'], { stdio: 'inherit' });
