import { afterAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { activate } from '../src/extension';
import { childEnv } from '../src/cli/run';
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
  "config --compact") cat '${root}/config.json' ;;
  "plan list") [ -f '${root}/slowlist' ] && sleep 1; cat '${fixtures}/plan-list.json' ;;
  "story list") if [ -f '${root}/story-list.json' ]; then cat '${root}/story-list.json'; else cat '${fixtures}/story-list.json'; fi ;;
  "story transitions") echo '{"ok":true,"result":{"transitions":["archived","in_progress"]}}' ;;
  "plan transitions") echo '{"ok":true,"result":{"transitions":["archived","in_progress"]}}' ;;
  "plan set-status") echo '{"ok":true,"result":{}}' ;;
  "story get") case "$3" in
      0130-9ob) [ -f '${root}/slow' ] && sleep 2; cat '${fixtures}/story-get.json' ;;
      0201-dep) cat '${fixtures}/image-get.json' ;;
      0129-dl2) echo '{"ok":false,"error":{"kind":"NotFound","message":"story 0129-dl2 not found"}}'; exit 4 ;;
      *) echo "boom for $3" >&2; exit 1 ;;
    esac ;;
  "plan get") [ -f '${root}/slow' ] && sleep 2; cat '${fixtures}/plan-get.json' ;;
  "session find") [ -f '${root}/slowsessions' ] && sleep 3; [ -f '${root}/nosessions' ] && { echo "no session store is configured" >&2; exit 1; }; cat '${fixtures}/session-find.json' ;;
  "story set-checkbox") case "$4" in
      1) [ -f '${root}/slowbox' ] && { sleep 0.3; echo "saved $4" >> '${log}'; }; echo '{"ok":true,"result":{}}' ;;
      4) exit 2 ;;
      5) echo '{"ok":false,"error":{"kind":"UnknownCheckbox","message":"story 0130-9ob has no checkbox 5 (3 in all)"}}'; exit 16 ;;
      2) echo '{"ok":false,"error":{"kind":"Conflict","message":"story 0130-9ob: checkbox 2 now reads \\"Other\\""}}'; exit 9 ;;
      *) echo "boom for checkbox $4" >&2; exit 1 ;;
    esac ;;
  "story set-status") echo '{"error":{"kind":"Conflict","message":"refused for the test"},"ok":false}'; exit 5 ;;
