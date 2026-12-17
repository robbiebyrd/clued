import type { Config, Doc, Kind, KindConfig, Vocab } from './types';

/** A failure reported by, or while running, the mind-palace CLI. */
export class CliError extends Error {
  constructor(
    readonly kind: string,
    message: string,
    readonly stderr = '',
    readonly exitCode: number | null = null,
  ) {
    super(message);
    this.name = 'CliError';
  }
}

type Obj = Record<string, unknown>;

const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === 'string' ? v : typeof v === 'number' ? String(v) : '');
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);

/** Returns the `result` of a `{ok, result}` envelope, or throws the envelope's error. */
export function parseEnvelope(stdout: string): unknown {
  let env: unknown;
  try {
    env = JSON.parse(stdout);
  } catch {
    throw new CliError('BadOutput', 'mind-palace printed something that is not JSON');
  }
  if (!isObj(env)) throw new CliError('BadOutput', 'mind-palace printed an unexpected JSON value');
  if (env.ok === true) return env.result;
  const err = isObj(env.error) ? env.error : {};
  throw new CliError(str(err.kind) || 'Error', str(err.message) || 'mind-palace reported an error');
}

export function toDocs(result: unknown, kind: Kind): Doc[] {
  return arr(result).filter(isObj).map((entry) => {
    const fm = isObj(entry.frontMatter) ? entry.frontMatter : {};
    const links = isObj(fm.links) ? fm.links : {};
    const plans = arr(links.plans)
      .filter((l): l is unknown[] => Array.isArray(l) && l[1] === 'included' && typeof l[0] === 'string')
      .map((l) => l[0] as string);
    return {
      kind,
      id: str(fm.id),
      title: str(fm.title),
      path: str(entry.path),
      type: str(fm.type),
      status: str(fm.status),
      priority: str(fm.priority),
      effort: str(fm.effort),
      created: str(fm.created),
      updated: str(fm.updated),
      tags: arr(fm.tags).map(str).filter((t) => t !== ''),
      milestone: str(fm.milestone),
      due_date: str(fm.due_date),
      order: typeof fm.order === 'number' ? fm.order : 0,
      plans: kind === 'story' ? plans : [],
      sessions: arr(fm.sessions).filter((s): s is string => typeof s === 'string' && s !== ''),
      frontMatter: fm,
    };
  });
}

const named = (v: unknown): Vocab[] =>
  arr(v)
    .filter(isObj)
    .map((e) => ({ name: str(e.name), label: str(e.label) || str(e.name) }))
    .filter((e) => e.name !== '');

/** Priorities carry `value` and `labels`: the first label (P0..P5) is the short one, the last the long one. */
const priorities = (v: unknown): Vocab[] =>
  arr(v)
    .filter(isObj)
    .map((e) => {
      const labels = arr(e.labels).map(str).filter((l) => l !== '');
      const vocab: Vocab = { name: str(e.value), label: labels[0] || str(e.value) };
      if (labels.length > 1) vocab.long = labels[labels.length - 1];
      return vocab;
    })
    .filter((e) => e.name !== '');

/** An effort's own name (XS..XL) is already its short label. */
const efforts = (v: unknown): Vocab[] =>
  arr(v)
    .filter(isObj)
    .map((e) => ({ name: str(e.name), label: str(e.name) }))
    .filter((e) => e.name !== '');

function kindConfig(v: unknown, defaultDir: string): KindConfig {
  const c = isObj(v) ? v : {};
  return {
    dir: str(c.dir) || defaultDir,
    types: named(c.types),
    statuses: named(c.statuses),
    priorities: priorities(c.priorities),
    efforts: efforts(c.efforts),
  };
}

/** Reads `mind-palace config` output: `{config: {plans, stories}}`. */
export function parseConfig(result: unknown): Config {
  const cfg = isObj(result) && isObj(result.config) ? result.config : {};
  return {
    plan: kindConfig(cfg.plans, 'docs/plans'),
    story: kindConfig(cfg.stories, 'docs/stories'),
  };
}
