import MarkdownIt from 'markdown-it';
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
export function renderBody(markdown: string, title: string): string {
  const env = {};
  const tokens = md.parse(markdown, env);
  const [open, inline, close] = tokens;
  if (open?.type === 'heading_open' && open.tag === 'h1' && inline?.content.trim() === title.trim() && close) {
    tokens.splice(0, 3);
  }
  return md.renderer.render(tokens, md.options, env);
}

const part = (p: Part) =>
  p.link ? `<a class="part" href="${esc(linkHref(p.link))}">${esc(p.text)}</a>` : `<span class="part">${esc(p.text)}</span>`;

function shell(title: string, body: string, a: PageAssets): string {
  const csp = `default-src 'none'; style-src ${a.cspSource}; script-src 'nonce-${a.nonce}';`;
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
${body}
<script nonce="${esc(a.nonce)}" src="${esc(a.scriptUri)}"></script>
</body>
</html>`;
}

export function renderPage(h: Header, markdown: string, a: PageAssets): string {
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
  return shell(`${h.id} · ${h.title}`, `${header}\n<main class="markdown-body">\n${renderBody(markdown, h.title)}</main>`, a);
}

/** A page with only a message, for a document that could not be loaded. */
export function renderMessage(title: string, message: string, a: PageAssets, retry: boolean, openText = false): string {
  const buttons = [
    retry ? '<button type="button" data-action="retry">Retry</button>' : '',
    openText ? '<button type="button" data-action="openText">Open as Text</button>' : '',
  ].join(' ');
  return shell(title, `<section class="message">\n<h1>${esc(title)}</h1>\n<p>${esc(message)}</p>\n${buttons}\n</section>`, a);
}
