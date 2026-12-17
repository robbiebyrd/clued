// semantic-release for the VSCode extension, run from this folder by
// .github/workflows/vscode-extension.yml on every push to main that touches it.
//
// semantic-release-monorepo keeps only the commits that change this folder
// and tags releases clued-vscode-v<version>. Conventional Commits pick the
// bump: a breaking change ("feat!:" or a "BREAKING CHANGE:" footer) is major,
// "feat:" is minor, and anything else that touches the extension is a
// patch, so every such push releases.
import { fileURLToPath } from 'node:url';

// An absolute path: semantic-release-monorepo imports every plugin from its
// own folder, where a relative one would not resolve.
const vsce = fileURLToPath(new URL('./release/vsce.mjs', import.meta.url));

export default {
  extends: 'semantic-release-monorepo',
  branches: ['main'],
  plugins: [
    [
      '@semantic-release/commit-analyzer',
      {
        preset: 'conventionalcommits',
        releaseRules: [
          { breaking: true, release: 'major' },
          { type: 'feat', release: 'minor' },
          { release: 'patch' },
        ],
      },
    ],
    ['@semantic-release/release-notes-generator', { preset: 'conventionalcommits' }],
    ['@semantic-release/changelog', { changelogFile: 'CHANGELOG.md', changelogTitle: '# Changelog' }],
    vsce,
    [
      '@semantic-release/git',
      {
        assets: ['package.json', 'package-lock.json', 'CHANGELOG.md'],
        message: 'chore(release): clued-vscode ${nextRelease.version} [skip ci]\n\n${nextRelease.notes}',
      },
    ],
  ],
};
