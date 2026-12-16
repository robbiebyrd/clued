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
// The one story with a file on disk: the preview reads it without the CLI.
const storyGet = JSON.parse(readFileSync(join(fixtures, 'story-get.json'), 'utf8')).result;
writeFileSync(
  join(root, 'docs', 'stories', '0130-9ob-feat-typed-data-model-for-collected-context.md'),
  `---\nid: 0130-9ob\ntitle: Typed data model for collected context\n---\n\n${storyGet.content}`,
);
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
  "story get") case "$3" in
      0130-9ob) [ -f '${root}/slow' ] && sleep 2; cat '${fixtures}/story-get.json' ;;
      0201-dep) cat '${fixtures}/image-get.json' ;;
      0129-dl2) echo '{"ok":false,"error":{"kind":"NotFound","message":"story 0129-dl2 not found"}}'; exit 4 ;;
      *) echo "boom for $3" >&2; exit 1 ;;
    esac ;;
  "plan get") [ -f '${root}/slow' ] && sleep 2; cat '${fixtures}/plan-get.json' ;;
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
  const context = { subscriptions: [] as { dispose(): void }[], workspaceState: memento(), extensionUri: { fsPath: '/ext', scheme: 'file' } };
  activate(context as never);
  await new Promise((r) => setTimeout(r, 600));
  return context;
}

/** The row of a document in a view, whatever group it is in. */
function row(view: string, id: string) {
  const p = stub.views.get(view)!.provider;
  for (const g of p.getChildren()) {
    const hit = p.getChildren(g).find((n: { doc?: { id: string } }) => n.doc?.id === id);
    if (hit) return hit;
  }
  throw new Error(`no row ${id} in ${view}`);
}

