import { describe, expect, it } from 'vitest';
import { buildGroups, isCompleteGroup } from '../src/model/group';
import type { ViewState } from '../src/model/types';
import { config, doc, ids } from './helpers';

const cfg = config.story;
const state = (over: Partial<ViewState> = {}): ViewState => ({
  group: 'status',
  sort: 'order',
  direction: 'asc',
  hiddenStatuses: ['archived'],
  hiddenTypes: [],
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
    const docs = [doc({ status: 'archived' }), doc({ status: 'ready' })];
    expect(keys(buildGroups(docs, state(), cfg, none))).toEqual(['ready']);
    expect(keys(buildGroups(docs, state({ hiddenStatuses: [] }), cfg, none))).toEqual(['ready', '__archived']);
    const byPlan = buildGroups([doc({ status: 'archived', plans: ['0014-tqk'] })], state({ group: 'plan' }), cfg, none);
    expect(byPlan).toEqual([]);
  });

  it('the documents of a hidden status are in no group, whatever the grouping', () => {
    const docs = [
      doc({ id: '0001-a', status: 'complete', type: 'feat' }),
      doc({ id: '0002-b', status: 'pending', type: 'feat' }),
      doc({ id: '0003-c', status: 'rejected', type: 'task', plans: ['0014-tqk'] }),
    ];
    const hidden = ['complete', 'rejected', 'archived'];
    expect(keys(buildGroups(docs, state({ hiddenStatuses: hidden }), cfg, none))).toEqual(['pending']);
    for (const group of ['none', 'type', 'plan'] as const) {
      const gs = buildGroups(docs, state({ hiddenStatuses: hidden, group }), cfg, none);
      expect(gs.flatMap((g) => ids(g.docs))).toEqual(['0002-b']);
    }
    expect(buildGroups(docs, state({ hiddenStatuses: ['complete', 'pending', 'rejected'] }), cfg, none)).toEqual([]);
  });

  it('the documents of a hidden type are in no group, the Archived group included', () => {
    const docs = [
      doc({ id: '0001-a', status: 'complete', type: 'chor' }),
      doc({ id: '0002-b', status: 'complete', type: 'feat' }),
      doc({ id: '0003-c', status: 'archived', type: 'chor' }),
      doc({ id: '0004-d', status: 'archived', type: 'task' }),
    ];
    const gs = buildGroups(docs, state({ hiddenStatuses: [], hiddenTypes: ['chor'] }), cfg, none);
    expect(gs.map((g) => [g.key, ids(g.docs)])).toEqual([
      ['complete', ['0002-b']],
      ['__archived', ['0004-d']],
    ]);
    const byType = buildGroups(docs, state({ group: 'type', hiddenStatuses: [], hiddenTypes: ['chor', 'task'] }), cfg, none);
    expect(keys(byType)).toEqual(['feat']);
  });

  it("unless Archived is hidden there is a last 'Archived' group sorted by the view's sort", () => {
    const docs = [doc({ status: 'archived', order: 5 }), doc({ status: 'archived', order: 1 }), doc({ status: 'pending' })];
    const gs = buildGroups(docs, state({ hiddenStatuses: [], group: 'plan' }), cfg, none);
    expect(keys(gs)).toEqual(['__unplanned', '__archived']);
    expect(gs[1]?.label).toBe('Archived');
    expect(gs[1]?.docs.map((d) => d.order)).toEqual([1, 5]);
  });

  it('no Archived group when it would be empty or Archived is hidden', () => {
    expect(keys(buildGroups([doc()], state({ hiddenStatuses: [] }), cfg, none))).not.toContain('__archived');
    expect(keys(buildGroups([doc({ status: 'archived' })], state({ hiddenStatuses: ['archived'] }), cfg, none))).toEqual([]);
  });

  it('only the Complete group of a view grouped by status is the one Archive All works on', () => {
    const docs = [doc({ status: 'complete', type: 'feat' }), doc({ status: 'pending', type: 'complete' })];
    const byStatus = buildGroups(docs, state(), cfg, none);
    expect(byStatus.filter((g) => isCompleteGroup(g, state())).map((g) => g.key)).toEqual(['complete']);
    // A type that happens to be named complete is not the status.
    const byType = buildGroups(docs, state({ group: 'type' }), cfg, none);
    expect(keys(byType)).toContain('complete');
    expect(byType.some((g) => isCompleteGroup(g, state({ group: 'type' })))).toBe(false);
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
