import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { runInNewContext } from 'node:vm';

// Runs media/preview.js against a tiny fake DOM: enough to see what a click does.
class FakeElement {
  constructor(
    private readonly tag: string,
    private readonly attrs: Record<string, string>,
    private readonly parent?: FakeElement,
  ) {}
  getAttribute(n: string) {
    return this.attrs[n] ?? null;
  }
  closest(selector: string): FakeElement | null {
    const want = selector.startsWith('button') ? 'button' : 'a';
    const attr = selector.match(/\[([\w-]+)\]/)?.[1] ?? '';
    // eslint-disable-next-line @typescript-eslint/no-this-alias
    for (let e: FakeElement | undefined = this; e; e = e.parent) {
      if (e.tag === want && attr in e.attrs) return e;
    }
    return null;
  }
}

function load() {
  const posted: unknown[] = [];
  const listeners: Record<string, ((e: unknown) => void)[]> = {};
  const on = (t: string, l: (e: unknown) => void) => (listeners[t] ??= []).push(l);
  runInNewContext(readFileSync(join(__dirname, '..', 'media', 'preview.js'), 'utf8'), {
    acquireVsCodeApi: () => ({ postMessage: (m: unknown) => posted.push(m), getState: () => undefined, setState: () => undefined }),
    document: { title: 't', addEventListener: on },
    window: { addEventListener: () => undefined, scrollTo: () => undefined, scrollY: 0 },
    Element: FakeElement,
    requestAnimationFrame: (f: () => void) => f(),
  });
  const click = (target: FakeElement) => {
    const e = { target, prevented: false, stopped: false, preventDefault() { this.prevented = true; }, stopPropagation() { this.stopped = true; } };
    for (const l of listeners.click ?? []) l(e);
    return e;
  };
  return { posted, click };
}

describe('media/preview.js', () => {
  it('a link click is posted and kept from VSCode own link handler', () => {
    const { posted, click } = load();
    const e = click(new FakeElement('span', {}, new FakeElement('a', { href: 'mailto:a@b.c' })));
    expect(posted).toEqual([{ type: 'link', href: 'mailto:a@b.c' }]);
    expect(e.prevented).toBe(true);
    expect(e.stopped).toBe(true);
  });

  it('a button click posts its action and stops there', () => {
    const { posted, click } = load();
    const e = click(new FakeElement('button', { 'data-action': 'openText' }));
    expect(posted).toEqual([{ type: 'openText' }]);
    expect(e.stopped).toBe(true);
  });

  it('a click elsewhere posts nothing', () => {
    const { posted, click } = load();
    const e = click(new FakeElement('p', {}));
    expect(posted).toEqual([]);
    expect(e.prevented).toBe(false);
  });
});
