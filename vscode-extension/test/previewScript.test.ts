import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { runInNewContext } from 'node:vm';

// Runs media/preview.js against a tiny fake DOM: enough to see what a click does.
class FakeElement {
  checked = false;
  disabled = false;
  indeterminate = false;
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
  const winListeners: Record<string, ((e: unknown) => void)[]> = {};
  const root = { innerHTML: '<p>old</p>' };
  const boxes: FakeElement[] = [];
  const document = {
    title: 't',
    addEventListener: on,
    getElementById: (id: string) => (id === 'root' ? root : null),
    querySelector: (sel: string) => boxes.find((b) => sel === `input[data-checkbox="${b.getAttribute('data-checkbox')}"]`) ?? null,
    querySelectorAll: (sel: string) => (sel === 'input.task.na' ? boxes.filter((b) => b.getAttribute('class') === 'task na') : []),
  };
  const scrolls: number[][] = [];
  const window = {
    origin: 'vscode-webview://page',
    addEventListener: (t: string, l: (e: unknown) => void) => (winListeners[t] ??= []).push(l),
    scrollTo: (x: number, y: number) => scrolls.push([x, y]),
    scrollY: 0,
  };
  const receive = (data: unknown, origin = window.origin) => (winListeners.message ?? []).forEach((l) => l({ data, origin }));
  runInNewContext(readFileSync(join(__dirname, '..', 'media', 'preview.js'), 'utf8'), {
    acquireVsCodeApi: () => ({ postMessage: (m: unknown) => posted.push(m), getState: () => undefined, setState: () => undefined }),
    document,
    window,
    Element: FakeElement,
    requestAnimationFrame: (f: () => void) => f(),
  });
  const click = (target: FakeElement) => {
    const e = { target, prevented: false, stopped: false, preventDefault() { this.prevented = true; }, stopPropagation() { this.stopped = true; } };
    for (const l of listeners.click ?? []) l(e);
    return e;
  };
  const change = (target: FakeElement) => {
    for (const l of listeners.change ?? []) l({ target });
  };
  return { posted, click, change, receive, root, document, scrolls, boxes };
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

  it('a render message replaces the page in place and starts a new document at the top', () => {
    const { receive, root, document, scrolls } = load();
    receive({ type: 'render', title: 'a · A', body: '<h1>A</h1>' });
    expect(root.innerHTML).toBe('<h1>A</h1>');
    expect(document.title).toBe('a · A');
    expect(scrolls).toEqual([[0, 0]]);
    receive({ type: 'render', title: 'a · A', body: '<h1>A2</h1>' });
    expect(root.innerHTML).toBe('<h1>A2</h1>');
    expect(scrolls).toHaveLength(1);
    receive({ type: 'other', body: 'x' });
    expect(root.innerHTML).toBe('<h1>A2</h1>');
  });

  it('a message from another origin is not the extension and changes nothing', () => {
    const { receive, root, document, boxes } = load();
    const box = new FakeElement('input', { 'data-checkbox': '2' });
    box.disabled = true;
    boxes.push(box);
    receive({ type: 'render', title: 'evil', body: '<img src=x onerror=alert(1)>' }, 'https://example.com');
    receive({ type: 'checkboxSaved', index: 2, checked: true }, 'null');
    expect(root.innerHTML).toBe('<p>old</p>');
    expect(document.title).toBe('t');
    expect(box.disabled).toBe(true);
  });

  it('a checkbox change posts checkbox and disables the box', () => {
    const { posted, change } = load();
    const box = new FakeElement('input', { 'data-checkbox': '3', 'data-text': 'Step 1' });
    box.checked = true;
    change(box);
    expect(posted).toEqual([{ type: 'checkbox', index: 3, checked: true, text: 'Step 1' }]);
    expect(box.disabled).toBe(true);
    change(new FakeElement('input', {}));
    expect(posted).toHaveLength(1);
  });

  it('checkboxFailed puts the box back and enables it', () => {
    const { change, receive, boxes } = load();
    const box = new FakeElement('input', { 'data-checkbox': '2', 'data-text': 'B' });
    boxes.push(box);
    box.checked = true;
    change(box);
    receive({ type: 'checkboxFailed', index: 2, checked: false });
    expect(box.checked).toBe(false);
    expect(box.disabled).toBe(false);
    receive({ type: 'checkboxFailed', index: 9, checked: true });
  });

  it('checkboxSaved sets the box and enables it', () => {
    const { change, receive, boxes } = load();
    const box = new FakeElement('input', { 'data-checkbox': '1', 'data-text': 'A' });
    boxes.push(box);
    box.checked = true;
    change(box);
    receive({ type: 'checkboxSaved', index: 1, checked: true });
    expect(box.checked).toBe(true);
    expect(box.disabled).toBe(false);
  });

  it('[~] boxes are indeterminate after a render', () => {
    const { receive, boxes } = load();
    const na = new FakeElement('input', { 'data-checkbox': '1', class: 'task na' });
    const open = new FakeElement('input', { 'data-checkbox': '2', class: 'task' });
    boxes.push(na, open);
    receive({ type: 'render', title: 'a · A', body: '<ul></ul>' });
    expect(na.indeterminate).toBe(true);
    expect(open.indeterminate).toBe(false);
  });
});
