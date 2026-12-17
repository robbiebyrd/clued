import type { Direction, Doc, KindConfig, SortField, Vocab } from './types';

type VocabField = 'type' | 'status' | 'priority' | 'effort';

const VOCAB: Record<VocabField, (cfg: KindConfig) => Vocab[]> = {
  type: (c) => c.types,
  status: (c) => c.statuses,
  priority: (c) => c.priorities,
  effort: (c) => c.efforts,
};

export const isVocabField = (f: string): f is VocabField => f in VOCAB;

export function vocabOf(field: VocabField, cfg: KindConfig): Vocab[] {
  return VOCAB[field](cfg);
}

/**
 * Compares two non-empty values of a vocabulary field: configured order first,
 * then values the configuration does not know, alphabetically.
 */
export function compareVocab(a: string, b: string, vocab: Vocab[]): number {
  const ia = vocab.findIndex((v) => v.name === a);
  const ib = vocab.findIndex((v) => v.name === b);
  if (ia >= 0 && ib >= 0) return ia - ib;
  if (ia >= 0) return -1;
  if (ib >= 0) return 1;
  return a < b ? -1 : a > b ? 1 : 0;
}

const cmpStr = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

function isEmpty(d: Doc, field: SortField): boolean {
  if (field === 'order') return false;
  if (field === 'tags') return d.tags.length === 0;
  return d[field] === '';
}

/** Ascending comparison of two documents whose `field` is not empty. */
function compareField(a: Doc, b: Doc, field: SortField, cfg: KindConfig): number {
  if (isVocabField(field)) return compareVocab(a[field], b[field], vocabOf(field, cfg));
  switch (field) {
    case 'order':
      return a.order - b.order;
    case 'tags':
      return cmpStr(a.tags[0] ?? '', b.tags[0] ?? '') || cmpStr(a.tags.join(','), b.tags.join(','));
    default:
      return cmpStr(a[field], b[field]);
  }
}

/**
 * Sorts documents by one field. The direction applies to non-empty values only:
 * empty values always come last, and ties always break by id ascending.
 */
export function sortDocs(docs: Doc[], field: SortField, direction: Direction, cfg: KindConfig): Doc[] {
  const sign = direction === 'desc' ? -1 : 1;
  return [...docs].sort((a, b) => {
    const ea = isEmpty(a, field);
    const eb = isEmpty(b, field);
    if (ea !== eb) return ea ? 1 : -1;
    const c = ea ? 0 : sign * compareField(a, b, field, cfg);
    return c || cmpStr(a.id, b.id);
  });
}
