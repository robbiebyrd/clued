import { afterAll, describe, expect, it } from 'vitest';
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { childEnv, run } from '../src/cli/run';

const dir = mkdtempSync(join(tmpdir(), 'clued-run-'));
afterAll(() => rmSync(dir, { recursive: true, force: true }));

function script(name: string, body: string): string {
  const p = join(dir, name);
  writeFileSync(p, `#!/usr/bin/env bash\n${body}\n`);
  chmodSync(p, 0o755);
  return p;
}

describe('run', () => {
  it('arguments reach the binary verbatim', async () => {
    const echo = script('echo-args', 'for a in "$@"; do printf "[%s]\\n" "$a"; done; echo err >&2; exit 3');
    const r = await run(echo, ['story', 'a b; rm -rf /tmp/x', '$(id)'], { cwd: dir, timeoutMs: 5000 });
    expect(r.stdout).toBe('[story]\n[a b; rm -rf /tmp/x]\n[$(id)]\n');
    expect(r.stderr).toBe('err\n');
    expect(r.code).toBe(3);
  });

  it('runs in the given directory', async () => {
    const pwd = script('pwd', 'pwd');
    const r = await run(pwd, [], { cwd: dir, timeoutMs: 5000 });
    expect(r.stdout.trim()).toBe(dir);
  });

  it("a binary that outlives timeoutMs rejects with kind 'Timeout'", async () => {
    const slow = script('slow', 'sleep 5');
    await expect(run(slow, [], { cwd: dir, timeoutMs: 200 })).rejects.toMatchObject({ kind: 'Timeout' });
  });

  it("a missing binary rejects with kind 'Spawn'", async () => {
    await expect(run(join(dir, 'nope'), [], { cwd: dir, timeoutMs: 1000 })).rejects.toMatchObject({ kind: 'Spawn' });
  });

  it('the child does not see CLAUDE_CODE_SESSION_ID', async () => {
    const prev = process.env.CLAUDE_CODE_SESSION_ID;
    process.env.CLAUDE_CODE_SESSION_ID = '352f2a42-91c8-4af2-a448-4a4af0bcfac6';
    try {
      const show = script('show-env', 'echo "[${CLAUDE_CODE_SESSION_ID-unset}] [${HOME:+home}]"');
      const r = await run(show, [], { cwd: dir, timeoutMs: 5000 });
      expect(r.stdout).toBe('[unset] [home]\n');
    } finally {
      if (prev === undefined) delete process.env.CLAUDE_CODE_SESSION_ID;
      else process.env.CLAUDE_CODE_SESSION_ID = prev;
    }
  });

  it('childEnv drops only the session id and the variables that name another repository', () => {
    const kept = { PATH: '/bin', CLAUDE_SESSION_ID: 'y', GIT_CONFIG_GLOBAL: '/cfg', GIT_CONFIG_COUNT: '0', GIT_SSH_COMMAND: 'ssh' };
    const env = {
      ...kept,
      CLAUDE_CODE_SESSION_ID: 'x',
      GIT_DIR: '/o/.git',
      GIT_WORK_TREE: '/o',
      GIT_COMMON_DIR: '/o/.git',
      GIT_INDEX_FILE: '/o/.git/index',
      GIT_CONFIG: '/o/.git/config',
    };
    expect(childEnv(env)).toEqual(kept);
    expect(env.CLAUDE_CODE_SESSION_ID).toBe('x');
    expect(env.GIT_DIR).toBe('/o/.git');
  });
});
