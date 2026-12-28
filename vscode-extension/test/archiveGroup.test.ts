import { describe, expect, it } from 'vitest';
import type { DataSource } from '../src/cli/dataSource';
import { archiveComplete, type ArchiveUi } from '../src/commands/archiveGroup';
import type { Doc } from '../src/model/types';
import { config, doc } from './helpers';

function setup(
  o: {
    transitions?: string[] | Error;
    /** The service's refusal, by document id. */
    refuse?: Record<string, string>;
    confirm?: boolean;
    /** The user cancels the progress once this many documents were tried. */
    cancelAfter?: number;
    hold?: Promise<void>;
  } = {},
) {
  const calls = {
    transitions: [] as string[][],
    setStatus: [] as string[][],
    refresh: 0,
    info: [] as string[],
    error: [] as string[],
    confirms: [] as { message: string; detail: string; action: string }[],
    progress: [] as { title: string; total: number }[],
    steps: 0,
    running: 0,
    peak: 0,
  };
  const ds: DataSource = {
    list: async () => [],
    config: async () => config,
    sessions: async () => [],
    origin: async () => ({ top: '/repo' }),
    transitions: async (kind, id) => {
      calls.transitions.push([kind, id]);
      await o.hold;
      if (o.transitions instanceof Error) throw o.transitions;
      return o.transitions ?? ['archived', 'in_progress'];
    },
    setCheckbox: async () => undefined,
    setStatus: async (kind, id, status) => {
      calls.setStatus.push([kind, id, status]);
      calls.running += 1;
      calls.peak = Math.max(calls.peak, calls.running);
      await new Promise((r) => setTimeout(r, 2));
      calls.running -= 1;
      const refusal = o.refuse?.[id];
      if (refusal !== undefined) throw new Error(refusal);
    },
    get: async () => ({}),
  };
  const ui: ArchiveUi = {
    confirm: async (message, detail, action) => {
      calls.confirms.push({ message, detail, action });
      return o.confirm ?? true;
    },
    info: (m) => calls.info.push(m),
    error: (m) => calls.error.push(m),
    progress: (title, total, work) => {
      calls.progress.push({ title, total });
      return work(
        () => {
          calls.steps += 1;
        },
        () => o.cancelAfter !== undefined && calls.steps >= o.cancelAfter,
      );
    },
  };
  const refresh = async () => {
    calls.refresh += 1;
  };
  return { calls, ds, ui, refresh };
}

const stories = (n: number): Doc[] =>
  Array.from({ length: n }, (_, i) => doc({ id: `00${String(i + 1).padStart(2, '0')}-aaa`, status: 'complete' }));

