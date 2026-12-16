import { posix } from 'node:path';
import { statusIcon } from '../model/rows';
import type { Kind, KindConfig, Vocab } from '../model/types';

/** A document as `mind-palace <kind> get` returns it. */
export interface FullDoc {
  kind: Kind;
  path: string;
  frontMatter: Record<string, unknown>;
  content: string;
}

/** Where a header value points; the page turns it into an href. */
export type Link =
  | { type: 'doc'; kind: Kind; id: string }
  | { type: 'file'; path: string }
  | { type: 'url'; url: string };

export interface Part {
  text: string;
  link?: Link;
}

export interface HeaderRow {
  label: string;
  parts: Part[];
}

export interface Header {
  id: string;
  title: string;
  purpose: string;
  status: { name: string; label: string; icon: string; color: string };
  /** Short facts shown beside the status: priority, effort, type. */
  chips: string[];
  rows: HeaderRow[];
}

/** Titles of other documents, for link text. */
export interface Lookup {
  title(kind: Kind, id: string): string | undefined;
}

type Obj = Record<string, unknown>;

const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === 'string' ? v : typeof v === 'number' ? String(v) : '');
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
const strings = (v: unknown): string[] => arr(v).filter((x): x is string => typeof x === 'string' && x !== '');

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** `2026-12-15` or an ISO time as `15 Dec 2026` (UTC); anything else unchanged. */
export function formatDate(value: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(value);
  if (!m) return value;
  const month = MONTHS[Number(m[2]) - 1];
  if (!month) return value;
  return `${Number(m[3])} ${month} ${m[1]}`;
}

const vocabOf = (value: string, vocab: Vocab[]) => vocab.find((v) => v.name === value);

/** Link rows (`[id, relation, …]`) to parts naming each document. */
function docLinks(v: unknown, kind: Kind, lookup: Lookup): Part[] {
  return arr(v)
    .filter((l): l is unknown[] => Array.isArray(l) && typeof l[0] === 'string' && l[0] !== '')
    .map((l) => {
      const id = l[0] as string;
      const relation = str(l[1]);
      const title = lookup.title(kind, id);
      let text = title ? `${id} · ${title}` : id;
      if (relation && relation !== 'included') text += ` (${relation})`;
      return { text, link: { type: 'doc', kind, id } };
    });
}

const fileParts = (paths: string[]): Part[] =>
  paths.map((p) => {
    const path = posix.normalize(p).replace(/^\.\//, '');
    return { text: path, link: { type: 'file', path } };
  });

const datePart = (v: unknown): Part[] => (str(v) ? [{ text: formatDate(str(v)) }] : []);

export function buildHeader(doc: FullDoc, cfg: KindConfig, lookup: Lookup): Header {
  const fm = doc.frontMatter;
  const links = isObj(fm.links) ? fm.links : {};
  const repo = isObj(links.repo) ? links.repo : {};
  const web = isObj(links.web) ? links.web : {};

  const status = str(fm.status);
  const chips: string[] = [];
  const priority = str(fm.priority);
  if (priority) {
    const v = vocabOf(priority, cfg.priorities);
    chips.push(v ? [v.label, v.long].filter(Boolean).join(' ') : `Priority ${priority}`);
  }
  const effort = str(fm.effort);
  if (effort) chips.push(`Effort ${vocabOf(effort, cfg.efforts)?.label ?? effort}`);
  const type = str(fm.type);
  if (type) chips.push(vocabOf(type, cfg.types)?.label ?? type);

  const start = str(fm.planned_start);
  const end = str(fm.planned_end);
  const planned = start || end ? [{ text: [start ? formatDate(start) : '', end ? formatDate(end) : ''].join(' → ').trim() }] : [];

  const rows: HeaderRow[] = [
    { label: 'Plans', parts: docLinks(links.plans, 'plan', lookup) },
    { label: 'Stories', parts: docLinks(links.stories, 'story', lookup) },
    { label: 'Tags', parts: strings(fm.tags).map((text) => ({ text })) },
    { label: 'Due', parts: datePart(fm.due_date) },
    { label: 'Milestone', parts: str(fm.milestone) ? [{ text: str(fm.milestone) }] : [] },
    { label: 'Planned', parts: planned },
    { label: 'Assignee', parts: str(fm.assignee) ? [{ text: str(fm.assignee) }] : [] },
    { label: 'Created', parts: datePart(fm.created) },
    { label: 'Updated', parts: datePart(fm.updated) },
    { label: 'Started', parts: datePart(fm.started) },
    { label: 'Completed', parts: datePart(fm.completed) },
    { label: 'Specs', parts: fileParts(strings(links.specs)) },
    { label: 'Files', parts: fileParts(strings(repo.files)) },
    {
      label: 'Web',
      parts: Object.entries(web)
        .filter((e): e is [string, string] => typeof e[1] === 'string' && e[1] !== '')
        .map(([text, url]) => ({ text, link: { type: 'url', url } })),
    },
  ];

  return {
    id: str(fm.id),
    title: str(fm.title),
    purpose: str(fm.purpose),
    status: { name: status, label: vocabOf(status, cfg.statuses)?.label ?? status, ...statusIcon(status) },
    chips,
    rows: rows.filter((r) => r.parts.length > 0),
  };
}

/** Reads `mind-palace <kind> get` output: `{kind, path, frontMatter, content}`. */
export function parseFullDoc(result: unknown, kind: Kind): FullDoc {
  const r = isObj(result) ? result : {};
  return {
    kind,
    path: str(r.path),
    frontMatter: isObj(r.frontMatter) ? r.frontMatter : {},
    content: str(r.content),
  };
}
