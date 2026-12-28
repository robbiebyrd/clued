import { describe, expect, it } from 'vitest';
import { join } from 'node:path';
import { resolveFile } from '../src/view/files';
import { doc } from './helpers';

describe('resolveFile', () => {
  it('resolveFile joins root, dir and path', () => {
    const d = doc({ path: '0130-9ob-feat-x.md' });
    expect(resolveFile('/repo', 'docs/stories', d, () => true)).toBe(join('/repo', 'docs/stories', '0130-9ob-feat-x.md'));
  });

  it('an absolute dir, as mind-palace config prints it since v1.2.48, is used as it is', () => {
    const d = doc({ path: '0130-9ob-feat-x.md' });
    expect(resolveFile('/repo', '/repo/docs/stories', d, () => true)).toBe(join('/repo', 'docs', 'stories', '0130-9ob-feat-x.md'));
    expect(resolveFile('/repo/app', '/elsewhere/stories', d, () => true)).toBe(join('/elsewhere', 'stories', '0130-9ob-feat-x.md'));
  });

  it('an archived document is looked up under an absolute dir too', () => {
    const d = doc({ path: '0202-arc-feat-x.md', status: 'archived' });
    const archived = join('/repo', 'docs', 'stories', 'archive', '0202-arc-feat-x.md');
    expect(resolveFile('/repo', '/repo/docs/stories', d, (p) => p === archived)).toBe(archived);
  });

  it('an archived document not found there is looked up under <dir>/archive/<basename>', () => {
    const d = doc({ path: '0202-arc-feat-x.md', status: 'archived' });
    const archived = join('/repo', 'docs/stories', 'archive', '0202-arc-feat-x.md');
    expect(resolveFile('/repo', 'docs/stories', d, (p) => p === archived)).toBe(archived);
  });

  it('a path that already names archive/ is used as it is', () => {
    const d = doc({ path: 'archive/0202-arc-feat-x.md', status: 'archived' });
    const p = join('/repo', 'docs/stories', 'archive', '0202-arc-feat-x.md');
    expect(resolveFile('/repo', 'docs/stories', d, (x) => x === p)).toBe(p);
  });

  it('a path that would leave the directory stays inside it', () => {
    const d = doc({ path: '../../../etc/passwd' });
    expect(resolveFile('/repo', 'docs/stories', d, () => true)).toBe(join('/repo', 'docs/stories', 'passwd'));
  });
});
