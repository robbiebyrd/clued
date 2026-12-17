import { describe, expect, it } from 'vitest';
import { sortDocs } from '../src/model/sort';
import { config, doc, ids } from './helpers';

const cfg = config.story;
const field = <K extends keyof ReturnType<typeof doc>>(docs: ReturnType<typeof doc>[], k: K) => docs.map((d) => d[k]);

describe('sortDocs', () => {
  it('status follows the configured order', () => {
    const order = ['pending', 'validated', 'ready', 'in_progress', 'complete', 'blocked', 'rejected', 'archived'];
    const docs = [...order].reverse().map((status) => doc({ status }));
    expect(field(sortDocs(docs, 'status', 'asc', cfg), 'status')).toEqual(order);
  });

  it('priority asc and desc', () => {
    const docs = ['3', '0', '5', '1'].map((priority) => doc({ priority }));
    expect(field(sortDocs(docs, 'priority', 'asc', cfg), 'priority')).toEqual(['0', '1', '3', '5']);
    expect(field(sortDocs(docs, 'priority', 'desc', cfg), 'priority')).toEqual(['5', '3', '1', '0']);
  });

  it('effort XS<S<M<L<XL', () => {
    const docs = ['L', 'XS', 'XL', 'M', 'S'].map((effort) => doc({ effort }));
    expect(field(sortDocs(docs, 'effort', 'asc', cfg), 'effort')).toEqual(['XS', 'S', 'M', 'L', 'XL']);
  });

  it('empty values sort last in both directions', () => {
    for (const dir of ['asc', 'desc'] as const) {
      expect(field(sortDocs([doc({ effort: '' }), doc({ effort: 'S' }), doc({ effort: 'L' })], 'effort', dir, cfg), 'effort').at(-1)).toBe('');
      expect(field(sortDocs([doc({ milestone: '' }), doc({ milestone: 'b' }), doc({ milestone: 'a' })], 'milestone', dir, cfg), 'milestone').at(-1)).toBe('');
      expect(field(sortDocs([doc({ due_date: '' }), doc({ due_date: '2027-01-01' }), doc({ due_date: '2026-01-01' })], 'due_date', dir, cfg), 'due_date').at(-1)).toBe('');
      expect(field(sortDocs([doc({ tags: [] }), doc({ tags: ['a'] }), doc({ tags: ['b'] })], 'tags', dir, cfg), 'tags').at(-1)).toEqual([]);
    }
    expect(field(sortDocs([doc({ milestone: '' }), doc({ milestone: 'b' }), doc({ milestone: 'a' })], 'milestone', 'desc', cfg), 'milestone')).toEqual(['b', 'a', '']);
  });

  it('unknown values follow the known ones alphabetically', () => {
    const docs = [doc({ status: 'zeta' }), doc({ status: 'archived' }), doc({ status: 'alpha' }), doc({ status: 'pending' })];
    expect(field(sortDocs(docs, 'status', 'asc', cfg), 'status')).toEqual(['pending', 'archived', 'alpha', 'zeta']);
  });

  it('tags compare by first tag then the joined list', () => {
    const docs = [doc({ tags: ['b'] }), doc({ tags: ['a', 'b'] }), doc({ tags: ['a'] })];
    expect(field(sortDocs(docs, 'tags', 'asc', cfg), 'tags')).toEqual([['a'], ['a', 'b'], ['b']]);
  });

  it('created and updated compare as ISO strings', () => {
    const docs = [doc({ created: '2026-12-15T19:16:20.012Z' }), doc({ created: '2026-10-01T00:00:00.000Z' })];
    expect(field(sortDocs(docs, 'created', 'asc', cfg), 'created')).toEqual(['2026-10-01T00:00:00.000Z', '2026-12-15T19:16:20.012Z']);
    const up = [doc({ updated: '2026-01-02T00:00:00.000Z' }), doc({ updated: '2026-01-01T00:00:00.000Z' })];
    expect(field(sortDocs(up, 'updated', 'desc', cfg), 'updated')).toEqual(['2026-01-02T00:00:00.000Z', '2026-01-01T00:00:00.000Z']);
  });

  it('order is numeric', () => {
    const docs = [doc({ order: 10 }), doc({ order: 2 })];
    expect(field(sortDocs(docs, 'order', 'asc', cfg), 'order')).toEqual([2, 10]);
  });

  it('ties break by id ascending in both directions', () => {
    const docs = [doc({ id: '0003-c' }), doc({ id: '0001-a' }), doc({ id: '0002-b' })];
    expect(ids(sortDocs(docs, 'priority', 'asc', cfg))).toEqual(['0001-a', '0002-b', '0003-c']);
    expect(ids(sortDocs(docs, 'priority', 'desc', cfg))).toEqual(['0001-a', '0002-b', '0003-c']);
  });

  it('does not change its input', () => {
    const docs = [doc({ order: 2 }), doc({ order: 1 })];
    const before = ids(docs);
    sortDocs(docs, 'order', 'asc', cfg);
    expect(ids(docs)).toEqual(before);
  });
});
