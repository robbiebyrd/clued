import { statSync } from 'node:fs';
import { basename, isAbsolute, join, normalize, sep } from 'node:path';
import type { Doc } from '../model/types';

/**
 * The file of a document: <root>/<dir>/<path>. A path that would leave the
 * directory is reduced to its file name. An archived document that is not
 * there is looked up under <dir>/archive/.
 */
export function resolveFile(root: string, dir: string, doc: Doc, exists: (p: string) => boolean): string {
  const norm = normalize(doc.path);
  const rel = isAbsolute(norm) || norm.split(sep).includes('..') ? basename(norm) : norm;
  const direct = join(root, dir, rel);
  if (doc.status !== 'archived' || exists(direct)) return direct;
  const archived = join(root, dir, 'archive', basename(rel));
  return exists(archived) ? archived : direct;
}

export function isFile(p: string): boolean {
  try {
    return statSync(p).isFile();
  } catch {
    return false;
  }
}
