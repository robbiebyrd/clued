import { isAbsolute, relative, sep } from 'node:path';
import type { Config } from '../model/types';
import { docsDir } from './files';

/** A folder to watch and the glob, relative to it, of the files that matter. */
export interface WatchTarget {
  base: string;
  pattern: string;
}

const MARKDOWN = '**/*.md';
/** What a glob reads as more than a name. */
const GLOB_CHARS = /[*?[\]{}]/;

/**
 * What the sections watch: the Markdown files of both kinds' directories and
 * the config files of the workspace folder.
 *
 * VSCode matches a pattern against paths relative to its base, so a
 * directory never goes into a pattern as `mind-palace config` prints it (an
 * absolute path would match nothing). One inside the workspace folder
 * becomes a pattern of the folder, which VSCode watches already; one outside
 * it, or one whose name a glob would misread, is its own base.
 */
export function watchTargets(root: string, config: Config): WatchTarget[] {
  const docs = (dir: string): WatchTarget => {
    const abs = docsDir(root, dir);
    const rel = relative(root, abs);
    if (rel === '') return { base: root, pattern: MARKDOWN };
    const outside = rel === '..' || rel.startsWith(`..${sep}`) || isAbsolute(rel);
    if (outside || GLOB_CHARS.test(rel)) return { base: abs, pattern: MARKDOWN };
    return { base: root, pattern: `${rel.split(sep).join('/')}/${MARKDOWN}` };
  };
  return [docs(config.plan.dir), docs(config.story.dir), { base: root, pattern: 'mind-palace.config.{yaml,json}' }];
}
