import MarkdownIt from 'markdown-it';
import { scanCheckboxes, type CheckboxLine } from './checkboxes';
import type { Header, Link, Part } from './header';

/** What the page loads, as webview URIs, and the nonce its one script carries. */
export interface PageAssets {
  cspSource: string;
  styleUri: string;
  scriptUri: string;
  nonce: string;
}

// html: false keeps a document's raw HTML as text; markdown-it's own link
// check already drops javascript:, vbscript:, file: and data: links.
const md = new MarkdownIt({ html: false, linkify: true });

const esc = (s: string) => md.utils.escapeHtml(s);

/** How the body's images load: the src to use, or undefined to show the alt text instead. */
export interface RenderOptions {
  image?: (src: string) => string | undefined;
  /** The body is still being fetched: show a loading line in its place. */
  loading?: boolean;
  /** Task items can be clicked: true only for a body mind-palace just returned. */
  checkboxes?: boolean;
}

type Env = {
  image?: RenderOptions['image'];
  checkboxes?: boolean;
  boxes?: CheckboxLine[];
  /** The Markdown as given: markdown-it's own copy has its line breaks normalized. */
  source?: string;
};

// Task items: a list item that starts on a line the scan numbered loses its
// "[ ] " and gets a checkbox token carrying that number, so a click names the
// checkbox mind-palace set-checkbox knows. A line the scan numbered that
// markdown-it does not read as a list item (an indented code block, say) gets
// no box, and the others keep their numbers.
const marker = /^\[[ xX~]\][\t\f\r ]+/;

/**
 * The scan's boxes by the line markdown-it gives them. markdown-it also
 * breaks lines at a lone \r, which the scan (like mind-palace) does not, so
 * every such \r above a box moves it down a line.
 */
function byMarkdownItLine(markdown: string, boxes: CheckboxLine[]): Map<number, CheckboxLine> {
  const shift: number[] = [];
  let n = 0;
  markdown.split('\n').forEach((l, i) => {
    shift[i] = n;
    n += (l.match(/\r(?!$)/g) ?? []).length;
  });
  return new Map(boxes.map((b) => [b.line + (shift[b.line] ?? 0), b]));
}

md.core.ruler.push('checkboxes', (state) => {
  const env = state.env as Env;
  if (!env.boxes?.length) return;
  const byLine = byMarkdownItLine(env.source ?? '', env.boxes);
  const tokens = state.tokens;
  for (let i = 0; i < tokens.length; i++) {
    const open = tokens[i]!;
    if (open.type !== 'list_item_open' || open.markup === '.' || open.markup === ')' || !open.map) continue;
    const box = byLine.get(open.map[0]);
    if (!box) continue;
    const inline = tokens.slice(i + 1).find((t) => t.type === 'inline' || t.type === 'list_item_close');
    const first = inline?.type === 'inline' ? inline.children?.[0] : undefined;
    if (!inline || inline.map?.[0] !== open.map[0] || first?.type !== 'text' || !marker.test(first.content)) continue;
    first.content = first.content.replace(marker, '');
    const token = new state.Token('checkbox', 'input', 0);
    token.meta = { box };
    inline.children!.unshift(token);
    open.attrJoin('class', 'task-item');
  }
});

md.renderer.rules.checkbox = (tokens, idx, _options, env) => {
  const box = (tokens[idx]!.meta as { box: CheckboxLine }).box;
  const na = box.state === 'not_applicable';
  const enabled = (env as Env).checkboxes === true && !na;
  return `<input type="checkbox" class="task${na ? ' na' : ''}" data-checkbox="${box.index}" data-text="${esc(box.text)}"${box.state === 'done' ? ' checked' : ''}${enabled ? '' : ' disabled'}> `;
};

const defaultImage = md.renderer.rules.image!;
md.renderer.rules.image = (tokens, idx, options, env, self) => {
  const token = tokens[idx]!;
  const src = (env as RenderOptions).image?.(String(token.attrGet('src') ?? ''));
  if (src === undefined) return esc(self.renderInlineAsText(token.children ?? [], options, env));
  token.attrSet('src', src);
  return defaultImage(tokens, idx, options, env, self);
};

