import { afterAll, describe, expect, it } from 'vitest';
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { run } from '../src/cli/run';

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
});
