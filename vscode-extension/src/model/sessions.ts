import { basename, isAbsolute, relative } from 'node:path';
import { formatDate } from '../preview/header';

/** One Claude Code session clued captured, as `session find` lists it. */
export interface Session {
  id: string;
  title: string;
  /** working, waiting or ended (anything else is shown as it is). */
  liveState: string;
  lastSeen: string;
  startedAt: string;
  cwd: string;
  model: string;
  prLink: string;
  eventCount: number;
}

/** Where a workspace folder's sessions are looked up: its git origin, else its repository's top folder. */
export interface RepoOrigin {
  gitOrigin?: string;
  /** The folder that holds the repository's git directory (the main checkout of a worktree), else the folder itself. */
  top: string;
}

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === 'string' ? v : '');

/**
 * The sessions of a `session find` result, newest first. Entries without an
 * id are dropped, and so are those with no events and no title (headless
 * runs that recorded nothing).
 */
export function parseSessions(result: unknown): Session[] {
  if (!Array.isArray(result)) return [];
  return result
    .filter(isObj)
    .map(
      (e): Session => ({
        id: str(e.session_id),
        title: str(e.title).trim(),
        liveState: str(e.live_state),
        lastSeen: str(e.last_seen),
        startedAt: str(e.started_at),
        cwd: str(e.cwd),
        model: str(e.model),
        prLink: str(e.pr_link),
        eventCount: typeof e.event_count === 'number' ? e.event_count : 0,
      }),
    )
    .filter((s) => s.id !== '' && (s.eventCount > 0 || s.title !== ''))
    .sort((a, b) => (a.lastSeen === b.lastSeen ? a.id.localeCompare(b.id) : a.lastSeen < b.lastSeen ? 1 : -1));
}

const escape = (s: string): string => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

/** The host and the repository path (owner/name, without .git) of an https, ssh or scp-like git origin. */
function parseOrigin(origin: string): { host: string; path: string } | undefined {
  const m =
    /^[a-z][a-z0-9+.-]*:\/\/(?:[^@/]+@)?([^/:]+)(?::\d+)?\/(.+)$/i.exec(origin) ??
    /^(?:[^@/:]+@)?([^/:]+):(?!\/)(.+)$/.exec(origin);
  if (!m?.[1] || !m[2]) return undefined;
  const path = m[2].replace(/\/+$/, '').replace(/\.git$/, '');
  return path ? { host: m[1], path } : undefined;
}

/**
 * A `session find --git-origin` pattern for this repository whatever form
 * its origin was cloned with (https, ssh or scp-like, with or without a user,
 * a port or .git): clued records each session's origin as git printed it.
 * An origin it cannot read is matched as it is, with an optional .git.
 */
export function originPattern(origin: string): string {
  const o = parseOrigin(origin);
  if (!o) return `^${escape(origin.replace(/\.git$/, ''))}(\\.git)?$`;
  return `^(?:[a-z][a-z0-9+.-]*://)?(?:[^@/]+@)?${escape(o.host)}(?::[0-9]+)?[:/]${escape(o.path)}(?:\\.git)?/?$`;
}

/** A `session find --project-path` pattern for exactly this folder. */
export function pathPattern(path: string): string {
  return `^${escape(path)}$`;
}

/** How long ago an ISO time was: 'now' under a minute (or in the future), then '8m', '3h', '2d'; '' when it is not a time. */
export function ago(iso: string, now: Date): string {
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return '';
  const s = Math.floor((now.getTime() - t) / 1000);
  if (s < 60) return 'now';
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

const ICONS: Record<string, string> = { working: 'pulse', waiting: 'bell' };

const inside = (dir: string, path: string): boolean => {
  const r = relative(dir, path);
  return !r.startsWith('..') && !isAbsolute(r);
};

export interface SessionRow {
  id: string;
  label: string;
  description: string;
  tooltip: string;
  icon: string;
}

/**
 * How a session reads in the Sessions view. `root` is the folder the window
 * has open, `top` the repository's top folder, `docs` how many of the loaded
 * documents the session changed.
 */
export function sessionRow(
  s: Session,
  o: { now: Date; root: string; top: string; docs: number; selected: boolean },
): SessionRow {
  const parts = [[s.liveState, ago(s.lastSeen, o.now)].filter((p) => p !== '').join(' · ')];
  if (o.docs > 0) parts.push(`${o.docs} ${o.docs === 1 ? 'doc' : 'docs'}`);
  if (s.cwd && !inside(o.root, s.cwd)) {
    const rel = relative(o.top, s.cwd);
    parts.push(`in ${rel && inside(o.top, s.cwd) ? rel : basename(s.cwd)}`);
  }
  const tooltip = [
    s.title || undefined,
    s.id,
    s.startedAt ? `Started ${formatDate(s.startedAt)}` : undefined,
    s.lastSeen ? `Last seen ${formatDate(s.lastSeen)}` : undefined,
    s.model || undefined,
    s.cwd || undefined,
    s.prLink || undefined,
  ].filter((l): l is string => l !== undefined);
  return {
    id: `session/${s.id}`,
    label: s.title || s.id.slice(0, 8),
    description: parts.filter((p) => p !== '').join(' · '),
    tooltip: tooltip.join('\n'),
    icon: o.selected ? 'check' : (ICONS[s.liveState] ?? 'circle-outline'),
  };
}