// markdown-it aligns table cells with a style attribute, which the CSP blocks;
// a class does the same through preview.css.
for (const rule of ['th_open', 'td_open']) {
  md.renderer.rules[rule] = (tokens, idx, options, _env, self) => {
    const token = tokens[idx]!;
    const align = /text-align:(left|right|center)/.exec(String(token.attrGet('style') ?? ''));
    if (align) {
      token.attrs = (token.attrs ?? []).filter(([name]) => name !== 'style');
      token.attrJoin('class', `align-${align[1]}`);
    }
    return self.renderToken(tokens, idx, options);
  };
}

/** The href a header link carries; the extension decides what a click does. */
export function linkHref(l: Link): string {
  switch (l.type) {
    case 'doc':
      return `clued:doc/${l.kind}/${encodeURIComponent(l.id)}`;
    case 'file':
      return `clued:file/${l.path.split('/').map(encodeURIComponent).join('/')}`;
    case 'url':
      return l.url;
  }
}

/** The Markdown body as HTML, without its first heading when that heading is the title. */
export function renderBody(markdown: string, title: string, opts: RenderOptions = {}): string {
  const env: Env = { image: opts.image, checkboxes: opts.checkboxes, boxes: scanCheckboxes(markdown), source: markdown };
  const tokens = md.parse(markdown, env);
  const [open, inline, close] = tokens;
  if (open?.type === 'heading_open' && open.tag === 'h1' && inline?.content.trim() === title.trim() && close) {
    tokens.splice(0, 3);
  }
  return md.renderer.render(tokens, md.options, env);
}

const part = (p: Part) =>
  p.link ? `<a class="part" href="${esc(linkHref(p.link))}">${esc(p.text)}</a>` : `<span class="part">${esc(p.text)}</span>`;

/** A whole page around a body; in-place renders later replace what is inside #root. */
export function shell(title: string, body: string, a: PageAssets): string {
  const csp = `default-src 'none'; style-src ${a.cspSource}; img-src ${a.cspSource} https: data:; script-src 'nonce-${a.nonce}';`;
  return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="${esc(csp)}">
<meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="stylesheet" href="${esc(a.styleUri)}">
<title>${esc(title)}</title>
</head>
<body>
<div id="root">
${body}
</div>
<script nonce="${esc(a.nonce)}" src="${esc(a.scriptUri)}"></script>
</body>
</html>`;
}

/** The page's title: what the tab and the page's own <title> show. */
export const pageTitle = (h: Header) => `${h.id} · ${h.title}`;

/** The inside of a document's page: the header and the rendered body. */
export function pageBody(h: Header, markdown: string, opts: RenderOptions = {}): string {
  const rows = h.rows
    .map((r) => {
      const list = r.parts.some((p) => p.link) ? ' class="list"' : '';
      return `<dt>${esc(r.label)}</dt><dd${list}>${r.parts.map(part).join('')}</dd>`;
    })
    .join('\n');
  const chips = h.chips.map((c) => `<span class="chip">${esc(c)}</span>`).join('');
  const header = `<header class="doc-header">
<div class="toolbar"><span class="doc-id">${esc(h.id)}</span><button type="button" data-action="openText">Open as Text</button></div>
<h1 class="doc-title">${esc(h.title)}</h1>
${h.purpose ? `<p class="purpose">${esc(h.purpose)}</p>` : ''}
<div class="badges"><span class="status" data-color="${esc(h.status.color)}">${esc(h.status.label)}</span>${chips}</div>
${rows ? `<dl class="fields">\n${rows}\n</dl>` : ''}
</header>`;
  const body = opts.loading ? '<p class="loading">Loading…</p>\n' : renderBody(markdown, h.title, opts);
  return `${header}\n<main class="markdown-body">\n${body}</main>`;
}

export function renderPage(h: Header, markdown: string, a: PageAssets, opts: RenderOptions = {}): string {
  return shell(pageTitle(h), pageBody(h, markdown, opts), a);
}

/** The inside of a page with only a message, for a document that could not be loaded. */
export function messageBody(title: string, message: string, retry: boolean, openText = false): string {
  const buttons = [
    retry ? '<button type="button" data-action="retry">Retry</button>' : '',
    openText ? '<button type="button" data-action="openText">Open as Text</button>' : '',
  ].join(' ');
  return `<section class="message">\n<h1>${esc(title)}</h1>\n${message ? `<p>${esc(message)}</p>\n` : ''}${buttons}\n</section>`;
}

export function renderMessage(title: string, message: string, a: PageAssets, retry: boolean, openText = false): string {
  return shell(title, messageBody(title, message, retry, openText), a);
}
