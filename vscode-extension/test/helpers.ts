import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { parseConfig, parseEnvelope } from '../src/model/parse';
import type { Config, Doc } from '../src/model/types';

export const config: Config = parseConfig(
  parseEnvelope(readFileSync(join(__dirname, 'fixtures', 'config.json'), 'utf8')),
);

let n = 0;
/** A story with every field set to a neutral value, overridden by `over`. */
export function doc(over: Partial<Doc> = {}): Doc {
  n += 1;
  return {
    kind: 'story',
    id: `0${String(n).padStart(3, '0')}-aaa`,
    title: `Doc ${n}`,
    path: `doc-${n}.md`,
    type: 'feat',
    status: 'ready',
    priority: '3',
    effort: 'M',
    created: '2026-12-01T00:00:00.000Z',
    updated: '2026-12-01T00:00:00.000Z',
    tags: [],
    milestone: '',
    due_date: '',
    order: 0,
    plans: [],
    sessions: [],
    ...over,
  };
}

export const ids = (docs: Doc[]) => docs.map((d) => d.id);
