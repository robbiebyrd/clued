import { dirname, isAbsolute, join, relative, resolve } from 'node:path';
import type { Kind } from '../model/types';

/** What a click on a link in the preview does. */
export type LinkAction =
  | { type: 'preview'; kind: Kind; id: string }
  | { type: 'openFile'; path: string }
  | { type: 'external'; url: string }
  | { type: 'ignore' };

export interface LinkContext {
  /** The workspace folder; nothing outside it is opened. */
  root: string;
  /** The absolute path of the document being previewed. */
  docFile: string;
  /** The plan or story stored at an absolute path, if any. */
  docAt(path: string): { kind: Kind; id: string } | undefined;
}

const IGNORE: LinkAction = { type: 'ignore' };

function inside(root: string, path: string): boolean {
  const rel = relative(root, path);
  return rel !== '' && !rel.startsWith('..') && !isAbsolute(rel);
}

function decode(s: string): string | undefined {
  try {
    return decodeURIComponent(s);
  } catch {
    return undefined;
  }
}

function fileAction(abs: string, ctx: LinkContext): LinkAction {
  if (!inside(ctx.root, abs)) return IGNORE;
  if (abs.toLowerCase().endsWith('.md')) {
    const doc = ctx.docAt(abs);
    if (doc) return { type: 'preview', ...doc };
  }
  return { type: 'openFile', path: abs };
}

/** Decides what a clicked href does; anything unexpected is ignored. */
export function resolveLink(href: string, ctx: LinkContext): LinkAction {
  if (href === '' || href.startsWith('#')) return IGNORE;

  const doc = /^clued:doc\/(plan|story)\/([\w.-]+)$/.exec(href);
  if (doc) return { type: 'preview', kind: doc[1] as Kind, id: doc[2]! };

  if (href.startsWith('clued:file/')) {
    const rel = decode(href.slice('clued:file/'.length));
    return rel === undefined ? IGNORE : fileAction(join(ctx.root, rel), ctx);
  }

  if (/^https?:\/\//i.test(href)) return { type: 'external', url: href };
  if (/^[a-z][a-z0-9+.-]*:/i.test(href)) return IGNORE;

  const path = decode(href.replace(/[?#].*$/, ''));
  if (!path) return IGNORE;
  const abs = path.startsWith('/') ? join(ctx.root, path) : resolve(dirname(ctx.docFile), path);
  return fileAction(abs, ctx);
}
