import { describe, expect, it } from 'vitest';
import type { Header } from '../src/preview/header';
import { linkHref, renderBody, renderMessage, renderPage, type PageAssets } from '../src/preview/page';

const assets: PageAssets = {
  cspSource: 'vscode-webview://abc',
  styleUri: 'vscode-webview://abc/media/preview.css',
  scriptUri: 'vscode-webview://abc/media/preview.js',
  nonce: 'N0nce123',
};

const header = (over: Partial<Header> = {}): Header => ({
  id: '0130-9ob',
  title: 'Typed data model',
  purpose: 'Templates need values.',
  status: { name: 'complete', label: 'Complete', icon: 'pass-filled', color: 'charts.green' },
  chips: ['P3 Medium', 'Effort S', 'Feature'],
  rows: [
    { label: 'Plans', parts: [{ text: '0014-tqk · Impl', link: { type: 'doc', kind: 'plan', id: '0014-tqk' } }] },
    { label: 'Files', parts: [{ text: 'a b.go', link: { type: 'file', path: 'mind-palace/a b.go' } }] },
    { label: 'Web', parts: [{ text: 'pr', link: { type: 'url', url: 'https://github.com/x?a=1&b=2' } }] },
    { label: 'Tags', parts: [{ text: 'context' }, { text: 'templates' }] },
  ],
  ...over,
});

const scripts = (html: string) => html.match(/<script\b/g) ?? [];

describe('renderBody', () => {
  it('raw HTML in the body is shown as text', () => {
    const html = renderBody('Hi <script>alert(1)</script> <img src=x onerror=alert(1)>', 'T');
    expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt;');
    expect(html).not.toMatch(/<script|<img/);
  });

  it('the first H1 is dropped when it is the title', () => {
    expect(renderBody('# Typed data model\n\nBody text.', 'Typed data model')).not.toContain('<h1');
    expect(renderBody('# Something else\n\nBody.', 'Typed data model')).toContain('<h1>Something else</h1>');
    expect(renderBody('Intro\n\n# Typed data model', 'Typed data model')).toContain('<h1>Typed data model</h1>');
  });

  it('images load through the mapper, and unmapped ones show their alt text', () => {
    const image = (src: string) => (src === 'img.png' ? 'vscode-webview://abc/repo/img.png' : undefined);
    const html = renderBody('![a diagram](img.png) and ![gone](../x.png)', 'T', { image });
    expect(html).toContain('<img src="vscode-webview://abc/repo/img.png" alt="a diagram">');
    expect(html).toContain('gone');
    expect(html.match(/<img/g)).toHaveLength(1);
    expect(renderBody('![a](img.png)', 'T')).not.toContain('<img');
  });

  it('table alignment becomes a class, not a style the CSP would block', () => {
    const html = renderBody('| a | b | c |\n|--:|:-:|:--|\n| 1 | 2 | 3 |', 'T');
    expect(html).toContain('<th class="align-right">a</th>');
    expect(html).toContain('<td class="align-center">2</td>');
    expect(html).toContain('<td class="align-left">3</td>');
    expect(html).not.toContain('style=');
  });

  it('linkify turns bare URLs into links', () => {
    expect(renderBody('See https://example.com/x now.', 'T')).toContain('<a href="https://example.com/x">');
  });
});

describe('linkHref', () => {
  it('header links use clued:doc/ and clued:file/ hrefs and urls as they are', () => {
    expect(linkHref({ type: 'doc', kind: 'story', id: '0130-9ob' })).toBe('clued:doc/story/0130-9ob');
    expect(linkHref({ type: 'file', path: 'mind-palace/a b.go' })).toBe('clued:file/mind-palace/a%20b.go');
    expect(linkHref({ type: 'url', url: 'https://github.com/x' })).toBe('https://github.com/x');
  });
});

describe('renderPage', () => {
  it('header values and titles are escaped', () => {
    const html = renderPage(header({ title: 'A <b>bold</b> "q"', chips: ['<i>x</i>'] }), '', assets);
    expect(html).toContain('A &lt;b&gt;bold&lt;/b&gt; &quot;q&quot;');
    expect(html).toContain('&lt;i&gt;x&lt;/i&gt;');
    expect(html).not.toContain('<b>bold</b>');
  });

  it('shows the id, purpose, status, chips and rows', () => {
    const html = renderPage(header(), '# Typed data model\n\nBody text.', assets);
    for (const s of ['0130-9ob', 'Templates need values.', 'Complete', 'data-color="charts.green"', 'P3 Medium', 'Effort S', 'Feature', '<dt>Plans</dt>', '<dt>Tags</dt>', 'Body text.']) {
      expect(html).toContain(s);
    }
  });

  it('header links carry their hrefs', () => {
    const html = renderPage(header(), '', assets);
    expect(html).toContain('href="clued:doc/plan/0014-tqk"');
    expect(html).toContain('href="clued:file/mind-palace/a%20b.go"');
    expect(html).toContain('href="https://github.com/x?a=1&amp;b=2"');
  });

  it('the CSP allows only the webview source and the nonce', () => {
    const html = renderPage(header(), '', assets);
    const csp = /<meta http-equiv="Content-Security-Policy" content="([^"]*)">/.exec(html)?.[1] ?? '';
    expect(csp.startsWith("default-src 'none'")).toBe(true);
    expect(csp).toContain("script-src 'nonce-N0nce123'");
    expect(csp).toContain('style-src vscode-webview://abc');
    expect(csp).toContain('img-src vscode-webview://abc https: data:');
    expect(csp).not.toContain('unsafe');
    expect(scripts(html)).toHaveLength(1);
    expect(html).toContain('<script nonce="N0nce123" src="vscode-webview://abc/media/preview.js"></script>');
    expect(html).toContain('href="vscode-webview://abc/media/preview.css"');
  });

  it('a page still loading shows the header and a loading line instead of the body', () => {
    const html = renderPage(header(), '# Typed data model\n\nBody text.', assets, { loading: true });
    expect(html).toContain('Typed data model');
    expect(html).toContain('<p class="loading">Loading…</p>');
    expect(html).not.toContain('Body text.');
  });

  it('the page body sits in #root, which in-place renders replace', () => {
    expect(renderPage(header(), 'Body text.', assets)).toMatch(/<div id="root">[\s\S]*Body text\.[\s\S]*<\/div>\n<script/);
  });

  it('the page has an Open as Text button', () => {
    expect(renderPage(header(), '', assets)).toMatch(/<button[^>]*data-action="openText"[^>]*>Open as Text<\/button>/);
  });
});

