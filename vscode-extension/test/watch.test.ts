import { describe, expect, it } from 'vitest';
import { join } from 'node:path';
import type { Config } from '../src/model/types';
import { watchTargets } from '../src/view/watch';
import { config } from './helpers';

const withDirs = (plans: string, stories: string): Config => ({
  plan: { ...config.plan, dir: plans },
  story: { ...config.story, dir: stories },
});
const CONFIG_FILES = { base: '/repo', pattern: 'mind-palace.config.{yaml,json}' };

describe('watchTargets', () => {
  it('a relative directory is watched as a pattern of the workspace folder', () => {
    expect(watchTargets('/repo', withDirs('docs/plans', 'docs/stories'))).toEqual([
      { base: '/repo', pattern: 'docs/plans/**/*.md' },
      { base: '/repo', pattern: 'docs/stories/**/*.md' },
      CONFIG_FILES,
    ]);
  });

  it('an absolute directory inside the workspace folder gives the same patterns', () => {
    expect(watchTargets('/repo', withDirs('/repo/docs/plans', '/repo/docs/stories'))).toEqual(
      watchTargets('/repo', withDirs('docs/plans', 'docs/stories')),
    );
  });

  it('a directory outside the workspace folder is its own base', () => {
    expect(watchTargets('/repo', withDirs('/repo/docs/plans', '/elsewhere/stories'))).toEqual([
      { base: '/repo', pattern: 'docs/plans/**/*.md' },
      { base: join('/elsewhere', 'stories'), pattern: '**/*.md' },
      CONFIG_FILES,
    ]);
  });

  it('a relative directory that leaves the workspace folder is its own base too', () => {
    expect(watchTargets('/repo/app', withDirs('../docs/plans', 'docs/stories'))[0]).toEqual({
      base: join('/repo', 'docs', 'plans'),
      pattern: '**/*.md',
    });
  });

  it('a directory whose name a glob would misread is its own base', () => {
    expect(watchTargets('/repo', withDirs('docs/[plans]', 'docs/stories'))[0]).toEqual({
      base: join('/repo', 'docs', '[plans]'),
      pattern: '**/*.md',
    });
  });

  it('the workspace folder itself as a directory is watched whole', () => {
    expect(watchTargets('/repo', withDirs('/repo', 'docs/stories'))[0]).toEqual({ base: '/repo', pattern: '**/*.md' });
  });
});
