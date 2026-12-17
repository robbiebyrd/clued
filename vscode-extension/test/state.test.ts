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
  it('defaults are group status, sort order, asc, showArchived from the setting', () => {
    expect(loadState(memStore(), 'story', false)).toEqual({ group: 'status', sort: 'order', direction: 'asc', showArchived: false });
    expect(loadState(memStore(), 'plan', true).showArchived).toBe(true);
  });

  it('stored values round-trip per view', async () => {
    const s = memStore();
    await saveState(s, 'story', { group: 'plan', sort: 'due_date', direction: 'desc', showArchived: true });
    expect(s.data['clued.view.stories']).toBeDefined();
    expect(loadState(s, 'story', false)).toEqual({ group: 'plan', sort: 'due_date', direction: 'desc', showArchived: true });
    expect(loadState(s, 'plan', false)).toEqual({ group: 'status', sort: 'order', direction: 'asc', showArchived: false });
  });

  it("an invalid stored value falls back to its default (group 'plan' in the plans view)", () => {
    const s = memStore({ 'clued.view.plans': { group: 'plan', sort: 'bogus', direction: 'up', showArchived: 'yes' } });
    expect(loadState(s, 'plan', false)).toEqual({ group: 'status', sort: 'order', direction: 'asc', showArchived: false });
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
