import { describe, expect, it } from 'vitest';
import { docRow, groupRow, statusIcon } from '../src/model/rows';
import { config, doc } from './helpers';

const cfg = config.story;

describe('rows', () => {
  it('row ids are unique across groups', () => {
    const s = doc({ id: '0130-9ob', plans: ['0014-tqk', '0013-r1f'] });
    const a = docRow(s, '0014-tqk', cfg);
    const b = docRow(s, '0013-r1f', cfg);
    expect(a.id).not.toBe(b.id);
    expect(a.id).toBe(`0014-tqk/story/${s.path}`);
  });

  it('two files that share an id get different row ids', () => {
    const a = docRow(doc({ id: '0130-9ob', path: '0130-9ob-feat-a.md' }), 'ready', cfg);
    const b = docRow(doc({ id: '0130-9ob', path: '0130-9ob-feat-a (conflict copy).md' }), 'ready', cfg);
    const c = docRow(doc({ id: '', path: 'no-id.md' }), 'ready', cfg);
    expect(new Set([a.id, b.id, c.id]).size).toBe(3);
  });

  it("description is id, priority label and effort joined by ' · ', skipping empties", () => {
    expect(docRow(doc({ id: '0130-9ob', priority: '3', effort: 'S' }), '__all', cfg).description).toBe('0130-9ob · P3 · S');
    expect(docRow(doc({ id: '0130-9ob', priority: '3', effort: '' }), '__all', cfg).description).toBe('0130-9ob · P3');
  });

  it('label is the title', () => {
    expect(docRow(doc({ title: 'Typed data model' }), '__all', cfg).label).toBe('Typed data model');
  });

  it('tooltip lists title, status, type, priority, effort, tags, milestone, due date, created, updated and, for stories, plans, skipping empty fields', () => {
    const full = docRow(
      doc({
        title: 'Typed data model',
        status: 'in_progress',
        type: 'feat',
        priority: '3',
        effort: 'S',
        tags: ['context', 'templates'],
        milestone: 'beta',
        due_date: '2027-01-31',
        created: '2026-12-15T19:16:20.012Z',
        updated: '2026-12-15T19:18:26.721Z',
        plans: ['0014-tqk', '0013-r1f'],
      }),
      '__all',
      cfg,
    ).tooltip;
    for (const s of [
      'Typed data model',
      'Status: In Progress',
      'Type: Feature',
      'Priority: P3',
      'Effort: S',
      'Tags: context, templates',
      'Milestone: beta',
      'Due: 2027-01-31',
      'Created: 2026-12-15T19:16:20.012Z',
      'Updated: 2026-12-15T19:18:26.721Z',
      'Plans: 0014-tqk, 0013-r1f',
    ]) {
      expect(full).toContain(s);
    }
    const bare = docRow(doc({ effort: '', tags: [], milestone: '', due_date: '', plans: [] }), '__all', cfg).tooltip;
    for (const s of ['Effort:', 'Tags:', 'Milestone:', 'Due:', 'Plans:']) expect(bare).not.toContain(s);
  });

  it('statusIcon maps the defaults and falls back for unknown values', () => {
    expect(statusIcon('complete')).toEqual({ icon: 'pass-filled', color: 'charts.green' });
    expect(statusIcon('in_progress')).toEqual({ icon: 'sync', color: 'charts.yellow' });
    expect(statusIcon('archived')).toEqual({ icon: 'archive', color: 'disabledForeground' });
    expect(statusIcon('parked-forever')).toEqual({ icon: 'question', color: 'foreground' });
    expect(docRow(doc({ status: 'blocked' }), '__all', cfg)).toMatchObject({ icon: 'error', color: 'charts.red' });
  });

  it('groupRow shows the count as description', () => {
    const r = groupRow({ key: 'ready', label: 'Ready', docs: [doc(), doc()] });
    expect(r).toMatchObject({ id: 'group/ready', label: 'Ready', description: '2' });
  });
});
