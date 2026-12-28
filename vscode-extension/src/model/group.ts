import { ARCHIVED_STATUS, shownDocs } from './hidden';
import { compareVocab, sortDocs, vocabOf } from './sort';
import type { Doc, KindConfig, ViewState } from './types';

export interface Group {
  key: string;
  label: string;
  docs: Doc[];
}

export const ALL = '__all';
export const UNPLANNED = '__unplanned';
export const NONE = '__none';
export const ARCHIVED = '__archived';

/** The status whose group carries Archive All. */
export const COMPLETE_STATUS = 'complete';

/** Whether the group is the Complete group of a view grouped by status: the one Archive All works on. */
export function isCompleteGroup(group: Group, state: ViewState): boolean {
  return state.group === 'status' && group.key === COMPLETE_STATUS;
}

/** The plan ids a document is grouped under; one empty key for none. */
const planKeys = (d: Doc): string[] => (d.plans.length ? [...new Set(d.plans)] : [UNPLANNED]);

/**
 * Splits documents into the view's groups, each sorted by the view's sort.
 * The documents of a hidden status or type are in no group. Archived documents
 * never join a normal group; unless hidden they form one last group, "Archived".
 */
export function buildGroups(
  docs: Doc[],
  state: ViewState,
  cfg: KindConfig,
  planTitles: Map<string, string>,
): Group[] {
  const shown = shownDocs(docs, state);
  const live = shown.filter((d) => d.status !== ARCHIVED_STATUS);
  const archived = shown.filter((d) => d.status === ARCHIVED_STATUS);
  const sort = (ds: Doc[]) => sortDocs(ds, state.sort, state.direction, cfg);

  const groups: Group[] = [];
  const field = state.group;

  if (field === 'none') {
    if (live.length) groups.push({ key: ALL, label: '', docs: sort(live) });
  } else {
    const buckets = new Map<string, Doc[]>();
    for (const d of live) {
      const ks = field === 'plan' ? planKeys(d) : [d[field] === '' ? NONE : d[field]];
      for (const k of ks) {
        const b = buckets.get(k);
        if (b) b.push(d);
        else buckets.set(k, [d]);
      }
    }
    const special = (k: string) => (k === UNPLANNED || k === NONE ? 1 : 0);
    const vocab = field === 'plan' ? [] : vocabOf(field, cfg);
    const keys = [...buckets.keys()].sort(
      (a, b) => special(a) - special(b) || (field === 'plan' ? (a < b ? -1 : a > b ? 1 : 0) : compareVocab(a, b, vocab)),
    );
    for (const key of keys) {
      groups.push({ key, label: groupLabel(key, field, vocab, planTitles), docs: sort(buckets.get(key) ?? []) });
    }
  }

  if (archived.length) {
    groups.push({ key: ARCHIVED, label: 'Archived', docs: sort(archived) });
  }
  return groups;
}

function groupLabel(
  key: string,
  field: Exclude<ViewState['group'], 'none'>,
  vocab: { name: string; label: string }[],
  planTitles: Map<string, string>,
): string {
  if (key === UNPLANNED) return 'Unplanned';
  if (key === NONE) return `No ${field}`;
  if (field === 'plan') {
    const title = planTitles.get(key);
    return title ? `${key} · ${title}` : key;
  }
  return vocab.find((v) => v.name === key)?.label ?? key;
}