describe('renderMessage', () => {
  it('renderMessage shows Retry only when asked', () => {
    const withRetry = renderMessage('Could not load 0130-9ob', 'boom <x>', assets, true);
    expect(renderPage(header(), '![a](b.png)', assets, { image: () => 'vscode-webview://abc/b.png' })).toContain('<img src="vscode-webview://abc/b.png"');
    expect(withRetry).toContain('Could not load 0130-9ob');
    expect(withRetry).toContain('boom &lt;x&gt;');
    expect(withRetry).toMatch(/data-action="retry"/);
    expect(renderMessage('Gone', 'missing', assets, false)).not.toMatch(/data-action="retry"/);
    expect(scripts(withRetry)).toHaveLength(1);
  });

  it('renderMessage shows Open as Text only when asked', () => {
    expect(renderMessage('Could not load x', 'boom', assets, true, true)).toMatch(/<button[^>]*data-action="openText"[^>]*>Open as Text<\/button>/);
    expect(renderMessage('Could not load x', 'boom', assets, true, false)).not.toMatch(/data-action="openText"/);
  });
});

describe('checkboxes', () => {
  const boxes = (html: string) => html.match(/<input[^>]*>/g) ?? [];

  it('task items render as checkboxes with their index and text', () => {
    const html = renderBody('- [ ] **Step 1: A**\n- [x] Done', 'T', { checkboxes: true });
    const [a, b] = boxes(html);
    expect(a).toBe('<input type="checkbox" class="task" data-checkbox="1" data-text="**Step 1: A**">');
    expect(b).toBe('<input type="checkbox" class="task" data-checkbox="2" data-text="Done" checked>');
    expect(html).toContain('<li class="task-item"><input type="checkbox" class="task" data-checkbox="1" data-text="**Step 1: A**"> <strong>Step 1: A</strong></li>');
    expect(html).not.toContain('[ ]');
    expect(html).not.toContain('[x]');
  });

  it('checkboxes are disabled unless enabled', () => {
    for (const html of [renderBody('- [ ] a', 'T'), renderBody('- [ ] a', 'T', { checkboxes: false })]) {
      expect(boxes(html)).toEqual(['<input type="checkbox" class="task" data-checkbox="1" data-text="a" disabled>']);
    }
  });

  it('[~] is disabled and marked na', () => {
    expect(boxes(renderBody('- [~] skipped', 'T', { checkboxes: true }))).toEqual([
      '<input type="checkbox" class="task na" data-checkbox="1" data-text="skipped" disabled>',
    ]);
  });

  it('a fenced [ ] and an ordered 1. [ ] stay text', () => {
    const html = renderBody('```\n- [ ] fenced\n```\n\n1. [ ] ordered\n\n- [ ] real', 'T', { checkboxes: true });
    expect(boxes(html)).toEqual(['<input type="checkbox" class="task" data-checkbox="1" data-text="real">']);
    expect(html).toContain('- [ ] fenced');
    expect(html).toContain('[ ] ordered');
  });

  it('text with quotes and <tags> is escaped in data-text', () => {
    const [box] = boxes(renderBody('- [ ] say "hi" & <b>x</b>', 'T', { checkboxes: true }));
    expect(box).toBe('<input type="checkbox" class="task" data-checkbox="1" data-text="say &quot;hi&quot; &amp; &lt;b&gt;x&lt;/b&gt;">');
  });

  it('a dropped title H1 does not shift the indexes', () => {
    const html = renderBody('# T\n\n- [ ] one\n- [ ] two\n\n## More\n\n- [x] three', 'T', { checkboxes: true });
    expect(html).not.toContain('<h1');
    expect(boxes(html).map((b) => /data-checkbox="(\d+)"/.exec(b)![1])).toEqual(['1', '2', '3']);
  });

  it('a lone carriage return, a line break to markdown-it only, does not shift a box to another item', () => {
    const html = renderBody('para\rmore\n- [ ] one\n- [ ] two\n', 'T', { checkboxes: true });
    expect(boxes(html)).toEqual([
      '<input type="checkbox" class="task" data-checkbox="1" data-text="one">',
      '<input type="checkbox" class="task" data-checkbox="2" data-text="two">',
    ]);
    expect(html).toContain('data-text="one"> one</li>');
  });

  it('a checkbox the renderer cannot place does not shift the others', () => {
    // An indented code block holds a line the scan counts: the next box is still number 2.
    const html = renderBody('Text\n\n    - [ ] code\n\n- [ ] real', 'T', { checkboxes: true });
    expect(boxes(html)).toEqual(['<input type="checkbox" class="task" data-checkbox="2" data-text="real">']);
  });
});
