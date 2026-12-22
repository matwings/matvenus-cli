'use strict';

const { appendFileSync, readFileSync } = require('node:fs');
const { tag_name: tag, prerelease } = JSON.parse(readFileSync(process.env.GITHUB_EVENT_PATH, 'utf8')).release;
const match = /^v((?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(-(?:alpha|beta|rc)\.(?:0|[1-9]\d*))?)$/.exec(tag);
if (!match || Boolean(match[2]) !== prerelease || process.env.GITHUB_REF !== 'refs/tags/' + tag) {
  throw new Error('Use vX.Y.Z for stable releases or vX.Y.Z-rc.N, -alpha.N or -beta.N for pre-releases. Check the GitHub pre-release flag.');
}
appendFileSync(process.env.GITHUB_OUTPUT, 'version=' + match[1] + '\ntag=' + (prerelease ? 'next' : 'latest') + '\n');
