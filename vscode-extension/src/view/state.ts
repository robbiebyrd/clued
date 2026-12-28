import { defaultHiddenStatuses } from '../model/hidden';
import { SORT_FIELDS, type GroupField, type Kind, type SortField, type ViewState } from '../model/types';

/** The part of VSCode's Memento the view state needs. */
export interface Store {
  get<T>(key: string): T | undefined;
  update(key: string, value: unknown): PromiseLike<void>;
}

const key = (kind: Kind) => (kind === 'plan' ? 'clued.view.plans' : 'clued.view.stories');

export function groupFields(kind: Kind): GroupField[] {
  const base: GroupField[] = ['none', 'type', 'status', 'priority', 'effort'];
  return kind === 'story' ? [...base, 'plan'] : base;
}

/** The names of a stored list: no empty one, nothing that is not a string, none twice. */
const names = (list: unknown[]): string[] => [
  ...new Set(list.filter((s): s is string => typeof s === 'string' && s !== '')),
];

/**
 * Loads a view's state; each stored value that is not valid for this view
 * falls back to its default. A view that has no hidden statuses stored yet
 * hides Archived or nothing: by the `showArchived` it stored before the
 * Show/Hide menu, else by the setting. No type is hidden until one is chosen.
 */
export function loadState(store: Store, kind: Kind, showArchivedDefault: boolean): ViewState {
  const raw = store.get<Partial<Record<keyof ViewState | 'showArchived', unknown>>>(key(kind)) ?? {};
  const group = groupFields(kind).find((g) => g === raw.group) ?? 'status';
  const sort = SORT_FIELDS.find((s): s is SortField => s === raw.sort) ?? 'order';
  const direction = raw.direction === 'desc' ? 'desc' : 'asc';
  const hiddenStatuses = Array.isArray(raw.hiddenStatuses)
    ? names(raw.hiddenStatuses)
    : defaultHiddenStatuses(typeof raw.showArchived === 'boolean' ? raw.showArchived : showArchivedDefault);
  const hiddenTypes = Array.isArray(raw.hiddenTypes) ? names(raw.hiddenTypes) : [];
  return { group, sort, direction, hiddenStatuses, hiddenTypes };
}

export function saveState(store: Store, kind: Kind, s: ViewState): PromiseLike<void> {
  return store.update(key(kind), { ...s });
}

const SESSION_KEY = 'clued.view.session';

/** The session the trees are filtered by, or undefined for all sessions. */
export function loadSession(store: Store): string | undefined {
  const v = store.get<unknown>(SESSION_KEY);
  return typeof v === 'string' && v !== '' ? v : undefined;
}

export function saveSession(store: Store, id: string | undefined): PromiseLike<void> {
  return store.update(SESSION_KEY, id);
}
