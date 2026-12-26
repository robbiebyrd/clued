import { spawn } from 'node:child_process';
import { CliError } from '../model/parse';

export interface RunResult {
  stdout: string;
  stderr: string;
  code: number | null;
}

export type Runner = (bin: string, args: string[], o: { cwd: string; timeoutMs: number }) => Promise<RunResult>;

const MAX_OUTPUT = 64 * 1024 * 1024;

/**
 * What a child process does not get. CLAUDE_CODE_SESSION_ID: a write made
 * from VSCode is never credited to the Claude Code session VSCode happened to
 * be started from. The others point git at a repository, or a config file,
 * other than those of the folder it runs in; they are the ones that
 * gitinfo.FolderEnv in mind-palace drops.
 */
const DROPPED = ['CLAUDE_CODE_SESSION_ID', 'GIT_DIR', 'GIT_WORK_TREE', 'GIT_COMMON_DIR', 'GIT_INDEX_FILE', 'GIT_CONFIG'];

/** The environment a child process gets: a copy of env without DROPPED. */
export function childEnv(env: NodeJS.ProcessEnv): NodeJS.ProcessEnv {
  const rest = { ...env };
  for (const name of DROPPED) delete rest[name];
  return rest;
}

/**
 * Runs a binary with an argument array (never a shell) and resolves with its
 * output and exit code, whatever the code. Rejects with CliError kind 'Spawn'
 * when it cannot start, 'Timeout' when it outlives timeoutMs (it is killed and
 * the promise settles at once, without waiting for children holding its pipes),
 * and 'TooMuchOutput' past 64 MiB.
 */
export const run: Runner = (bin, args, { cwd, timeoutMs }) =>
  new Promise<RunResult>((resolve, reject) => {
    let settled = false;
    const settle = (fn: () => void) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      fn();
    };

    const child = spawn(bin, args, {
      cwd,
      env: childEnv(process.env),
      shell: false,
      windowsHide: true,
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    const out: Buffer[] = [];
    const err: Buffer[] = [];
    let size = 0;
    const collect = (into: Buffer[]) => (chunk: Buffer) => {
      size += chunk.length;
      if (size > MAX_OUTPUT) {
        child.kill('SIGKILL');
        settle(() => reject(new CliError('TooMuchOutput', 'mind-palace printed more than 64 MiB')));
        return;
      }
      into.push(chunk);
    };
    child.stdout.on('data', collect(out));
    child.stderr.on('data', collect(err));

    const timer = setTimeout(() => {
      child.kill('SIGTERM');
      setTimeout(() => child.kill('SIGKILL'), 2000).unref();
      settle(() =>
        reject(new CliError('Timeout', `mind-palace did not answer within ${Math.round(timeoutMs / 1000)} s`)),
      );
    }, timeoutMs);

    child.on('error', (e) => settle(() => reject(new CliError('Spawn', `could not run ${bin}: ${e.message}`))));
    child.on('close', (code) =>
      settle(() =>
        resolve({ stdout: Buffer.concat(out).toString('utf8'), stderr: Buffer.concat(err).toString('utf8'), code }),
      ),
    );
  });