esac
`,
);
chmodSync(bin, 0o755);
afterAll(() => rmSync(root, { recursive: true, force: true }));

const plansDir = join(root, 'docs', 'plans');
const storiesDir = join(root, 'docs', 'stories');
/**
 * What the fake mind-palace answers to `config`: the fixture with these
 * directories. Since v1.2.48 the real one prints them as absolute paths, so
 * that is what every test gets unless it writes others.
 */
function writeConfig(plans = plansDir, stories = storiesDir) {
  const envelope = JSON.parse(readFileSync(join(fixtures, 'config.json'), 'utf8'));
  envelope.result.config.plans.dir = plans;
  envelope.result.config.stories.dir = stories;
  writeFileSync(join(root, 'config.json'), JSON.stringify(envelope));
}

function memento() {
  const data = new Map<string, unknown>();
  return { get: (k: string) => data.get(k), update: async (k: string, v: unknown) => void data.set(k, v) };
}

async function start(workspaceState = memento()) {
  const context = { subscriptions: [] as { dispose(): void }[], workspaceState, extensionUri: { fsPath: '/ext', scheme: 'file' } };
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
    writeConfig();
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
    stub.pick = () => [];
    await stub.commands.get('clued.stories.showHide')!();
    await new Promise((r) => setTimeout(r, 600));
    expect(labels('clued.stories').at(-1)).toBe('Archived');
    expect(readFileSync(log, 'utf8')).toContain('story list --compact --archived');
    ctx.subscriptions.forEach((s) => s.dispose());
  });

  describe('Archive All', () => {
    const provider = (view: string) => stub.views.get(view)!.provider;
    const group = (view: string, label: string) =>
      provider(view)
        .getChildren()
        .find((n: unknown) => provider(view).getTreeItem(n).label === label);
    const contexts = (view: string) =>
      Object.fromEntries(
        provider(view)
          .getChildren()
          .map((n: unknown) => [provider(view).getTreeItem(n).label, provider(view).getTreeItem(n).contextValue]),
      );
    const archive = (view: string, label: string) => stub.commands.get('clued.archiveComplete')!(group(view, label));
    const count = (re: RegExp) => (calls().match(re) ?? []).length;
    const yes = (_m: string, _o: unknown, actions: string[]) => actions[0];

    it('only the Complete group of a section grouped by status carries the button', async () => {
      const ctx = await start();
      expect(contexts('clued.stories')).toEqual({ Pending: 'group', Complete: 'completeGroup' });
      expect(contexts('clued.plans')).toMatchObject({ Ready: 'group', Complete: 'completeGroup' });
      stub.pick = (items) => items.find((i: { value: string }) => i.value === 'type');
      await stub.commands.get('clued.stories.groupBy')!();
      expect(new Set(Object.values(contexts('clued.stories')))).toEqual(new Set(['group']));
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('asks first, archives every document of the group and reads the section again', async () => {
      const ctx = await start();
      const asked: { message: string; options: { modal?: boolean; detail?: string }; actions: string[] }[] = [];
      stub.confirm = (message, options, actions) => {
        asked.push({ message, options, actions });
        return actions[0];
      };
      const lists = count(/plan list/g);
      await archive('clued.plans', 'Complete');
      expect(asked).toEqual([
        {
          message: 'Archive 1 complete plan?',
          options: { modal: true, detail: 'Archived plans leave the section unless Show/Hide shows Archived.' },
          actions: ['Archive'],
        },
      ]);
      expect(calls()).toContain('plan transitions 0012-cgi --compact');
      expect(calls()).toContain('plan set-status 0012-cgi archived --compact');
      expect(stub.infos).toEqual(['Archived 1 plan.']);
      expect(stub.errors).toEqual([]);
      expect(count(/plan list/g)).toBeGreaterThan(lists);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('declining the confirmation writes nothing', async () => {
      const ctx = await start();
      stub.confirm = () => undefined;
      await archive('clued.plans', 'Complete');
      expect(calls()).not.toContain('set-status');
      expect(stub.infos).toEqual([]);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('goes on past a document the service refuses, and names the refused ones', async () => {
      const ctx = await start();
      stub.confirm = yes;
      await archive('clued.stories', 'Complete');
      expect(count(/story set-status \S+ archived --compact/g)).toBe(3);
      // Named in the order the group shows them.
      const shown: string[] = provider('clued.stories')
        .getChildren(group('clued.stories', 'Complete'))
        .map((n: { doc: { id: string } }) => n.doc.id);
      expect([...shown].sort()).toEqual(['0130-9ob', '0131-1jh', '0201-dep']);
      expect(stub.errors).toEqual([
        `Archived 0 of 3 stories. Not archived: ${shown.map((id) => `${id}: refused for the test`).join('; ')}`,
      ]);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it("with a session chosen, archives only the session's documents", async () => {
      const ctx = await start();
      const sessions = provider('clued.sessions');
      const s2 = sessions.getChildren().find((n: { session?: { id: string } }) => n.session?.id.startsWith('4cdd0fad'));
      await stub.commands.get('clued.sessions.select')!(s2);
      stub.confirm = yes;
      await archive('clued.stories', 'Complete');
      expect(calls()).toContain('story set-status 0130-9ob archived --compact');
      expect(calls()).toContain('story set-status 0131-1jh archived --compact');
      expect(calls()).not.toContain('story set-status 0201-dep');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('stops when the progress is cancelled', async () => {
      const ctx = await start();
      stub.confirm = yes;
      stub.cancelled = true;
      await archive('clued.stories', 'Complete');
      expect(calls()).not.toContain('set-status');
      expect(stub.infos).toEqual(['Archived 0 of 3 stories before it was stopped.']);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('ignores any other group, and is refused in an untrusted workspace', async () => {
      let ctx = await start();
      stub.confirm = yes;
      await archive('clued.stories', 'Pending');
      await stub.commands.get('clued.archiveComplete')!(row('clued.stories', '0130-9ob'));
      await stub.commands.get('clued.archiveComplete')!(undefined);
      expect(calls()).not.toContain('transitions');
      ctx.subscriptions.forEach((s) => s.dispose());
      stub.trusted = false;
      ctx = await start();
      await archive('clued.stories', 'Complete');
      expect(stub.infos).toEqual(['Status changes are disabled in an untrusted workspace.']);
      expect(calls()).not.toContain('transitions');
      ctx.subscriptions.forEach((s) => s.dispose());
    });
  });

  describe('the manifest', () => {
    const manifest = JSON.parse(readFileSync(join(__dirname, '..', 'package.json'), 'utf8')).contributes;
    type Entry = { command: string; when?: string; group?: string };

    it('contributes exactly the commands the extension registers, and every menu entry names one of them', async () => {
      const ctx = await start();
      const contributed = manifest.commands.map((c: { command: string }) => c.command).sort();
      expect(contributed).toEqual([...stub.commands.keys()].sort());
      for (const entries of Object.values(manifest.menus) as Entry[][]) {
        for (const e of entries) expect(contributed).toContain(e.command);
      }
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('Show/Hide… is a title button of both sections', () => {
      for (const view of ['plans', 'stories']) {
        const id = `clued.${view}.showHide`;
        expect(manifest.commands.find((c: Entry) => c.command === id)).toMatchObject({ title: 'Show/Hide…' });
        expect(manifest.menus['view/title']).toContainEqual({ command: id, when: `view == clued.${view}`, group: 'navigation@4' });
      }
    });

    it('Archive All is an inline button of the Complete group, in trusted workspaces, and not in the command palette', () => {
      expect(manifest.commands.find((c: Entry) => c.command === 'clued.archiveComplete')).toMatchObject({ title: 'Archive All' });
      expect(manifest.menus['view/item/context']).toContainEqual({
        command: 'clued.archiveComplete',
        when: '(view == clued.plans || view == clued.stories) && viewItem == completeGroup && isWorkspaceTrusted',
        group: 'inline',
      });
      expect(manifest.menus.commandPalette).toContainEqual({ command: 'clued.archiveComplete', when: 'false' });
    });
  });

  describe('Show/Hide', () => {
    type Item = { label: string; field?: 'status' | 'type'; value?: string; picked?: boolean; kind?: number };
    const wait = (ms = 600) => new Promise((r) => setTimeout(r, ms));
    const storyLists = () => (calls().match(/story list/g) ?? []).length;
    const of = (field: string, items: Item[]) => items.filter((i) => i.field === field);
    const hide = (...statuses: string[]) => (items: Item[]) => of('status', items).filter((i) => statuses.includes(i.value!));
    /** Archived stays hidden, as it is by default; of the types, exactly these. */
    const hideTypes = (...types: string[]) => (items: Item[]) => [
      ...hide('archived')(items),
      ...of('type', items).filter((i) => types.includes(i.value!)),
    ];
    /** The ids a view lists, across its groups. */
    const listed = (view: string) => {
      const p = stub.views.get(view)!.provider;
      return p
        .getChildren()
        .flatMap((n: { type: string }) => (n.type === 'group' ? p.getChildren(n) : [n]))
        .map((n: { doc: { id: string } }) => n.doc.id)
        .sort();
    };

    it('offers the statuses of the kind, the hidden ones checked, and hides the checked ones', async () => {
      const state = memento();
      const ctx = await start(state);
      let offered: Item[] = [];
      let options: { canPickMany?: boolean } = {};
      stub.pick = (items, o) => {
        offered = items;
        options = o;
        return hide('complete', 'archived')(items);
      };
      const before = storyLists();
      await stub.commands.get('clued.stories.showHide')!();
      expect(options.canPickMany).toBe(true);
      // One list: a Status part and a Type part, each under a separator that cannot be checked.
      expect(offered.map((i) => (i.kind === -1 ? `-- ${i.label}` : i.label))).toEqual([
        '-- Status',
        'Pending',
        'Validated',
        'Ready',
        'In Progress',
        'Complete',
        'Blocked',
        'Rejected',
        'Archived',
        '-- Type',
        'Bug',
        'Feature',
        'Improvement',
        'Chore',
        'Task',
      ]);
      expect(offered.filter((i) => i.picked).map((i) => i.value)).toEqual(['archived']);
      expect(labels('clued.stories')).toEqual(['Pending']);
      expect(state.get('clued.view.stories')).toMatchObject({ hiddenStatuses: ['complete', 'archived'], hiddenTypes: [] });
      // The plans section keeps its own choice.
      expect(labels('clued.plans')).toContain('Complete');
      // Only a change of Archived needs the CLI: every other status is already loaded.
      await wait();
      expect(storyLists()).toBe(before);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('hides the documents of a checked type, in every group, without asking the CLI again', async () => {
      const state = memento();
      const ctx = await start(state);
      let offered: Item[] = [];
      stub.pick = (items) => {
        offered = items;
        return hideTypes('feat')(items);
      };
      const before = storyLists();
      await stub.commands.get('clued.stories.showHide')!();
      // Only the bug and the task are left, both pending: the Complete group is gone.
      expect(labels('clued.stories')).toEqual(['Pending']);
      expect(listed('clued.stories')).toEqual(['0129-dl2', '0200-bar']);
      expect(state.get('clued.view.stories')).toMatchObject({ hiddenStatuses: ['archived'], hiddenTypes: ['feat'] });
      // The plans section offers its own types and keeps its own choice.
      await stub.commands.get('clued.plans.showHide')!();
      expect(of('type', offered).map((i) => i.label)).toEqual(['Draft', 'Design', 'Implementation']);
      expect(of('type', offered).some((i) => i.picked)).toBe(false);
      expect(listed('clued.plans')).toEqual(['0012-cgi', '0013-r1f', '0014-tqk', '0015-x6g', '0016-1wn']);
      // The checked type is checked when the stories menu opens again.
      stub.pick = (items) => {
        offered = items;
        return undefined;
      };
      await stub.commands.get('clued.stories.showHide')!();
      expect(of('type', offered).filter((i) => i.picked).map((i) => i.value)).toEqual(['feat']);
      await wait();
      expect(storyLists()).toBe(before);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('the hidden statuses survive a reload, and dismissing the menu changes nothing', async () => {
      const state = memento();
      let ctx = await start(state);
      stub.pick = hide('pending', 'archived');
      await stub.commands.get('clued.stories.showHide')!();
      ctx.subscriptions.forEach((s) => s.dispose());
      ctx = await start(state);
      expect(labels('clued.stories')).toEqual(['Complete']);
      let offered: Item[] = [];
      stub.pick = (items) => {
        offered = items;
        return undefined;
      };
      await stub.commands.get('clued.stories.showHide')!();
      expect(offered.filter((i) => i.picked).map((i) => i.value)).toEqual(['pending', 'archived']);
      expect(labels('clued.stories')).toEqual(['Complete']);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a section that stored showArchived before the menu still shows Archived', async () => {
      const state = memento();
      await state.update('clued.view.stories', { group: 'status', sort: 'order', direction: 'asc', showArchived: true });
      const ctx = await start(state);
      expect(labels('clued.stories')).toEqual(['Pending', 'Complete', 'Archived']);
      expect(calls()).toContain('story list --compact --archived');
      expect(calls()).not.toContain('plan list --compact --archived');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a section whose documents are all hidden says so, until one is shown again', async () => {
      const ctx = await start();
      stub.pick = hide('pending', 'complete', 'archived');
      await stub.commands.get('clued.stories.showHide')!();
      expect(labels('clued.stories')).toEqual([]);
      expect(stub.views.get('clued.stories')!.message).toBe('Every story here has a status or type that Show/Hide hides.');
      expect(stub.views.get('clued.plans')!.message).toBeUndefined();
      // Hidden types empty a section the same way.
      stub.pick = hideTypes('bugs', 'feat', 'task');
      await stub.commands.get('clued.stories.showHide')!();
      expect(stub.views.get('clued.stories')!.message).toBe('Every story here has a status or type that Show/Hide hides.');
      stub.pick = hide('archived');
      await stub.commands.get('clued.stories.showHide')!();
      expect(labels('clued.stories')).toEqual(['Pending', 'Complete']);
      expect(stub.views.get('clued.stories')!.message).toBeUndefined();
      ctx.subscriptions.forEach((s) => s.dispose());
    });
  });

  describe('file changes', () => {
    const wait = (ms = 600) => new Promise((r) => setTimeout(r, ms));
    /** Whether both sections were read again since the log was last emptied. */
    const readAgain = () => calls().includes('plan list --compact') && calls().includes('story list --compact');
    const planFile = join(plansDir, '0014-tqk-impl-context-templates.md');

    it('a story file that is created, changed or deleted reads both sections again', async () => {
      const ctx = await start();
      for (const event of ['create', 'change', 'delete'] as const) {
        writeFileSync(log, '');
        stub.fileEvent(event, storyFile);
        await wait();
        expect(readAgain(), event).toBe(true);
      }
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a plan file reads both sections again, also one under archive/', async () => {
      const ctx = await start();
      for (const file of [planFile, join(plansDir, 'archive', '0001-old-impl-x.md')]) {
        writeFileSync(log, '');
        stub.fileEvent('change', file);
        await wait();
        expect(readAgain(), file).toBe(true);
      }
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('the relative directories of a binary older than v1.2.48 are watched the same way', async () => {
      writeConfig('docs/plans', 'docs/stories');
      const ctx = await start();
      for (const file of [planFile, storyFile]) {
        writeFileSync(log, '');
        stub.fileEvent('change', file);
        await wait();
        expect(readAgain(), file).toBe(true);
      }
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a directory outside the workspace folder is watched by its own path', async () => {
      const outside = mkdtempSync(join(tmpdir(), 'clued-ext-out-'));
      try {
        writeConfig(plansDir, join(outside, 'stories'));
        const ctx = await start();
        writeFileSync(log, '');
        stub.fileEvent('create', join(outside, 'stories', '0500-new-feat-x.md'));
        await wait();
        expect(readAgain()).toBe(true);
        ctx.subscriptions.forEach((s) => s.dispose());
      } finally {
        rmSync(outside, { recursive: true, force: true });
      }
    });

    it('a change of mind-palace.config.yaml or .json reads both sections again', async () => {
      const ctx = await start();
      for (const name of ['mind-palace.config.yaml', 'mind-palace.config.json']) {
        writeFileSync(log, '');
        stub.fileEvent('change', join(root, name));
        await wait();
        expect(readAgain(), name).toBe(true);
      }
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a file that is not Markdown, or outside both directories, reads nothing', async () => {
      const ctx = await start();
      writeFileSync(log, '');
      stub.fileEvent('change', join(storiesDir, 'notes.txt'));
      stub.fileEvent('change', join(root, 'README.md'));
      stub.fileEvent('change', join(root, 'src', 'docs', 'stories', 'x.md'));
      await wait();
      expect(calls()).toBe('');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('directories that change with the configuration are watched in place of the old ones', async () => {
      const ctx = await start();
      const moved = join(root, 'work', 'stories');
      writeConfig(plansDir, moved);
      stub.fileEvent('change', join(root, 'mind-palace.config.yaml'));
      await wait();
      writeFileSync(log, '');
      stub.fileEvent('change', storyFile);
      await wait();
      expect(calls()).toBe('');
      stub.fileEvent('change', join(moved, '0500-new-feat-x.md'));
      await wait();
      expect(readAgain()).toBe(true);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('no watcher outlives the extension', async () => {
      const ctx = await start();
      expect(stub.watchers.length).toBeGreaterThan(0);
      ctx.subscriptions.forEach((s) => s.dispose());
      expect(stub.watchers.filter((w) => !w.disposed)).toEqual([]);
    });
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

    it('the preview tab shows the light icon in light themes and the dark one in dark themes', async () => {
      const ctx = await start();
      await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
      const icon = stub.panels[0]!.iconPath as { light: { fsPath: string }; dark: { fsPath: string } };
      expect(icon.light.fsPath).toBe('/ext/media/tab-light.png');
      expect(icon.dark.fsPath).toBe('/ext/media/tab-dark.png');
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

    describe('checkboxes', () => {
      const inputs = (html: string) => html.match(/<input[^>]*>/g) ?? [];
      const failed = (panel: { webview: { posted: { type?: string }[] } }) => panel.webview.posted.filter((m) => m.type === 'checkboxFailed');

      it('a click saves the checkbox and reloads the page and the trees', async () => {
        const ctx = await start();
        await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        const panel = stub.panels[0]!;
        writeFileSync(log, '');
        const renders = panel.webview.posted.length;
        await panel.send({ type: 'checkbox', index: 1, checked: false, text: 'One' });
        await new Promise((r) => setTimeout(r, 600));
        expect(calls()).toContain('story set-checkbox 0130-9ob 1 open --text=One --count=3 --compact');
        expect(calls()).toContain('story get 0130-9ob --compact');
        expect(calls()).toContain('story list --compact');
        // The page is rendered again even when the body reads the same, so the box is enabled again.
        expect(panel.webview.posted.slice(renders).some((m) => m.type === 'render')).toBe(true);
        expect(failed(panel)).toEqual([]);
        // The box is enabled again at once, so a reload that fails cannot leave it stuck.
        expect(panel.webview.posted.filter((m) => m.type === 'checkboxSaved')).toEqual([{ type: 'checkboxSaved', index: 1, checked: false }]);
        expect(stub.errors).toEqual([]);
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('clicks are saved one after the other, never at once', async () => {
        const ctx = await start();
        await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        const panel = stub.panels[0]!;
        writeFileSync(log, '');
        writeFileSync(join(root, 'slowbox'), '');
        try {
          await Promise.all([
            panel.send({ type: 'checkbox', index: 1, checked: false, text: 'One' }),
            panel.send({ type: 'checkbox', index: 1, checked: true, text: 'One' }),
          ]);
        } finally {
          rmSync(join(root, 'slowbox'), { force: true });
        }
        const order = calls()
          .split('\n')
          .filter((l) => l.includes('set-checkbox') || l.startsWith('saved'))
          .map((l) => (l.startsWith('saved') ? 'saved' : l.includes(' open ') ? 'open' : 'done'));
        expect(order).toEqual(['open', 'saved', 'done', 'saved']);
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('the answer to a click is not sent to another document shown meanwhile', async () => {
        const ctx = await start();
        await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        const panel = stub.panels[0]!;
        writeFileSync(join(root, 'slowbox'), '');
        try {
          const saving = panel.send({ type: 'checkbox', index: 1, checked: false, text: 'One' });
          await new Promise((r) => setTimeout(r, 100));
          await stub.commands.get('clued.open')!(row('clued.stories', '0201-dep'));
          await saving;
        } finally {
          rmSync(join(root, 'slowbox'), { force: true });
        }
        expect(panel.webview.posted.filter((m) => m.type === 'checkboxSaved' || m.type === 'checkboxFailed')).toEqual([]);
        expect(panel.title).toContain('0201-dep');
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('a mind-palace without set-checkbox says to update clued', async () => {
        const ctx = await start();
        await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        const panel = stub.panels[0]!;
        await panel.send({ type: 'checkbox', index: 4, checked: true, text: 'Four' });
        expect(failed(panel)).toEqual([{ type: 'checkboxFailed', index: 4, checked: false }]);
        expect(stub.errors).toEqual(['Could not save the checkbox: this mind-palace has no set-checkbox. Update clued to a newer release.']);
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('a refused click puts the box back and shows the message', async () => {
        const ctx = await start();
        await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        const panel = stub.panels[0]!;
        await panel.send({ type: 'checkbox', index: 3, checked: true, text: 'Three' });
        expect(calls()).toContain('story set-checkbox 0130-9ob 3 done --text=Three --count=3 --compact');
        expect(failed(panel)).toEqual([{ type: 'checkboxFailed', index: 3, checked: false }]);
        expect(stub.errors).toEqual(['Could not save the checkbox: boom for checkbox 3']);
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('a checkbox no longer in the document reloads the page', async () => {
        const ctx = await start();
        await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        const panel = stub.panels[0]!;
        writeFileSync(log, '');
        const renders = panel.webview.posted.length;
        await panel.send({ type: 'checkbox', index: 5, checked: true, text: 'Five' });
        expect(failed(panel)).toEqual([{ type: 'checkboxFailed', index: 5, checked: false }]);
        expect(stub.errors).toEqual(['This checkbox is no longer in the document; the page has been reloaded.']);
        expect(calls()).toContain('story get 0130-9ob --compact');
        expect(panel.webview.posted.slice(renders).some((m) => m.type === 'render')).toBe(true);
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('a conflict reloads the page', async () => {
        const ctx = await start();
        await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        const panel = stub.panels[0]!;
        writeFileSync(log, '');
        const renders = panel.webview.posted.length;
        await panel.send({ type: 'checkbox', index: 2, checked: true, text: 'Two' });
        expect(failed(panel)).toEqual([{ type: 'checkboxFailed', index: 2, checked: false }]);
        expect(stub.errors).toEqual(['This checkbox changed since the page was shown; the page has been reloaded.']);
        expect(calls()).toContain('story get 0130-9ob --compact');
        expect(panel.webview.posted.slice(renders).some((m) => m.type === 'render')).toBe(true);
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('checkboxes are disabled in an untrusted workspace', async () => {
        stub.trusted = false;
        const ctx = await start();
        await stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
        const panel = stub.panels[0]!;
        const boxes = inputs(panel.content);
        expect(boxes).toHaveLength(3);
        expect(boxes.every((b) => b.includes(' disabled'))).toBe(true);
        writeFileSync(log, '');
        await panel.send({ type: 'checkbox', index: 1, checked: false, text: 'One' });
        expect(calls()).not.toContain('set-checkbox');
        expect(failed(panel)).toEqual([{ type: 'checkboxFailed', index: 1, checked: true }]);
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('the first paint from the file has disabled checkboxes, the get result enables them', async () => {
        const ctx = await start();
        writeFileSync(join(root, 'slow'), '');
        try {
          const shown = stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
          await new Promise((r) => setTimeout(r, 100));
          const panel = stub.panels[0]!;
          expect(inputs(panel.content)).toHaveLength(3);
          expect(inputs(panel.content).every((b) => b.includes(' disabled'))).toBe(true);
          await shown;
          expect(inputs(panel.content).some((b) => b.includes(' disabled'))).toBe(false);
        } finally {
          rmSync(join(root, 'slow'), { force: true });
        }
        ctx.subscriptions.forEach((s) => s.dispose());
      });

      it('a click while the page is not enabled writes nothing and puts the box back', async () => {
        const ctx = await start();
        writeFileSync(join(root, 'slow'), '');
        try {
          const shown = stub.commands.get('clued.open')!(row('clued.stories', '0130-9ob'));
          await new Promise((r) => setTimeout(r, 100));
          const panel = stub.panels[0]!;
          writeFileSync(log, '');
          await panel.send({ type: 'checkbox', index: 2, checked: true, text: 'Two' });
          expect(calls()).not.toContain('set-checkbox');
          expect(failed(panel)).toEqual([{ type: 'checkboxFailed', index: 2, checked: false }]);
          await shown;
        } finally {
          rmSync(join(root, 'slow'), { force: true });
        }
        ctx.subscriptions.forEach((s) => s.dispose());
      });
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

  describe('the timer of Plans and Stories', () => {
    const wait = (ms = 600) => new Promise((r) => setTimeout(r, ms));
    const count = (command: string) => (calls().match(new RegExp(command, 'g')) ?? []).length;
    const refresh = () => stub.commands.get('clued.stories.refresh')!();
    /** Runs a test with setInterval faked, so that a minute passes when the test says so. */
    const faked = async (test: () => Promise<void>) => {
      vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
      try {
        await test();
      } finally {
        vi.useRealTimers();
      }
    };
    const minute = async () => {
      vi.advanceTimersByTime(60_000);
      await wait();
    };

    it('reads the documents again every 60 s while Plans or Stories is visible, and not while both are hidden', () =>
      faked(async () => {
        const ctx = await start();
        expect([count('plan list'), count('story list')]).toEqual([1, 1]);
        await minute();
        expect([count('plan list'), count('story list')]).toEqual([2, 2]);
        stub.setVisible('clued.plans', false);
        await minute();
        expect(count('story list')).toBe(3);
        stub.setVisible('clued.stories', false);
        await minute();
        await minute();
        expect(count('story list')).toBe(3);
        ctx.subscriptions.forEach((s) => s.dispose());
      }));

    it('a section that becomes visible reads the documents again at once', async () => {
      const ctx = await start();
      stub.setVisible('clued.plans', false);
      stub.setVisible('clued.stories', false);
      writeFileSync(log, '');
      stub.setVisible('clued.stories', true);
      await wait();
      expect(count('story list')).toBe(1);
      // The other section showing as well is no news.
      stub.setVisible('clued.plans', true);
      await wait();
      expect(count('story list')).toBe(1);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it("the timer's read shows no progress and lists no sessions; a press on Refresh does both", () =>
      faked(async () => {
        const ctx = await start();
        // Its own timer stops, so any session find would be the documents' timer's.
        stub.setVisible('clued.sessions', false);
        stub.progress = [];
        writeFileSync(log, '');
        await minute();
        expect(count('story list')).toBe(1);
        expect(count('session find')).toBe(0);
        expect(stub.progress).toEqual([]);
        await refresh();
        await wait();
        expect(stub.progress).toEqual([{ location: { viewId: 'clued.plans' } }, { location: { viewId: 'clued.stories' } }]);
        expect(count('session find')).toBe(1);
        ctx.subscriptions.forEach((s) => s.dispose());
      }));

    it('the timer starts no read while one is running', () =>
      faked(async () => {
        const ctx = await start();
        writeFileSync(join(root, 'slowlist'), '');
        try {
          writeFileSync(log, '');
          await refresh();
          // plan list sleeps a second, so the read is still running when the minute is up.
          await wait(500);
          vi.advanceTimersByTime(60_000);
          await wait(1800);
          expect(count('plan list')).toBe(1);
        } finally {
          rmSync(join(root, 'slowlist'), { force: true });
        }
        ctx.subscriptions.forEach((s) => s.dispose());
      }));

    it("a press on Refresh during the timer's wait is one read, with progress", () =>
      faked(async () => {
        const ctx = await start();
        stub.progress = [];
        writeFileSync(log, '');
        vi.advanceTimersByTime(60_000);
        await refresh();
        await wait();
        expect(count('story list')).toBe(1);
        expect(stub.progress).toHaveLength(2);
        ctx.subscriptions.forEach((s) => s.dispose());
      }));

    it('a read that finds nothing new redraws nothing, and a changed document redraws its section', () =>
      faked(async () => {
        const ctx = await start();
        const fires = { 'clued.plans': 0, 'clued.stories': 0 };
        for (const v of ['clued.plans', 'clued.stories'] as const) {
          stub.views.get(v)!.provider.onDidChangeTreeData(() => (fires[v] += 1));
        }
        await minute();
        expect(fires).toEqual({ 'clued.plans': 0, 'clued.stories': 0 });
        const list = JSON.parse(readFileSync(join(fixtures, 'story-list.json'), 'utf8'));
        list.result.find((d: { frontMatter: { id: string } }) => d.frontMatter.id === '0129-dl2').frontMatter.status = 'in_progress';
        writeFileSync(join(root, 'story-list.json'), JSON.stringify(list));
        try {
          await minute();
          expect(row('clued.stories', '0129-dl2').doc.status).toBe('in_progress');
          expect(fires).toEqual({ 'clued.plans': 0, 'clued.stories': 1 });
        } finally {
          rmSync(join(root, 'story-list.json'), { force: true });
        }
        ctx.subscriptions.forEach((s) => s.dispose());
      }));

    it('a first load that failed is tried again, and the sections recover without Refresh', () =>
      faked(async () => {
        writeFileSync(join(root, 'config.json'), 'not json');
        const ctx = await start();
        const stories = stub.views.get('clued.stories')!.provider;
        expect(stories.getChildren()[0].type).toBe('error');
        // Nothing watches yet, so only the timer can try again.
        expect(stub.watchers).toEqual([]);
        writeConfig();
        await minute();
        expect(row('clued.stories', '0130-9ob').doc.id).toBe('0130-9ob');
        ctx.subscriptions.forEach((s) => s.dispose());
      }));

    it('the timer stops with the extension', () =>
      faked(async () => {
        const ctx = await start();
        expect(vi.getTimerCount()).toBe(2);
        ctx.subscriptions.forEach((s) => s.dispose());
        // Neither the sessions' interval nor the documents' is left running.
        expect(vi.getTimerCount()).toBe(0);
        writeFileSync(log, '');
        await minute();
        expect(calls()).toBe('');
      }));
  });

  describe('sessions', () => {
    const S1 ='352f2a42-91c8-4af2-a448-4a4af0bcfac6';
    const S2 = '4cdd0fad-8b1a-49a4-8ee3-ab57ae55774f';
    const wait = (ms = 600) => new Promise((r) => setTimeout(r, ms));
    /** Every document id a view shows, across its groups. */
    const ids = (view: string) => {
      const p = stub.views.get(view)!.provider;
      return p
        .getChildren()
        .flatMap((n: { type: string; doc?: { id: string } }) => (n.type === 'group' ? p.getChildren(n) : [n]))
        .map((n: { doc: { id: string } }) => n.doc.id)
        .sort();
    };
    const sessionNode = (id?: string) => {
      const p = stub.views.get('clued.sessions')!.provider;
      return p.getChildren().find((n: { type: string; session?: { id: string } }) => (id ? n.session?.id === id : n.type === 'all'));
    };
    const select = (id?: string) => stub.commands.get('clued.sessions.select')!(sessionNode(id));
    const finds = () => (calls().match(/session find/g) ?? []).length;

    it('lists All sessions first, then sessions newest first, by the folder when there is no git origin', async () => {
      const ctx = await start();
      expect(labels('clued.sessions')).toEqual([
        'All sessions',
        'Clued local-to-remote plan file linking',
        'VSCode stories and plans extension',
        '77777777',
      ]);
      expect(calls()).toContain(`session find --project-path ^${root.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$ --limit 100 --compact`);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('rows count the documents of each session that the sections list', async () => {
      const ctx = await start();
      const p = stub.views.get('clued.sessions')!.provider;
      const docs = (id: string) => p.getTreeItem(sessionNode(id)).description;
      expect(docs(S1)).toMatch(/ · 2 docs( · |$)/);
      expect(docs(S2)).toMatch(/ · 2 docs( · |$)/);
      expect(docs('77777777-old')).not.toMatch(/doc/);
      // Showing Archived in both sections adds the session's archived plan and story.
      stub.pick = () => [];
      await stub.commands.get('clued.stories.showHide')!();
      await stub.commands.get('clued.plans.showHide')!();
      await wait();
      expect(docs(S1)).toMatch(/ · 4 docs( · |$)/);
      // Hiding Complete in Stories takes its stories out of the counts.
      stub.pick = (items) => items.filter((i: { field?: string; value?: string }) => i.field === 'status' && i.value === 'complete');
      await stub.commands.get('clued.stories.showHide')!();
      expect(docs(S1)).toMatch(/ · 3 docs( · |$)/);
      expect(docs(S2)).not.toMatch(/doc/);
      // Hiding the Design type in Plans takes the session's design plan out too.
      stub.pick = (items) => items.filter((i: { field?: string; value?: string }) => i.field === 'type' && i.value === 'dsgn');
      await stub.commands.get('clued.plans.showHide')!();
      expect(docs(S1)).toMatch(/ · 2 docs( · |$)/);
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a session whose documents are all hidden says that Show/Hide hides them', async () => {
      const ctx = await start();
      await select(S2);
      stub.pick = (items) =>
        items.filter((i: { field?: string; value?: string }) => i.field === 'status' && ['complete', 'archived'].includes(i.value!));
      await stub.commands.get('clued.stories.showHide')!();
      expect(stub.views.get('clued.stories')!.message).toBe('Every story here has a status or type that Show/Hide hides.');
      expect(stub.views.get('clued.plans')!.message).toBe('No plans name this session.');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('selecting a session filters both trees to its documents, Archived included', async () => {
      const ctx = await start();
      await select(S1);
      expect(ids('clued.stories')).toEqual(['0130-9ob']);
      expect(ids('clued.plans')).toEqual(['0015-x6g']);
      const p = stub.views.get('clued.sessions')!.provider;
      expect(p.getTreeItem(sessionNode(S1)).iconPath.id).toBe('check');
      expect(p.getTreeItem(sessionNode()).iconPath.id).not.toBe('check');
      stub.pick = () => [];
      await stub.commands.get('clued.stories.showHide')!();
      await wait();
      expect(ids('clued.stories')).toEqual(['0130-9ob', '0202-arc']);
      expect(labels('clued.stories').at(-1)).toBe('Archived');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it("the trees' description is the session title, after the folder name in a multi-root workspace", async () => {
      let ctx = await start();
      await select(S1);
      expect(stub.views.get('clued.plans')!.description).toBe('VSCode stories and plans extension');
      expect(stub.views.get('clued.stories')!.description).toBe('VSCode stories and plans extension');
      ctx.subscriptions.forEach((s) => s.dispose());
      stub.folders = [...stub.folders, { name: 'other', uri: { fsPath: tmpdir(), scheme: 'file' } }];
      const state = memento();
      await state.update('clued.view.session', S1);
      ctx = await start(state);
      expect(stub.views.get('clued.plans')!.description).toBe('repo · VSCode stories and plans extension');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it("an empty filtered tree says 'No plans name this session.' (and stories)", async () => {
      const ctx = await start();
      await select(S2);
      expect(stub.views.get('clued.plans')!.message).toBe('No plans name this session.');
      expect(stub.views.get('clued.stories')!.message).toBeUndefined();
      await select('77777777-old');
      expect(stub.views.get('clued.stories')!.message).toBe('No stories name this session.');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('All sessions clears the filter and the description', async () => {
      const ctx = await start();
      const all = ids('clued.stories');
      await select('77777777-old');
      await select();
      expect(ids('clued.stories')).toEqual(all);
      expect(stub.views.get('clued.stories')!.description).toBeUndefined();
      expect(stub.views.get('clued.plans')!.message).toBeUndefined();
      expect(stub.views.get('clued.sessions')!.provider.getTreeItem(sessionNode()).iconPath.id).toBe('check');
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('the selection survives a reload and resets to All sessions when the session is no longer listed', async () => {
      const state = memento();
      let ctx = await start(state);
      await select(S1);
      ctx.subscriptions.forEach((s) => s.dispose());
      ctx = await start(state);
      expect(ids('clued.plans')).toEqual(['0015-x6g']);
      ctx.subscriptions.forEach((s) => s.dispose());
      await state.update('clued.view.session', 'gone0000-session');
      ctx = await start(state);
      expect(ids('clued.plans')).toContain('0013-r1f');
      expect(state.get('clued.view.session')).toBeUndefined();
      ctx.subscriptions.forEach((s) => s.dispose());
    });

    it('a failing session find shows its message in Sessions only and leaves the trees unfiltered', async () => {
      writeFileSync(join(root, 'nosessions'), '');
      try {
        const state = memento();
        await state.update('clued.view.session', S1);
        const ctx = await start(state);
        const p = stub.views.get('clued.sessions')!.provider;
        const [only, ...rest] = p.getChildren();
        expect(rest).toEqual([]);
        expect(p.getTreeItem(only).label).toContain('no session store is configured');
        expect(ids('clued.plans')).toContain('0013-r1f');
        expect(stub.views.get('clued.plans')!.message).toBeUndefined();
        expect(state.get('clued.view.session')).toBe(S1);
        ctx.subscriptions.forEach((s) => s.dispose());
      } finally {
        rmSync(join(root, 'nosessions'), { force: true });
      }
    });

    it('sessions refresh every 60 s while the view is visible and not while hidden', async () => {
      vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
      try {
        const ctx = await start();
        expect(finds()).toBe(1);
        vi.advanceTimersByTime(60_000);
        await wait();
        expect(finds()).toBe(2);
        stub.setVisible('clued.sessions', false);
        vi.advanceTimersByTime(120_000);
        await wait();
        expect(finds()).toBe(2);
        stub.setVisible('clued.sessions', true);
        vi.advanceTimersByTime(60_000);
        await wait();
        expect(finds()).toBe(3);
        ctx.subscriptions.forEach((s) => s.dispose());
      } finally {
        vi.useRealTimers();
      }
    });

    it('git is asked for the origin only in a trusted workspace', async () => {
      const git = (...a: string[]) => execFileSync('git', ['-C', root, ...a], { stdio: 'ignore', env: childEnv(process.env) });
      git('init', '-q');
      git('remote', 'add', 'origin', 'https://example.com/o/r.git');
      try {
        let ctx = await start();
        expect(calls()).toMatch(/session find --git-origin \S*example\S* --limit 100 --compact/);
        ctx.subscriptions.forEach((s) => s.dispose());
        writeFileSync(log, '');
        stub.trusted = false;
        ctx = await start();
        expect(calls()).toContain('session find --project-path');
        expect(calls()).not.toContain('--git-origin');
        ctx.subscriptions.forEach((s) => s.dispose());
      } finally {
        rmSync(join(root, '.git'), { recursive: true, force: true });
      }
    });

    it('a slow session find does not hold up the trees when no session is chosen', async () => {
      writeFileSync(join(root, 'slowsessions'), '');
      try {
        const ctx = await start();
        expect(ids('clued.plans')).toContain('0013-r1f');
        expect(labels('clued.sessions')).toEqual([]);
        await wait(3000);
        expect(labels('clued.sessions')[0]).toBe('All sessions');
        ctx.subscriptions.forEach((s) => s.dispose());
      } finally {
        rmSync(join(root, 'slowsessions'), { force: true });
      }
    });

    it('the refresh button lists the sessions again', async () => {
      const ctx = await start();
      await stub.commands.get('clued.sessions.refresh')!();
      await wait(100);
      expect(finds()).toBe(2);
      ctx.subscriptions.forEach((s) => s.dispose());
    });
  });
});
