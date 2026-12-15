import type { Group } from './group';
import type { Doc, KindConfig, Vocab } from './types';

/** What a tree row shows, independent of the VSCode API. */
export interface RowSpec {
  id: string;
  label: string;
  description: string;
  tooltip: string;
  /** A codicon id. */
  icon: string;
  /** A theme colour id. */
  color: string;
}

/** The only status names the extension knows; anything else falls back. */
const STATUS_ICONS: Record<string, { icon: string; color: string }> = {
  pending: { icon: 'circle-outline', color: 'disabledForeground' },
  validated: { icon: 'pass', color: 'charts.blue' },
  ready: { icon: 'circle-filled', color: 'charts.blue' },
  in_progress: { icon: 'sync', color: 'charts.yellow' },
  complete: { icon: 'pass-filled', color: 'charts.green' },
  blocked: { icon: 'error', color: 'charts.red' },
  rejected: { icon: 'circle-slash', color: 'charts.red' },
  archived: { icon: 'archive', color: 'disabledForeground' },
};

const FALLBACK = { icon: 'question', color: 'foreground' };

export function statusIcon(status: string): { icon: string; color: string } {
  return Object.prototype.hasOwnProperty.call(STATUS_ICONS, status) ? STATUS_ICONS[status]! : FALLBACK;
}

const labelOf = (value: string, vocab: Vocab[]) => vocab.find((v) => v.name === value)?.label ?? value;

export function docRow(doc: Doc, groupKey: string, cfg: KindConfig): RowSpec {
  const priority = doc.priority ? labelOf(doc.priority, cfg.priorities) : '';
  const effort = doc.effort ? labelOf(doc.effort, cfg.efforts) : '';
  const lines: [string, string][] = [
    ['Status', labelOf(doc.status, cfg.statuses)],
    ['Type', labelOf(doc.type, cfg.types)],
    ['Priority', priority],
    ['Effort', effort],
    ['Tags', doc.tags.join(', ')],
    ['Milestone', doc.milestone],
    ['Due', doc.due_date],
    ['Order', String(doc.order)],
    ['Created', doc.created],
    ['Updated', doc.updated],
  ];
  if (doc.kind === 'story') lines.push(['Plans', doc.plans.join(', ')]);
  const tooltip = [
    `${doc.id} · ${doc.title}`,
    ...lines.filter(([, v]) => v !== '').map(([k, v]) => `${k}: ${v}`),
  ].join('\n');
  return {
    // The file path, not the id: two files can share an id, and VSCode drops
    // the whole tree on a duplicate.
    id: `${groupKey}/${doc.kind}/${doc.path}`,
    label: doc.title || doc.id,
    description: [doc.id, priority, effort].filter((s) => s !== '').join(' · '),
    tooltip,
    ...statusIcon(doc.status),
  };
}

export function groupRow(g: Group): RowSpec {
  return {
    id: `group/${g.key}`,
    label: g.label,
    description: String(g.docs.length),
    tooltip: `${g.label}: ${g.docs.length}`,
    icon: '',
    color: '',
  };
}
