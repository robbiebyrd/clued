import { basename, dirname, isAbsolute, join, relative, resolve } from 'node:path';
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
  /** Resolves symlinks; when given, the resolved path must stay inside the resolved root too. */
  realpath?: (path: string) => string;
}

/** Where an image in the preview loads from. */
export type ImageSource = { type: 'url'; url: string } | { type: 'file'; path: string } | { type: 'ignore' };

const IGNORE: LinkAction = { type: 'ignore' };

function inside(root: string, path: string): boolean {
  const rel = relative(root, path);
  return rel !== '' && !rel.startsWith('..') && !isAbsolute(rel);
}

/** The path resolved by ctx.realpath; a missing file resolves through its nearest existing parent. */
function real(ctx: LinkContext, path: string): string {
  const rp = ctx.realpath;
  if (!rp) return path;
  try {
    return rp(path);
  } catch {
    const parent = dirname(path);
    return parent === path ? path : join(real(ctx, parent), basename(path));
  }
}

/** Inside the root by its path and, through symlinks, by where it really is. */
function within(ctx: LinkContext, path: string): boolean {
  return inside(ctx.root, path) && (!ctx.realpath || inside(real(ctx, ctx.root), real(ctx, path)));
}

function decode(s: string): string | undefined {
  try {
    return decodeURIComponent(s);
  } catch {
    return undefined;
  }
}

function fileAction(abs: string, ctx: LinkContext): LinkAction {
  if (!within(ctx, abs)) return IGNORE;
  if (abs.toLowerCase().endsWith('.md')) {
    const doc = ctx.docAt(abs);
    if (doc) return { type: 'preview', ...doc };
  }
  return { type: 'openFile', path: abs };
}

/** Decides what a clicked href does; anything unexpected is ignored. */
export function resolveLink(href: string, ctx: LinkContext): LinkAction {
  if (href === '' || href.startsWith('#')) return IGNORE;

  const doc = /^clued:doc\/(plan|story)\/([A-Za-z0-9][\w.-]*)$/.exec(href);
  if (doc) return { type: 'preview', kind: doc[1] as Kind, id: doc[2]! };

  if (href.startsWith('clued:file/')) {
    const rel = decode(href.slice('clued:file/'.length));
    return rel === undefined ? IGNORE : fileAction(join(ctx.root, rel), ctx);
  }

  if (/^https?:\/\//i.test(href)) return { type: 'external', url: href };
  if (/^[a-z][a-z0-9+.-]*:/i.test(href)) return IGNORE;

  const abs = localPath(href, ctx);
  return abs === undefined ? IGNORE : fileAction(abs, ctx);
}

/** A relative or rooted reference as an absolute path, without its query and fragment. */
function localPath(ref: string, ctx: LinkContext): string | undefined {
  const path = decode(ref.replace(/[?#].*$/, ''));
  if (!path) return undefined;
  return path.startsWith('/') ? join(ctx.root, path) : resolve(dirname(ctx.docFile), path);
}

/** Decides where an image's src loads from: https and data:image as they are, workspace files, nothing else. */
export function resolveImage(src: string, ctx: LinkContext): ImageSource {
  if (/^https:\/\//i.test(src) || /^data:image\//i.test(src)) return { type: 'url', url: src };
  if (src === '' || src.startsWith('#') || /^[a-z][a-z0-9+.-]*:/i.test(src)) return { type: 'ignore' };
  const abs = localPath(src, ctx);
  return abs !== undefined && within(ctx, abs) ? { type: 'file', path: abs } : { type: 'ignore' };
}
