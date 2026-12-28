import type { Doc, ViewState, Vocab } from './types';

/** The status the CLI lists only on request, and the views show in a group of its own. */
export const ARCHIVED_STATUS = 'archived';

/** What a view hides: the statuses and the types checked in its Show/Hide menu. */
export type Hidden = Pick<ViewState, 'hiddenStatuses' | 'hiddenTypes'>;

/** The statuses a view hides before its Show/Hide menu is used: Archived, unless the setting shows it. */
export function defaultHiddenStatuses(showArchived: boolean): string[] {
  return showArchived ? [] : [ARCHIVED_STATUS];
}

/** Whether the view lists archived documents, which the CLI has to be asked for. */
export const showsArchived = (state: Pick<ViewState, 'hiddenStatuses'>): boolean =>
  !state.hiddenStatuses.includes(ARCHIVED_STATUS);

/** The documents a view lists: those whose status is not hidden and whose type is not hidden either. */
export function shownDocs(docs: readonly Doc[], hidden: Hidden): Doc[] {
  const statuses = new Set(hidden.hiddenStatuses);
  const types = new Set(hidden.hiddenTypes);
  return docs.filter((d) => !statuses.has(d.status) && !types.has(d.type));
}

/** One entry of the Show/Hide menu. */
export interface HideChoice {
  name: string;
  label: string;
  hidden: boolean;
}

/**
 * The entries of one part of the menu: the configured values in configured
 * order, then those only a document or the stored choice carries,
 * alphabetically, so a value the configuration dropped can be shown again.
 */
function choices(vocab: readonly Vocab[], present: readonly string[], hidden: readonly string[]): HideChoice[] {
  const known = new Set(vocab.map((v) => v.name));
  const others = [...new Set([...present, ...hidden])].filter((name) => name !== '' && !known.has(name)).sort();
  const out = new Set(hidden);
  return [
    ...vocab.map((v) => ({ name: v.name, label: v.label })),
    ...others.map((name) => ({ name, label: name })),
  ].map((c) => ({ ...c, hidden: out.has(c.name) }));
}

/** The statuses the Show/Hide menu offers. Archived is always one of them. */
export function statusChoices(statuses: readonly Vocab[], docs: readonly Doc[], hidden: readonly string[]): HideChoice[] {
  const vocab = statuses.some((s) => s.name === ARCHIVED_STATUS)
    ? statuses
    : [...statuses, { name: ARCHIVED_STATUS, label: 'Archived' }];
  return choices(
    vocab,
    docs.map((d) => d.status),
    hidden,
  );
}

/** The types the Show/Hide menu offers. */
export function typeChoices(types: readonly Vocab[], docs: readonly Doc[], hidden: readonly string[]): HideChoice[] {
  return choices(
    types,
    docs.map((d) => d.type),
    hidden,
  );
}
