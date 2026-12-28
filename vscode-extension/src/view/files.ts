import { statSync } from 'node:fs';
import { basename, isAbsolute, join, normalize, resolve, sep } from 'node:path';
import type { Doc } from '../model/types';

/**
 * The directory of a kind: `dir` of `mind-palace config`, an absolute path
 * since v1.2.48 and one relative to the workspace folder before.
 */
export function docsDir(root: string, dir: string): string {
  return resolve(root, dir);
}

/**
 * The file of a document: <dir>/<path>, with <dir> read by docsDir. A path
 * that would leave the directory is reduced to its file name. An archived
 * document that is not there is looked up under <dir>/archive/.
 */
export function resolveFile(root: string, dir: string, doc: Doc, exists: (p: string) => boolean): string {
  const norm = normalize(doc.path);
  const rel = isAbsolute(norm) || norm.split(sep).includes('..') ? basename(norm) : norm;
  const base = docsDir(root, dir);
  const direct = join(base, rel);
  if (doc.status !== 'archived' || exists(direct)) return direct;
  const archived = join(base, 'archive', basename(rel));
  return exists(archived) ? archived : direct;
}

export function isFile(p: string): boolean {
  try {
    return statSync(p).isFile();
  } catch {
    return false;
  }
}
