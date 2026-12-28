export type Kind = 'plan' | 'story';

/** One plan or story, flattened from the CLI's list output. */
export interface Doc {
  kind: Kind;
  id: string;
  title: string;
  /** Relative to the kind's configured directory. */
  path: string;
  type: string;
  status: string;
  priority: string;
  effort: string;
  created: string;
  updated: string;
  tags: string[];
  milestone: string;
  due_date: string;
  order: number;
  /** Ids of the plans this document is `included` in (stories only). */
  plans: string[];
  /** Ids of the Claude Code sessions that wrote the document (front matter `sessions`). */
  sessions: string[];
  /** The whole front matter as the CLI listed it, for the preview's header. */
  frontMatter?: Record<string, unknown>;
}

export interface Vocab {
  name: string;
  label: string;
  /** The longest form of the label (a priority's last label, e.g. Medium); priorities only. */
  long?: string;
}

/** A kind's configured directory and vocabularies, in configured order. */
export interface KindConfig {
  dir: string;
  types: Vocab[];
  statuses: Vocab[];
  priorities: Vocab[];
  efforts: Vocab[];
}

export interface Config {
  plan: KindConfig;
  story: KindConfig;
}

export type SortField =
  | 'type'
  | 'status'
  | 'priority'
  | 'effort'
  | 'created'
  | 'updated'
  | 'tags'
  | 'milestone'
  | 'due_date'
  | 'order';

export type GroupField = 'none' | 'type' | 'status' | 'priority' | 'effort' | 'plan';

export type Direction = 'asc' | 'desc';

export interface ViewState {
  group: GroupField;
  sort: SortField;
  direction: Direction;
  /** The names of the statuses whose documents the view leaves out. */
  hiddenStatuses: string[];
  /** The names of the types whose documents the view leaves out. */
  hiddenTypes: string[];
}

export const SORT_FIELDS: readonly SortField[] = [
  'type',
  'status',
  'priority',
  'effort',
  'created',
  'updated',
  'tags',
  'milestone',
  'due_date',
  'order',
];
