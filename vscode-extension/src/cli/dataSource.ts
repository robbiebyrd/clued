import { dirname } from 'node:path';
import { CliError, parseConfig, parseEnvelope, toDocs } from '../model/parse';
import { originPattern, parseSessions, pathPattern, type RepoOrigin, type Session } from '../model/sessions';
import type { Config, Doc, Kind } from '../model/types';
import { run as defaultRun, type Runner } from './run';

/** Where the views get their documents and send status changes. */
export interface DataSource {
  list(kind: Kind, o: { archived: boolean }): Promise<Doc[]>;
  config(): Promise<Config>;
  transitions(kind: Kind, id: string): Promise<string[]>;
  setStatus(kind: Kind, id: string, status: string): Promise<void>;
  /**
   * Ticks or unticks the index-th checkbox of a document's content, refused
   * with a Conflict when its text is no longer `text` or the content no
   * longer has `count` checkboxes.
   */
  setCheckbox(kind: Kind, id: string, index: number, state: 'done' | 'open', text: string, count: number): Promise<void>;
  /** One document as `mind-palace <kind> get` returns it: `{kind, path, frontMatter, content}`. */
  get(kind: Kind, id: string): Promise<unknown>;
  /** The repository's sessions (`session find`), newest first. */
  sessions(origin: RepoOrigin): Promise<Session[]>;
  /** The folder's git origin and repository top folder, from git; never rejects. */
  origin(): Promise<RepoOrigin>;
}

const GIT_TIMEOUT_MS = 10_000;

/** The first run of the shim downloads the pinned release, so be patient. */
const DEFAULT_TIMEOUT_MS = 120_000;

/** A DataSource over the mind-palace CLI, run in the workspace folder. */
export class CliDataSource implements DataSource {
  constructor(
    private readonly bin: string,
    private readonly cwd: string,
    private readonly runner: Runner = defaultRun,
    private readonly timeoutMs: number = DEFAULT_TIMEOUT_MS,
  ) {}

  async list(kind: Kind, o: { archived: boolean }): Promise<Doc[]> {
    const args = [kind, 'list', '--compact'];
    if (o.archived) args.push('--archived');
    return toDocs(await this.call(args), kind);
  }

  async config(): Promise<Config> {
    return parseConfig(await this.call(['config', '--compact']));
  }

  async transitions(kind: Kind, id: string): Promise<string[]> {
    const r = await this.call([kind, 'transitions', id, '--compact']);
    const t = typeof r === 'object' && r !== null ? (r as { transitions?: unknown }).transitions : undefined;
    return Array.isArray(t) ? t.filter((s): s is string => typeof s === 'string') : [];
  }

  async setStatus(kind: Kind, id: string, status: string): Promise<void> {
    await this.call([kind, 'set-status', id, status, '--compact']);
  }

  async setCheckbox(kind: Kind, id: string, index: number, state: 'done' | 'open', text: string, count: number): Promise<void> {
    // --text= keeps a text that starts with "-" from being read as a flag.
    await this.call([kind, 'set-checkbox', id, String(index), state, `--text=${text}`, `--count=${count}`, '--compact']);
  }

  async get(kind: Kind, id: string): Promise<unknown> {
    return this.call([kind, 'get', id, '--compact']);
  }

  async sessions(origin: RepoOrigin): Promise<Session[]> {
    const by = origin.gitOrigin
      ? ['--git-origin', originPattern(origin.gitOrigin)]
      : ['--project-path', pathPattern(origin.top)];
    return parseSessions(await this.call(['session', 'find', ...by, '--limit', '100', '--compact']));
  }

  async origin(): Promise<RepoOrigin> {
    const git = async (...args: string[]): Promise<string> => {
      try {
        const r = await this.runner('git', ['-C', this.cwd, ...args], { cwd: this.cwd, timeoutMs: GIT_TIMEOUT_MS });
        return r.code === 0 ? r.stdout.trim() : '';
      } catch {
        return '';
      }
    };
    const gitOrigin = await git('remote', 'get-url', 'origin');
    const common = await git('rev-parse', '--path-format=absolute', '--git-common-dir');
    const top = common ? dirname(common) : this.cwd;
    return gitOrigin ? { gitOrigin, top } : { top };
  }

  /**
   * Runs one command. An envelope on stdout decides the outcome whatever the
   * exit code, so the service's own message reaches the user; without one, a
   * non-zero exit reports stderr.
   */
  private async call(args: string[]): Promise<unknown> {
    const r = await this.runner(this.bin, args, { cwd: this.cwd, timeoutMs: this.timeoutMs });
    const stderr = r.stderr.trim();
    if (r.stdout.trim() === '' && r.code !== 0) {
      throw new CliError('Exit', stderr || `mind-palace exited with code ${r.code}`, stderr, r.code);
    }
    try {
      return parseEnvelope(r.stdout);
    } catch (e) {
      if (e instanceof CliError) {
        if (e.kind === 'BadOutput' && r.code !== 0 && stderr) {
          throw new CliError('Exit', stderr, stderr, r.code);
        }
        throw new CliError(e.kind, e.message, stderr, r.code);
      }
      throw e;
    }
  }
}
