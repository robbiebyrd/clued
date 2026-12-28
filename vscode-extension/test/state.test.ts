import { describe, expect, it } from 'vitest';
import { groupFields, loadSession, loadState, saveSession, saveState, type Store } from '../src/view/state';

function memStore(init: Record<string, unknown> = {}): Store & { data: Record<string, unknown> } {
  const data = { ...init };
  return {
    data,
    get: <T>(k: string) => data[k] as T | undefined,
    update: async (k: string, v: unknown) => {
      data[k] = v;
    },
  };
}

describe('view state', () => {
  it('defaults are group status, sort order, asc, and Archived hidden unless the setting shows it', () => {
    expect(loadState(memStore(), 'story', false)).toEqual({
      group: 'status',
      sort: 'order',
      direction: 'asc',
      hiddenStatuses: ['archived'],
      hiddenTypes: [],
    });
    expect(loadState(memStore(), 'plan', true).hiddenStatuses).toEqual([]);
  });

  it('stored values round-trip per view', async () => {
    const s = memStore();
    const stored = {
      group: 'plan' as const,
      sort: 'due_date' as const,
      direction: 'desc' as const,
      hiddenStatuses: ['complete', 'rejected'],
      hiddenTypes: ['chor'],
    };
    await saveState(s, 'story', stored);
    expect(s.data['clued.view.stories']).toEqual(stored);
    expect(loadState(s, 'story', false)).toEqual(stored);
    expect(loadState(s, 'plan', false)).toMatchObject({ group: 'status', hiddenStatuses: ['archived'], hiddenTypes: [] });
  });

  it('a view that stored showArchived before the Show/Hide menu keeps that choice', () => {
    const shown = memStore({ 'clued.view.stories': { group: 'type', showArchived: true } });
    expect(loadState(shown, 'story', false)).toEqual({
      group: 'type',
      sort: 'order',
      direction: 'asc',
      hiddenStatuses: [],
      hiddenTypes: [],
    });
    const notShown = memStore({ 'clued.view.stories': { showArchived: false } });
    expect(loadState(notShown, 'story', true).hiddenStatuses).toEqual(['archived']);
  });

  it('stored hidden statuses win over a stored showArchived and over the setting, an empty list too', () => {
    const s = memStore({ 'clued.view.plans': { hiddenStatuses: [], showArchived: false } });
    expect(loadState(s, 'plan', false).hiddenStatuses).toEqual([]);
    const t = memStore({ 'clued.view.plans': { hiddenStatuses: ['complete'], showArchived: false } });
    expect(loadState(t, 'plan', false).hiddenStatuses).toEqual(['complete']);
  });

  it("an invalid stored value falls back to its default (group 'plan' in the plans view)", () => {
    const s = memStore({
      'clued.view.plans': { group: 'plan', sort: 'bogus', direction: 'up', showArchived: 'yes', hiddenStatuses: 'all', hiddenTypes: { impl: true } },
    });
    expect(loadState(s, 'plan', false)).toEqual({
      group: 'status',
      sort: 'order',
      direction: 'asc',
      hiddenStatuses: ['archived'],
      hiddenTypes: [],
    });
  });

  it('stored hidden statuses and types keep only their names: no empty one, nothing that is not a string, none twice', () => {
    const s = memStore({
      'clued.view.stories': { hiddenStatuses: ['complete', 3, '', null, 'complete', 'blocked'], hiddenTypes: ['chor', '', 7, 'chor'] },
    });
    expect(loadState(s, 'story', false)).toMatchObject({ hiddenStatuses: ['complete', 'blocked'], hiddenTypes: ['chor'] });
  });

  it('only stories can group by plan', () => {
    expect(groupFields('plan')).toEqual(['none', 'type', 'status', 'priority', 'effort']);
    expect(groupFields('story')).toEqual(['none', 'type', 'status', 'priority', 'effort', 'plan']);
  });

  it('the selected session round-trips and undefined clears it', async () => {
    const s = memStore();
    expect(loadSession(s)).toBeUndefined();
    await saveSession(s, '352f2a42-91c8-4af2-a448-4a4af0bcfac6');
    expect(s.data['clued.view.session']).toBe('352f2a42-91c8-4af2-a448-4a4af0bcfac6');
    expect(loadSession(s)).toBe('352f2a42-91c8-4af2-a448-4a4af0bcfac6');
    await saveSession(s, undefined);
    expect(loadSession(s)).toBeUndefined();
    expect(loadSession(memStore({ 'clued.view.session': 42 }))).toBeUndefined();
  });
});
