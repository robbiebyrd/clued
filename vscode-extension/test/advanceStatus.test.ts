import { describe, expect, it } from 'vitest';
import type { DataSource } from '../src/cli/dataSource';
import { advanceStatus, type Ui } from '../src/commands/advanceStatus';
import { CliError } from '../src/model/parse';
import { config, doc } from './helpers';

const cfg = config.story;

function setup(o: {
  transitions?: string[] | Error;
  setStatus?: Error;
  choose?: (items: { label: string; value: string }[]) => string | undefined;
  hold?: Promise<void>;
}) {
  const calls = { transitions: 0, setStatus: [] as string[][], refresh: 0, info: [] as string[], error: [] as string[], picks: [] as { label: string; description: string; value: string }[][] };
  const ds: DataSource = {
    list: async () => [],
    config: async () => config,
    sessions: async () => [],
    origin: async () => ({ top: '/repo' }),
    transitions: async () => {
      calls.transitions += 1;
      await o.hold;
      if (o.transitions instanceof Error) throw o.transitions;
      return o.transitions ?? [];
    },
    setCheckbox: async () => undefined,
    setStatus: async (kind, id, status) => {
      calls.setStatus.push([kind, id, status]);
      if (o.setStatus) throw o.setStatus;
    },
    get: async () => ({}),
  };
  const ui: Ui = {
    pick: async (items) => {
      calls.picks.push(items);
      return o.choose ? o.choose(items) : undefined;
    },
    info: (m) => calls.info.push(m),
    error: (m) => calls.error.push(m),
  };
  const refresh = async () => {
    calls.refresh += 1;
  };
  return { calls, ds, ui, refresh };
}

const complete = () => doc({ id: '0130-9ob', status: 'complete' });

describe('advanceStatus', () => {
  it('the pick lists exactly the returned transitions, in order, labelled from the config with the name as description', async () => {
    const s = setup({ transitions: ['archived', 'in_progress'] });
    await advanceStatus(complete(), s.ds, cfg, s.ui, new Set(), s.refresh);
    expect(s.calls.picks[0]).toEqual([
      { label: 'Archived', description: 'archived', value: 'archived' },
      { label: 'In Progress', description: 'in_progress', value: 'in_progress' },
    ]);
  });

  it('a choice calls setStatus(kind, id, choice), then refresh, and returns moved', async () => {
    const s = setup({ transitions: ['archived', 'in_progress'], choose: () => 'in_progress' });
    expect(await advanceStatus(complete(), s.ds, cfg, s.ui, new Set(), s.refresh)).toBe('moved');
    expect(s.calls.setStatus).toEqual([['story', '0130-9ob', 'in_progress']]);
    expect(s.calls.refresh).toBe(1);
  });

  it('a dismissed pick writes nothing, does not refresh and returns cancelled', async () => {
    const s = setup({ transitions: ['archived'] });
    expect(await advanceStatus(complete(), s.ds, cfg, s.ui, new Set(), s.refresh)).toBe('cancelled');
    expect(s.calls.setStatus).toEqual([]);
    expect(s.calls.refresh).toBe(0);
  });

  it("no transitions shows info '<id> has no next status from <status label>.' and no pick", async () => {
    const s = setup({ transitions: [] });
    expect(await advanceStatus(complete(), s.ds, cfg, s.ui, new Set(), s.refresh)).toBe('none');
    expect(s.calls.info).toEqual(['0130-9ob has no next status from Complete.']);
    expect(s.calls.picks).toEqual([]);
  });

  it("a refused move shows error 'Could not move <id> to <label>: <message>', refreshes once and returns failed", async () => {
    const s = setup({
      transitions: ['complete'],
      choose: () => 'complete',
      setStatus: new CliError('Conflict', 'acceptance criterion 2 is still open'),
    });
    const d = doc({ id: '0147-qm2', status: 'in_progress' });
    expect(await advanceStatus(d, s.ds, cfg, s.ui, new Set(), s.refresh)).toBe('failed');
    expect(s.calls.error).toEqual(['Could not move 0147-qm2 to Complete: acceptance criterion 2 is still open']);
    expect(s.calls.refresh).toBe(1);
  });

  it("a failed transitions call shows error 'Could not read the next statuses of <id>: <message>' and returns failed", async () => {
    const s = setup({ transitions: new CliError('NotFound', 'no such story') });
    expect(await advanceStatus(complete(), s.ds, cfg, s.ui, new Set(), s.refresh)).toBe('failed');
    expect(s.calls.error).toEqual(['Could not read the next statuses of 0130-9ob: no such story']);
    expect(s.calls.picks).toEqual([]);
  });

  it("a second call for the same document while one runs returns busy without calling transitions", async () => {
    let release!: () => void;
    const hold = new Promise<void>((r) => (release = r));
    const s = setup({ transitions: ['archived'], hold });
    const inFlight = new Set<string>();
    const first = advanceStatus(complete(), s.ds, cfg, s.ui, inFlight, s.refresh);
    expect(await advanceStatus(complete(), s.ds, cfg, s.ui, inFlight, s.refresh)).toBe('busy');
    expect(s.calls.transitions).toBe(1);
    release();
    await first;
  });

  it('the in-flight key is released after success and failure', async () => {
    const inFlight = new Set<string>();
    const ok = setup({ transitions: ['archived'], choose: () => 'archived' });
    await advanceStatus(complete(), ok.ds, cfg, ok.ui, inFlight, ok.refresh);
    expect(inFlight.size).toBe(0);
    const bad = setup({ transitions: new Error('boom') });
    await advanceStatus(complete(), bad.ds, cfg, bad.ui, inFlight, bad.refresh);
    expect(inFlight.size).toBe(0);
  });
});
