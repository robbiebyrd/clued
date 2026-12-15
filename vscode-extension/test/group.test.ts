import { describe, expect, it } from 'vitest';
import { buildGroups } from '../src/model/group';
import type { ViewState } from '../src/model/types';
import { config, doc, ids } from './helpers';

const cfg = config.story;
const state = (over: Partial<ViewState> = {}): ViewState => ({
  group: 'status',
  sort: 'order',
  direction: 'asc',
  showArchived: false,
  ...over,
});
const keys = (gs: { key: string }[]) => gs.map((g) => g.key);
const none = new Map<string, string>();

describe('buildGroups', () => {
  it('groups follow the configured order and omit empty ones', () => {
    const docs = [doc({ status: 'complete' }), doc({ status: 'pending' }), doc({ status: 'complete' })];
    const gs = buildGroups(docs, state(), cfg, none);
    expect(keys(gs)).toEqual(['pending', 'complete']);
    expect(gs.map((g) => g.label)).toEqual(['Pending', 'Complete']);
    expect(gs.map((g) => g.docs.length)).toEqual([1, 2]);
  });

  it("group none gives one '__all' group", () => {
    const docs = [doc(), doc()];
    const gs = buildGroups(docs, state({ group: 'none' }), cfg, none);
    expect(keys(gs)).toEqual(['__all']);
    expect(gs[0]?.docs).toHaveLength(2);
  });

  it('a story with two included plans appears in both plan groups', () => {
    const s = doc({ id: '0130-9ob', plans: ['0014-tqk', '0013-r1f'] });
    const gs = buildGroups([s], state({ group: 'plan' }), cfg, none);
    expect(keys(gs)).toEqual(['0013-r1f', '0014-tqk']);
    expect(gs.every((g) => g.docs[0]?.id === '0130-9ob')).toBe(true);
  });

  it("stories with no plan go to 'Unplanned' after the plan groups", () => {
    const gs = buildGroups([doc({ plans: [] }), doc({ plans: ['0014-tqk'] })], state({ group: 'plan' }), cfg, none);
    expect(keys(gs)).toEqual(['0014-tqk', '__unplanned']);
    expect(gs[1]?.label).toBe('Unplanned');
  });

  it("plan groups order by id and are labelled 'id · title', or the id when the title is unknown", () => {
    const titles = new Map([['0014-tqk', 'Implement context templates']]);
    const gs = buildGroups([doc({ plans: ['0014-tqk'] }), doc({ plans: ['0002-abc'] })], state({ group: 'plan' }), cfg, titles);
    expect(gs.map((g) => g.label)).toEqual(['0002-abc', '0014-tqk · Implement context templates']);
  });

  it('archived documents are in no normal group', () => {
    const gs = buildGroups([doc({ status: 'archived' }), doc({ status: 'ready' })], state(), cfg, none);
    expect(keys(gs)).toEqual(['ready']);
    const byPlan = buildGroups([doc({ status: 'archived', plans: ['0014-tqk'] })], state({ group: 'plan' }), cfg, none);
    expect(byPlan).toEqual([]);
  });

  it("showArchived adds a last 'Archived' group sorted by the view's sort", () => {
    const docs = [doc({ status: 'archived', order: 5 }), doc({ status: 'archived', order: 1 }), doc({ status: 'pending' })];
    const gs = buildGroups(docs, state({ showArchived: true, group: 'plan' }), cfg, none);
    expect(keys(gs)).toEqual(['__unplanned', '__archived']);
    expect(gs[1]?.label).toBe('Archived');
    expect(gs[1]?.docs.map((d) => d.order)).toEqual([1, 5]);
  });

  it('no Archived group when it would be empty or showArchived is off', () => {
    expect(keys(buildGroups([doc()], state({ showArchived: true }), cfg, none))).not.toContain('__archived');
    expect(keys(buildGroups([doc({ status: 'archived' })], state({ showArchived: false }), cfg, none))).toEqual([]);
  });

  it("an empty value groups under 'No <field>' after known and unknown values", () => {
    const docs = [doc({ effort: '' }), doc({ effort: 'XXL' }), doc({ effort: 'S' })];
    const gs = buildGroups(docs, state({ group: 'effort' }), cfg, none);
    expect(keys(gs)).toEqual(['S', 'XXL', '__none']);
    expect(gs.map((g) => g.label)).toEqual(['S', 'XXL', 'No effort']);
  });

  it("rows inside each group follow the view's sort", () => {
    const docs = [doc({ id: '0002-b', order: 1 }), doc({ id: '0001-a', order: 2 }), doc({ id: '0003-c', order: 3 })];
    const gs = buildGroups(docs, state({ sort: 'order', direction: 'desc' }), cfg, none);
    expect(ids(gs[0]?.docs ?? [])).toEqual(['0003-c', '0001-a', '0002-b']);
  });
});
