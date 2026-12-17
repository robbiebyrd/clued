// The extension's own semantic-release steps (see ../release.config.mjs).
//
// prepare: stamp the release's version into package.json and
// package-lock.json, package the .vsix and publish it to the Visual Studio
// Marketplace with trusted publishing (vsce --oidc: GitHub's OIDC token is
// exchanged for a short Marketplace session; no key is stored). It runs
// before @semantic-release/git commits and tags, so a run that fails after
// publishing is completed by the next one: vsce --skip-duplicate passes over
// the version that is already up, and the commit and tag follow.
//
// publish: a GitHub release for the tag, with the .vsix attached, that is
// not marked Latest: the repository's Latest release stays the plugin's.
//
// Every command runs without a shell; nothing from a commit message is
// interpolated into one.
import { execFile } from 'node:child_process';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { promisify } from 'node:util';

const exec = promisify(execFile);

async function run(logger, cwd, env, cmd, args) {
  logger.log('%s %s', cmd, args.join(' '));
  const { stdout, stderr } = await exec(cmd, args, { cwd, env, maxBuffer: 64 * 1024 * 1024 });
  if (stdout.trim()) logger.log(stdout.trim());
  if (stderr.trim()) logger.log(stderr.trim());
}

const vsixOf = (version) => `clued-vscode-${version}.vsix`;

export async function verifyConditions(_config, { env }) {
  if (!env.GH_TOKEN && !env.GITHUB_TOKEN) {
    throw new Error('GH_TOKEN or GITHUB_TOKEN is needed to create the GitHub release.');
  }
  if (env.GITHUB_ACTIONS === 'true' && !env.ACTIONS_ID_TOKEN_REQUEST_URL) {
    throw new Error('The release job needs `permissions: id-token: write` for vsce --oidc.');
  }
}

export async function prepare(_config, { cwd, env, logger, nextRelease }) {
  const { version } = nextRelease;
  await run(logger, cwd, env, 'npm', ['version', version, '--no-git-tag-version', '--allow-same-version']);
  await run(logger, cwd, env, 'npm', ['run', 'package']);
  await run(logger, cwd, env, 'npx', ['--no-install', 'vsce', 'publish', '--oidc', '--skip-duplicate', '--packagePath', vsixOf(version)]);
}

export async function publish(_config, { cwd, env, logger, nextRelease }) {
  const { version, gitTag, notes } = nextRelease;
  const dir = await mkdtemp(join(tmpdir(), 'clued-vscode-notes-'));
  try {
    const notesFile = join(dir, 'notes.md');
    await writeFile(notesFile, notes || `Clued for VSCode ${version}`);
    await run(logger, cwd, { ...env, GH_TOKEN: env.GH_TOKEN || env.GITHUB_TOKEN }, 'gh', [
      'release', 'create', gitTag, vsixOf(version),
      '--title', `Clued for VSCode ${version}`,
      '--notes-file', notesFile,
      '--latest=false',
      '--verify-tag',
    ]);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
  return {
    name: 'Visual Studio Marketplace',
    url: 'https://marketplace.visualstudio.com/items?itemName=robbiebyrd.clued-vscode',
  };
}