const storyFile = join(root, 'docs', 'stories', '0130-9ob-feat-typed-data-model-for-collected-context.md');
const calls = () => readFileSync(log, 'utf8');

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

  it('opens a document as text from its row and reports a refused status move', async () => {
    const ctx = await start();
    const node = row('clued.stories', '0130-9ob');
    await stub.commands.get('clued.openText')!(node);
    expect(stub.opened).toEqual([storyFile]);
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

  describe('preview', () => {
    it("a row click opens one preview titled '<id> · <title>' whose html holds the header and body", async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      expect(stub.panels).toHaveLength(1);
      const panel = stub.panels[0]!;
      expect(panel.viewType).toBe('clued.preview');
      expect(panel.options).toMatchObject({ enableScripts: true });
      expect(panel.title).toBe('0130-9ob · Typed data model for collected context');
      const html = panel.webview.html;
      for (const s of ['Complete', 'P3 Medium', 'Effort S', '0014-tqk · Implement context templates over a fresh context snapshot', 'Problem Statement', '&lt;script&gt;alert(1)&lt;/script&gt;', 'Open as Text']) {
        expect(html).toContain(s);
      }
      expect(html).toContain('src="vscode-webview://test/ext/media/preview.js"');
      expect(panel.showOptions).toMatchObject({ preserveFocus: true });
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a second click reuses the same panel', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      await stub.commands.get('clued.open')!(row('clued.plans', '0014-tqk'));
      expect(stub.panels).toHaveLength(1);
      expect(stub.panels[0]!.title).toBe('0014-tqk · Implement context templates over a fresh context snapshot');
      expect(stub.panels[0]!.revealed).toBeGreaterThan(0);
      expect(stub.panels[0]!.lastReveal).toEqual([undefined, true]);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a second document replaces the page in place, without reloading the webview', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      const panel = stub.panels[0]!;
      expect(panel.options).toMatchObject({ retainContextWhenHidden: true });
      await stub.commands.get('clued.open')!(row('clued.plans', '0014-tqk'));
      expect(panel.htmlSets).toBe(1);
      const last = panel.webview.posted.at(-1);
      expect(last).toMatchObject({ type: 'render', title: '0014-tqk · Implement context templates over a fresh context snapshot' });
      expect(last.body).toContain('Summary');
      expect(last.body).not.toContain('<script');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a closed panel is created again on the next click', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      stub.panels[0]!.dispose();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      expect(stub.panels).toHaveLength(2);
      expect(stub.panels[1]!.webview.html).toContain('Problem Statement');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a doc link message opens that document in the same panel', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      const panel = stub.panels[0]!;
      await panel.send({ type: 'link', href: 'clued:doc/plan/0014-tqk' });
      expect(panel.title).toBe('0014-tqk · Implement context templates over a fresh context snapshot');
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      writeFileSync(log, '');
      // the story body links the plan's file relatively
      await panel.send({ type: 'link', href: '../plans/0014-tqk-impl-context-templates.md' });
      expect(calls()).toContain('plan get 0014-tqk --compact');
      expect(stub.panels).toHaveLength(1);
      expect(stub.opened).toEqual([]);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('an https link message calls openExternal, a file link opens the file, others do nothing', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      const panel = stub.panels[0]!;
      await panel.send({ type: 'link', href: 'https://github.com/robbiebyrd/clued/pull/73' });
      expect(stub.external).toEqual(['https://github.com/robbiebyrd/clued/pull/73']);
      await panel.send({ type: 'link', href: 'clued:file/mind-palace/go.mod' });
      expect(stub.opened).toEqual([join(root, 'mind-palace', 'go.mod')]);
      await panel.send({ type: 'link', href: 'file:///etc/passwd' });
      await panel.send({ type: 'link', href: '../../../../etc/passwd' });
      await panel.send({ type: 'bogus' });
      expect(stub.opened).toHaveLength(1);
      expect(stub.external).toHaveLength(1);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('openText from the page and from a row opens the file with vscode.open', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      await stub.panels[0]!.send({ type: 'openText' });
      expect(stub.opened).toEqual([storyFile]);
      await stub.commands.get('clued.openText')!();
      expect(stub.opened).toEqual([storyFile, storyFile]);
      await stub.commands.get('clued.openText')!(row('clued.plans', '0014-tqk'));
      expect(stub.opened.at(-1)).toBe(join(root, 'docs', 'plans', '0014-tqk-impl-context-templates.md'));
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a failed get shows the message with Retry, and Retry loads again', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0200-bar'));
      const panel = stub.panels[0]!;
      expect(panel.content).toContain('Could not load 0200-bar');
      expect(panel.content).toContain('boom for 0200-bar');
      expect(panel.content).toContain('data-action="retry"');
      expect(panel.content).toContain('data-action="openText"');
      await panel.send({ type: 'openText' });
      expect(stub.opened).toEqual([join(root, 'docs', 'stories', '0200-bar-task-a-bare-story.md')]);
      writeFileSync(log, '');
      await panel.send({ type: 'retry' });
      expect(calls()).toContain('story get 0200-bar --compact');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a panel refresh re-renders the open preview after the lists reload', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      writeFileSync(log, '');
      await stub.commands.get('clued.stories.refresh')!();
      await new Promise((r) => setTimeout(r, 600));
      expect(calls()).toContain('story list --compact');
      expect(calls()).toContain('story get 0130-9ob --compact');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it("a document's file shows at once, and the store's version replaces it when the CLI answers", async () => {
      const ctx = await start();
      const before = readFileSync(storyFile, 'utf8');
      writeFileSync(storyFile, before.replace('Problem Statement', 'Stale Heading'));
      writeFileSync(join(root, 'slow'), '');
      try {
        const shown = stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        await new Promise((r) => setTimeout(r, 100));
        const panel = stub.panels[0]!;
        expect(panel.content).toContain('Stale Heading');
        expect(panel.content).not.toContain('Loading…');
        await shown;
        expect(panel.content).toContain('Problem Statement');
        expect(panel.htmlSets).toBe(1);
      } finally {
        rmSync(join(root, 'slow'), { force: true });
        writeFileSync(storyFile, before);
      }
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('the tab opens at once with the header and a loading line while a slow get runs', async () => {
      const ctx = await start();
      writeFileSync(join(root, 'slow'), '');
      try {
        const shown = stub.commands.get('clued.open')!(row('clued.plans', '0014-tqk'));
        await new Promise((r) => setTimeout(r, 100));
        const panel = stub.panels[0]!;
        expect(panel.title).toBe('0014-tqk · Implement context templates over a fresh context snapshot');
        expect(panel.webview.html).toContain('<p class="loading">Loading…</p>');
        expect(panel.webview.html).toContain('Implement context templates over a fresh context snapshot');
        await shown;
        expect(panel.content).not.toContain('Loading…');
        expect(panel.content).toContain('Summary');
      } finally {
        rmSync(join(root, 'slow'), { force: true });
      }
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a reload that changes nothing in the open document leaves the page alone', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      const panel = stub.panels[0]!;
      expect(panel.htmlSets).toBe(1);
      const renders = panel.webview.posted.length;
      await stub.commands.get('clued.stories.refresh')!();
      await new Promise((r) => setTimeout(r, 600));
      expect(panel.htmlSets).toBe(1);
      expect(panel.webview.posted).toHaveLength(renders);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('images load from the workspace through the webview, and from https', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0201-dep'));
      const panel = stub.panels[0]!;
      expect(panel.options.localResourceRoots.map((u: { fsPath: string }) => u.fsPath)).toEqual(['/ext/media', root]);
      const html = panel.content;
      expect(html).toContain(`<img src="vscode-webview://test${join(root, 'docs', 'stories', 'img', 'd one.png')}" alt="diagram">`);
      expect(html).toContain('<img src="https://example.com/x.png" alt="web">');
      expect(html.match(/<img/g)).toHaveLength(2);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a deleted document says it no longer exists and offers no Open as Text', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0129-dl2'));
      const html = stub.panels[0]!.content;
      expect(html).toContain('0129-dl2 no longer exists');
      expect(html).not.toContain('data-action="openText"');
      await stub.commands.get('clued.openText')!();
      expect(stub.opened).toEqual([]);
      expect(stub.infos).toEqual(['0129-dl2 has no file to open.']);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('Open as Text with no preview open says so', async () => {
      const ctx = await start();
      await stub.commands.get('clued.openText')!();
      expect(stub.infos).toEqual(['Open a plan or story first.']);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a doc link to an id the panel does not know does nothing', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      writeFileSync(log, '');
      await stub.panels[0]!.send({ type: 'link', href: 'clued:doc/story/0999-zzz' });
      expect(calls()).toBe('');
      expect(stub.panels[0]!.title).toBe('0130-9ob · Typed data model for collected context');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a file that cannot be opened is reported', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      stub.failOpen = true;
      await stub.panels[0]!.send({ type: 'link', href: 'clued:file/mind-palace/go.mod' });
      expect(stub.errors).toEqual([`Could not open ${join(root, 'mind-palace', 'go.mod')}: cannot open`]);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a slow preview load does not hold up the next tree reload', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.plans', '0014-tqk'));
      writeFileSync(join(root, 'slow'), '');
      try {
        writeFileSync(log, '');
        await stub.commands.get('clued.stories.refresh')!();
        await new Promise((r) => setTimeout(r, 500));
        await stub.commands.get('clued.stories.refresh')!();
        await new Promise((r) => setTimeout(r, 600));
        expect(calls().match(/story list/g)).toHaveLength(2);
      } finally {
        rmSync(join(root, 'slow'), { force: true });
      }
      ctx.subscriptions.forEach((s) => s.dispose());
    });
  });
});
