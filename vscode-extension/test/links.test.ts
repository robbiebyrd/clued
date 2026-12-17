import { describe, expect, it } from 'vitest';
import { join } from 'node:path';
import { resolveImage, resolveLink, type LinkContext } from '../src/preview/links';

const root = '/repo';
const docFile = join(root, 'docs', 'stories', '0130-9ob-feat-x.md');
const planFile = join(root, 'docs', 'plans', '0014-tqk-impl-x.md');
const ctx: LinkContext = {
  root,
  docFile,
  docAt: (p) => (p === planFile ? { kind: 'plan', id: '0014-tqk' } : undefined),
};

describe('resolveLink', () => {
  it('clued:doc/story/0130-9ob previews', () => {
    expect(resolveLink('clued:doc/story/0130-9ob', ctx)).toEqual({ type: 'preview', kind: 'story', id: '0130-9ob' });
    expect(resolveLink('clued:doc/bogus/0130-9ob', ctx)).toEqual({ type: 'ignore' });
    expect(resolveLink('clued:doc/plan/--help', ctx)).toEqual({ type: 'ignore' });
    expect(resolveLink('clued:doc/plan/.x', ctx)).toEqual({ type: 'ignore' });
  });

  it('http and https open externally, other schemes and #anchors are ignored', () => {
    expect(resolveLink('https://github.com/x', ctx)).toEqual({ type: 'external', url: 'https://github.com/x' });
    expect(resolveLink('http://example.com/', ctx)).toEqual({ type: 'external', url: 'http://example.com/' });
    for (const href of ['#steps', 'mailto:a@b.c', 'file:///etc/passwd', 'javascript:alert(1)', 'command:workbench.action.quit', '']) {
      expect(resolveLink(href, ctx)).toEqual({ type: 'ignore' });
    }
  });

  it('a relative .md link to a known document previews it', () => {
    expect(resolveLink('../plans/0014-tqk-impl-x.md', ctx)).toEqual({ type: 'preview', kind: 'plan', id: '0014-tqk' });
  });

  it('a relative link to another file opens it', () => {
    expect(resolveLink('../../README.md', ctx)).toEqual({ type: 'openFile', path: join(root, 'README.md') });
  });

  it('clued:file/ paths resolve from the root', () => {
    expect(resolveLink('clued:file/mind-palace/go.mod', ctx)).toEqual({ type: 'openFile', path: join(root, 'mind-palace', 'go.mod') });
    expect(resolveLink('clued:file/docs/plans/0014-tqk-impl-x.md', ctx)).toEqual({ type: 'preview', kind: 'plan', id: '0014-tqk' });
  });

  it('a leading / resolves from the root', () => {
    expect(resolveLink('/PROTOCOL.md', ctx)).toEqual({ type: 'openFile', path: join(root, 'PROTOCOL.md') });
  });

  it('query and fragment are dropped and %20 decoded', () => {
    expect(resolveLink('../../My%20File.md?x=1#top', ctx)).toEqual({ type: 'openFile', path: join(root, 'My File.md') });
  });

  it('paths that leave the root are ignored', () => {
    expect(resolveLink('../../../etc/passwd', ctx)).toEqual({ type: 'ignore' });
    expect(resolveLink('clued:file/../outside', ctx)).toEqual({ type: 'ignore' });
    expect(resolveLink('%2e%2e/%2e%2e/%2e%2e/x', ctx)).toEqual({ type: 'ignore' });
    expect(resolveLink('../../%ZZ', ctx)).toEqual({ type: 'ignore' });
  });

  it('a path through a symlink that leaves the root is ignored', () => {
    const link = join(root, 'docs', 'x');
    const realpath = (p: string) => (p.startsWith(link) ? '/etc' + p.slice(link.length) : p);
    const c = { ...ctx, realpath };
    expect(resolveLink('clued:file/docs/x/passwd', c)).toEqual({ type: 'ignore' });
    expect(resolveLink('../x/passwd', c)).toEqual({ type: 'ignore' });
    expect(resolveLink('clued:file/README.md', c)).toEqual({ type: 'openFile', path: join(root, 'README.md') });
  });
});

describe('resolveImage', () => {
  it('https and data:image sources load as they are', () => {
    expect(resolveImage('https://example.com/a.png', ctx)).toEqual({ type: 'url', url: 'https://example.com/a.png' });
    expect(resolveImage('data:image/png;base64,AAAA', ctx)).toEqual({ type: 'url', url: 'data:image/png;base64,AAAA' });
  });

  it('a relative or rooted source is a workspace file', () => {
    expect(resolveImage('img/a%20b.png', ctx)).toEqual({ type: 'file', path: join(root, 'docs', 'stories', 'img', 'a b.png') });
    expect(resolveImage('/assets/logo.svg', ctx)).toEqual({ type: 'file', path: join(root, 'assets', 'logo.svg') });
  });

  it('other schemes and paths outside the root are ignored', () => {
    for (const src of ['http://example.com/a.png', 'file:///etc/x.png', 'data:text/html,hi', '../../../x.png', '', 'javascript:alert(1)']) {
      expect(resolveImage(src, ctx)).toEqual({ type: 'ignore' });
    }
    const realpath = (p: string) => (p.includes('/docs/stories/img') ? '/tmp/elsewhere.png' : p);
    expect(resolveImage('img/a.png', { ...ctx, realpath })).toEqual({ type: 'ignore' });
  });
});
