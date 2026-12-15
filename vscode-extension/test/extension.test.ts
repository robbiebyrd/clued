import { afterAll, beforeEach, describe, expect, it } from 'vitest';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { activate } from '../src/extension';
import { stub } from './vscode-stub';

// A workspace with docs/ and a fake mind-palace that answers from the fixtures.
const root = mkdtempSync(join(tmpdir(), 'clued-ext-'));
const fixtures = join(__dirname, 'fixtures');
const log = join(root, 'calls.log');
mkdirSync(join(root, 'docs', 'stories'), { recursive: true });
mkdirSync(join(root, 'docs', 'plans'), { recursive: true });
writeFileSync(join(root, 'docs', 'stories', '0130-9ob-feat-typed-data-model-for-collected-context.md'), '# x\n');
const bin = join(root, 'fake-mind-palace');
writeFileSync(
  bin,
  `#!/usr/bin/env bash
echo "$*" >> '${log}'
case "$1 $2" in
  "config --compact") cat '${fixtures}/config.json' ;;
  "plan list") cat '${fixtures}/plan-list.json' ;;
  "story list") cat '${fixtures}/story-list.json' ;;
  "story transitions") echo '{"ok":true,"result":{"transitions":["archived","in_progress"]}}' ;;
  "story set-status") echo '{"error":{"kind":"Conflict","message":"refused for the test"},"ok":false}'; exit 5 ;;
esac
`,
);
chmodSync(bin, 0o755);
afterAll(() => rmSync(root, { recursive: true, force: true }));

function memento() {
  const data = new Map<string, unknown>();
  return { get: (k: string) => data.get(k), update: async (k: string, v: unknown) => void data.set(k, v) };
}

async function start() {
  const context = { subscriptions: [] as { dispose(): void }[], workspaceState: memento() };
  activate(context as never);
  await new Promise((r) => setTimeout(r, 600));
  return context;
}

const labels = (view: string) => {
  const p = stub.views.get(view)!.provider;
  return p.getChildren().map((n: unknown) => p.getTreeItem(n).label);
};

describe('extension', () => {
  beforeEach(() => {
    stub.reset();
    stub.folders = [{ name: 'repo', uri: { fsPath: root, scheme: 'file' } }];
    stub.settings = { binaryPath: bin };
    writeFileSync(log, '');
  });

  it('says it is loading until the first load settles, never that the workspace is empty', async () => {
    const context = { subscriptions: [] as { dispose(): void }[], workspaceState: memento() };
    activate(context as never);
    expect(stub.views.get('clued.plans')!.message).toBe('Loading plans and stories…');
    expect(stub.views.get('clued.stories')!.message).toBe('Loading plans and stories…');
    await new Promise((r) => setTimeout(r, 600));
    expect(stub.views.get('clued.plans')!.message).toBeUndefined();
    expect(stub.views.get('clued.stories')!.message).toBeUndefined();
    context.subscriptions.forEach((s) => s.dispose());
  });

  it('loads both views grouped by status', async () => {
    const ctx = await start();
    expect(labels('clued.plans')).toEqual(expect.arrayContaining(['Ready', 'Complete']));
    expect(labels('clued.stories')).toEqual(['Pending', 'Complete']);
    ctx.subscriptions.forEach((s) => s.dispose());
  });

  it('groups stories by plan, with Unplanned last, and keeps archived apart', async () => {
    const ctx = await start();
    stub.pick = (items) => items.find((i: { value: string }) => i.value === 'plan');
    await stub.commands.get('clued.stories.groupBy')!();
    const got = labels('clued.stories');
    expect(got.at(-1)).toBe('Unplanned');
    expect(got).toContain('0014-tqk · Implement context templates over a fresh context snapshot');
    expect(got).not.toContain('Archived');
    await stub.commands.get('clued.stories.toggleArchived')!();
    await new Promise((r) => setTimeout(r, 600));
    expect(labels('clued.stories').at(-1)).toBe('Archived');
    expect(readFileSync(log, 'utf8')).toContain('story list --compact --archived');
    ctx.subscriptions.forEach((s) => s.dispose());
  });

  it('opens a document and reports a refused status move', async () => {
    const ctx = await start();
    const p = stub.views.get('clued.stories')!.provider;
    const complete = p.getChildren().find((n: { group?: { key: string } }) => n.group?.key === 'complete');
    const node = p.getChildren(complete).find((n: { doc: { id: string } }) => n.doc.id === '0130-9ob');
    await stub.commands.get('clued.open')!(node);
    expect(stub.opened).toEqual([join(root, 'docs', 'stories', '0130-9ob-feat-typed-data-model-for-collected-context.md')]);
    stub.pick = (items) => items[1];
    await stub.commands.get('clued.advanceStatus')!(node);
    expect(stub.errors).toEqual(['Could not move 0130-9ob to In Progress: refused for the test']);
    expect(readFileSync(log, 'utf8')).toContain('story set-status 0130-9ob in_progress --compact');
    ctx.subscriptions.forEach((s) => s.dispose());
  });

  it('refuses status changes in an untrusted workspace', async () => {
    stub.trusted = false;
    const ctx = await start();
    const p = stub.views.get('clued.stories')!.provider;
    const group = p.getChildren()[0];
    await stub.commands.get('clued.advanceStatus')!(p.getChildren(group)[0]);
    expect(stub.infos).toEqual(['Status changes are disabled in an untrusted workspace.']);
    expect(readFileSync(log, 'utf8')).not.toContain('transitions');
    ctx.subscriptions.forEach((s) => s.dispose());
  });

  it('says so when no binary is found', async () => {
    stub.settings = { binaryPath: '/nonexistent/mind-palace' };
    const env = process.env.PATH;
    process.env.PATH = '/nonexistent';
    const data = process.env.CLAUDE_PLUGIN_DATA;
    process.env.CLAUDE_PLUGIN_DATA = '/nonexistent';
    try {
      const ctx = await start();
      expect(stub.views.get('clued.plans')!.message).toBe('mind-palace was not found. Set clued.binaryPath.');
      ctx.subscriptions.forEach((s) => s.dispose());
    } finally {
      process.env.PATH = env;
      if (data === undefined) delete process.env.CLAUDE_PLUGIN_DATA;
      else process.env.CLAUDE_PLUGIN_DATA = data;
    }
  });
});