describe('archiveComplete', () => {
  it('asks once with the count, moves every document to archived, then reads the section again', async () => {
    const s = setup();
    const docs = stories(3);
    const r = await archiveComplete('story', docs, s.ds, s.ui, new Set(), s.refresh);
    expect(r).toBe('archived');
    expect(s.calls.confirms).toEqual([
      {
        message: 'Archive 3 complete stories?',
        detail: 'Archived stories leave the section unless Show/Hide shows Archived.',
        action: 'Archive',
      },
    ]);
    expect(s.calls.setStatus).toEqual(docs.map((d) => ['story', d.id, 'archived']));
    expect(s.calls.progress).toEqual([{ title: 'Archiving 3 stories', total: 3 }]);
    expect(s.calls.steps).toBe(3);
    expect(s.calls.refresh).toBe(1);
    expect(s.calls.info).toEqual(['Archived 3 stories.']);
    expect(s.calls.error).toEqual([]);
  });

  it('one plan reads as one plan', async () => {
    const s = setup();
    await archiveComplete('plan', [doc({ kind: 'plan', id: '0012-cgi', status: 'complete' })], s.ds, s.ui, new Set(), s.refresh);
    expect(s.calls.confirms[0]?.message).toBe('Archive 1 complete plan?');
    expect(s.calls.confirms[0]?.detail).toBe('Archived plans leave the section unless Show/Hide shows Archived.');
    expect(s.calls.setStatus).toEqual([['plan', '0012-cgi', 'archived']]);
    expect(s.calls.info).toEqual(['Archived 1 plan.']);
  });

  it('asks the service once whether complete can move to archived, for the first document', async () => {
    const s = setup();
    const docs = stories(3);
    await archiveComplete('story', docs, s.ds, s.ui, new Set(), s.refresh);
    expect(s.calls.transitions).toEqual([['story', docs[0]!.id]]);
  });

  it('a workflow with no move from complete to archived writes nothing and asks nothing', async () => {
    const s = setup({ transitions: ['in_progress'] });
    const r = await archiveComplete('story', stories(2), s.ds, s.ui, new Set(), s.refresh);
    expect(r).toBe('failed');
    expect(s.calls.error).toEqual(['The workflow does not let a complete story move to archived.']);
    expect(s.calls.confirms).toEqual([]);
    expect(s.calls.setStatus).toEqual([]);
    expect(s.calls.refresh).toBe(0);
  });

  it('a failure to read the next statuses is reported and writes nothing', async () => {
    const s = setup({ transitions: new Error('boom') });
    const docs = stories(2);
    const r = await archiveComplete('story', docs, s.ds, s.ui, new Set(), s.refresh);
    expect(r).toBe('failed');
    expect(s.calls.error).toEqual([`Could not read the next statuses of ${docs[0]!.id}: boom`]);
    expect(s.calls.setStatus).toEqual([]);
  });

  it('declining the confirmation writes nothing', async () => {
    const s = setup({ confirm: false });
    const r = await archiveComplete('story', stories(2), s.ds, s.ui, new Set(), s.refresh);
    expect(r).toBe('cancelled');
    expect(s.calls.setStatus).toEqual([]);
    expect(s.calls.refresh).toBe(0);
    expect(s.calls.info).toEqual([]);
  });

  it('a refused document does not stop the others, and is named with the service message', async () => {
    const docs = stories(3);
    const s = setup({ refuse: { [docs[1]!.id]: 'it blocks 0007-aaa' } });
    const r = await archiveComplete('story', docs, s.ds, s.ui, new Set(), s.refresh);
    expect(r).toBe('partial');
    expect(s.calls.setStatus).toHaveLength(3);
    expect(s.calls.error).toEqual([`Archived 2 of 3 stories. Not archived: ${docs[1]!.id}: it blocks 0007-aaa`]);
    expect(s.calls.info).toEqual([]);
    expect(s.calls.refresh).toBe(1);
  });

  it('names three refused documents in the list order and counts the rest', async () => {
    const docs = stories(6);
    const s = setup({ refuse: Object.fromEntries(docs.slice(1).map((d) => [d.id, 'no'])) });
    await archiveComplete('story', docs, s.ds, s.ui, new Set(), s.refresh);
    expect(s.calls.error).toEqual([
      `Archived 1 of 6 stories. Not archived: ${docs[1]!.id}: no; ${docs[2]!.id}: no; ${docs[3]!.id}: no; and 2 more`,
    ]);
  });

  it('writes four documents at a time', async () => {
    const s = setup();
    await archiveComplete('story', stories(10), s.ds, s.ui, new Set(), s.refresh);
    expect(s.calls.peak).toBe(4);
    expect(s.calls.setStatus).toHaveLength(10);
  });

  it('cancelling the progress leaves the remaining documents alone and says how far it got', async () => {
    const s = setup({ cancelAfter: 2 });
    const r = await archiveComplete('story', stories(12), s.ds, s.ui, new Set(), s.refresh);
    expect(r).toBe('partial');
    const done = s.calls.setStatus.length;
    expect(done).toBeGreaterThanOrEqual(2);
    expect(done).toBeLessThan(12);
    expect(s.calls.info).toEqual([`Archived ${done} of 12 stories before it was stopped.`]);
    expect(s.calls.refresh).toBe(1);
  });

  it('a second run for the same kind while one is in flight returns busy', async () => {
    let release!: () => void;
    const hold = new Promise<void>((r) => (release = r));
    const s = setup({ hold });
    const inFlight = new Set<string>();
    const first = archiveComplete('story', stories(1), s.ds, s.ui, inFlight, s.refresh);
    expect(await archiveComplete('story', stories(1), s.ds, s.ui, inFlight, s.refresh)).toBe('busy');
    release();
    expect(await first).toBe('archived');
    expect(s.calls.setStatus).toHaveLength(1);
    expect(inFlight.size).toBe(0);
  });

  it('only complete documents are archived, and a list without one says so', async () => {
    const s = setup();
    const done = doc({ id: '0001-aaa', status: 'complete' });
    await archiveComplete('story', [doc({ status: 'pending' }), done], s.ds, s.ui, new Set(), s.refresh);
    expect(s.calls.setStatus).toEqual([['story', '0001-aaa', 'archived']]);
    const none = setup();
    expect(await archiveComplete('plan', [doc({ kind: 'plan', status: 'ready' })], none.ds, none.ui, new Set(), none.refresh)).toBe('none');
    expect(none.calls.info).toEqual(['There is no complete plan to archive.']);
    expect(none.calls.transitions).toEqual([]);
  });
});
