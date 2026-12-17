import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { CliDataSource } from '../src/cli/dataSource';
import type { Runner } from '../src/cli/run';
import { originPattern } from '../src/model/sessions';

interface Call {
  bin: string;
  args: string[];
  cwd: string;
  timeoutMs: number;
}

function fake(reply: { stdout?: string; stderr?: string; code?: number | null }) {
  const calls: Call[] = [];
  const runner: Runner = async (bin, args, o) => {
    calls.push({ bin, args, ...o });
    return { stdout: reply.stdout ?? '', stderr: reply.stderr ?? '', code: reply.code ?? 0 };
  };
  return { calls, runner };
}

const fixture = (n: string) => readFileSync(join(__dirname, 'fixtures', n), 'utf8');

describe('CliDataSource', () => {
  it("list passes [kind, 'list', '--compact'] in the root and adds '--archived' when asked", async () => {
    const f = fake({ stdout: fixture('story-list.json') });
    const ds = new CliDataSource('/bin/mp', '/repo', f.runner);
    const docs = await ds.list('story', { archived: false });
    await ds.list('plan', { archived: true });
    expect(f.calls.map((c) => c.args)).toEqual([
      ['story', 'list', '--compact'],
      ['plan', 'list', '--compact', '--archived'],
    ]);
    expect(f.calls[0]).toMatchObject({ bin: '/bin/mp', cwd: '/repo', timeoutMs: 120000 });
    expect(docs.map((d) => d.id)).toContain('0130-9ob');
  });

  it("config passes ['config', '--compact']", async () => {
    const f = fake({ stdout: fixture('config.json') });
    const cfg = await new CliDataSource('/bin/mp', '/repo', f.runner).config();
    expect(f.calls[0]?.args).toEqual(['config', '--compact']);
    expect(cfg.story.dir).toBe('docs/stories');
  });

  it('transitions returns result.transitions', async () => {
    const f = fake({ stdout: '{"ok":true,"result":{"id":"0130-9ob","status":"complete","transitions":["archived","in_progress"]}}' });
    const t = await new CliDataSource('/bin/mp', '/repo', f.runner).transitions('story', '0130-9ob');
    expect(f.calls[0]?.args).toEqual(['story', 'transitions', '0130-9ob', '--compact']);
    expect(t).toEqual(['archived', 'in_progress']);
  });

  it("get passes [kind, 'get', id, '--compact'] and returns the result", async () => {
    const f = fake({ stdout: fixture('story-get.json') });
    const r = (await new CliDataSource('/bin/mp', '/repo', f.runner).get('story', '0130-9ob')) as { path: string };
    expect(f.calls[0]?.args).toEqual(['story', 'get', '0130-9ob', '--compact']);
    expect(r.path).toBe('0130-9ob-feat-typed-data-model-for-collected-context.md');
  });

  it("setStatus passes ['plan', 'set-status', '0015-x6g', 'ready', '--compact'] and never '--force'", async () => {
    const f = fake({ stdout: '{"ok":true,"result":{}}' });
    await new CliDataSource('/bin/mp', '/repo', f.runner).setStatus('plan', '0015-x6g', 'ready');
    expect(f.calls[0]?.args).toEqual(['plan', 'set-status', '0015-x6g', 'ready', '--compact']);
    expect(f.calls.flatMap((c) => c.args)).not.toContain('--force');
  });

  it("setCheckbox passes the index, state, --text= and --count=", async () => {
    const f = fake({ stdout: '{"ok":true,"result":{}}' });
    await new CliDataSource('/bin/mp', '/repo', f.runner).setCheckbox('story', '0130-9ob', 2, 'open', '--not a flag "x"', 7);
    expect(f.calls[0]?.args).toEqual(['story', 'set-checkbox', '0130-9ob', '2', 'open', '--text=--not a flag "x"', '--count=7', '--compact']);
  });

  it("exit 4 with an ok:false envelope raises the envelope's kind and message", async () => {
    const f = fake({
      stdout: '{"error":{"kind":"NotFound","message":"\\"nope\\" is neither a story id nor a story file name"},"ok":false}',
      code: 4,
    });
    await expect(new CliDataSource('/bin/mp', '/repo', f.runner).transitions('story', 'nope')).rejects.toMatchObject({
      kind: 'NotFound',
      message: '"nope" is neither a story id nor a story file name',
      exitCode: 4,
    });
  });

  it("exit 1 with empty stdout raises kind 'Exit' with the trimmed stderr, or 'exited with code 1' when stderr is empty", async () => {
    const a = fake({ stderr: '  boom\n', code: 1 });
    await expect(new CliDataSource('/bin/mp', '/repo', a.runner).config()).rejects.toMatchObject({ kind: 'Exit', message: 'boom' });
    const b = fake({ code: 1 });
    await expect(new CliDataSource('/bin/mp', '/repo', b.runner).config()).rejects.toMatchObject({
      kind: 'Exit',
      message: 'mind-palace exited with code 1',
    });
  });

  it('stderr noise with exit 0 and an ok:true envelope still parses', async () => {
    const f = fake({ stdout: '{"ok":true,"result":{"transitions":["ready"]}}', stderr: 'downloading mind-palace v1.2.31...\n' });
    expect(await new CliDataSource('/bin/mp', '/repo', f.runner).transitions('plan', '0015-x6g')).toEqual(['ready']);
  });

  it('sessions passes the git-origin pattern and the limit', async () => {
    const f = fake({ stdout: fixture('session-find.json') });
    const got = await new CliDataSource('/bin/mp', '/repo', f.runner).sessions({ gitOrigin: 'https://github.com/o/r', top: '/repo' });
    expect(f.calls[0]?.args).toEqual([
      'session', 'find', '--git-origin', originPattern('https://github.com/o/r'), '--limit', '100', '--compact',
    ]);
    expect(got.map((s) => s.id)[0]).toBe('4cdd0fad-8b1a-49a4-8ee3-ab57ae55774f');
  });

  it('sessions falls back to the project path without an origin', async () => {
    const f = fake({ stdout: '{"ok":true,"result":[]}' });
    await new CliDataSource('/bin/mp', '/repo', f.runner).sessions({ top: '/home/me/my.repo' });
    expect(f.calls[0]?.args).toEqual(['session', 'find', '--project-path', '^/home/me/my\\.repo$', '--limit', '100', '--compact']);
  });

  describe('origin', () => {
    type Reply = { stdout?: string; code?: number } | Error;
    const gitRunner = (replies: Record<string, Reply>) => {
      const calls: Call[] = [];
      const runner: Runner = async (bin, args, o) => {
        calls.push({ bin, args, ...o });
        const r = replies[args.slice(2).join(' ')];
        if (r instanceof Error) throw r;
        return { stdout: r?.stdout ?? '', stderr: '', code: r?.code ?? 1 };
      };
      return { calls, runner };
    };

    it('uses git remote and the common directory', async () => {
      const f = gitRunner({
        'remote get-url origin': { stdout: 'https://github.com/o/r\n', code: 0 },
        'rev-parse --path-format=absolute --git-common-dir': { stdout: '/repo/.git\n', code: 0 },
      });
      const got = await new CliDataSource('/bin/mp', '/repo/.worktrees/x', f.runner).origin();
      expect(got).toEqual({ gitOrigin: 'https://github.com/o/r', top: '/repo' });
      expect(f.calls[0]).toMatchObject({ bin: 'git', args: ['-C', '/repo/.worktrees/x', 'remote', 'get-url', 'origin'], timeoutMs: 10000 });
    });

    it('without a remote, only the common directory', async () => {
      const f = gitRunner({ 'rev-parse --path-format=absolute --git-common-dir': { stdout: '/repo/.git\n', code: 0 } });
      expect(await new CliDataSource('/bin/mp', '/repo', f.runner).origin()).toEqual({ top: '/repo' });
    });

    it('without git, the folder itself', async () => {
      const f = gitRunner({
        'remote get-url origin': new Error('spawn git ENOENT'),
        'rev-parse --path-format=absolute --git-common-dir': new Error('spawn git ENOENT'),
      });
      expect(await new CliDataSource('/bin/mp', '/plain', f.runner).origin()).toEqual({ top: '/plain' });
    });
  });
});
