import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { buildHeader, formatDate, parseFullDoc, type FullDoc, type Lookup } from '../src/preview/header';
import { parseEnvelope } from '../src/model/parse';
import { config } from './helpers';

const stories = parseEnvelope(readFileSync(join(__dirname, 'fixtures', 'story-list.json'), 'utf8')) as {
  path: string;
  frontMatter: Record<string, unknown>;
}[];
const fm9ob = stories.find((s) => s.frontMatter.id === '0130-9ob')!;

const titles: Record<string, string> = {
  'plan:0014-tqk': 'Implement context templates over a fresh context snapshot',
  'plan:0013-r1f': 'Context templates over a fresh context snapshot',
  'story:0130-9ob': 'Typed data model for collected context',
};
const lookup: Lookup = { title: (kind, id) => titles[`${kind}:${id}`] };

const story = (over: Record<string, unknown> = {}): FullDoc => ({
  kind: 'story',
  path: fm9ob.path,
  frontMatter: { ...fm9ob.frontMatter, ...over },
  content: '# Typed data model for collected context\n\nBody.',
});

const fullPlan: FullDoc = {
  kind: 'plan',
  path: '0014-tqk-impl-x.md',
  content: '# P',
  frontMatter: {
    id: '0014-tqk',
    title: 'Implement context templates over a fresh context snapshot',
    type: 'impl',
    status: 'in_progress',
    priority: '2',
    effort: 'XL',
    created: '2026-12-15T19:14:54.085Z',
    updated: '2026-12-16T10:00:00.000Z',
    started: '2026-12-15T20:00:00.000Z',
    completed: '2026-12-17T08:00:00.000Z',
    tags: ['context', 'templates'],
    milestone: 'beta',
    due_date: '2027-01-31',
    planned_start: '2026-12-15',
    planned_end: '2027-01-15',
    assignee: 'github:robbiebyrd',
    order: 0,
    links: {
      repo: { remote: 'https://github.com/robbiebyrd/clued.git', files: ['mind-palace/collect/ctxdata/ctxdata.go'] },
      specs: ['./docs/plans/0013-r1f-dsgn-context-templates.md'],
      stories: [['0130-9ob', 'included'], ['0999-zzz', 'blocks']],
      plans: [['0013-r1f', 'parent']],
      web: { 'pull-request': 'https://github.com/robbiebyrd/clued/pull/73' },
    },
    progress: { '1': { status: 'pending' } },
  },
};

const labels = (rows: { label: string }[]) => rows.map((r) => r.label);

describe('buildHeader', () => {
  it('status uses the configured label and the status icon', () => {
    expect(buildHeader(story(), config.story, lookup).status).toEqual({
      name: 'complete',
      label: 'Complete',
      icon: 'pass-filled',
      color: 'charts.green',
    });
  });

  it('carries id, title and purpose', () => {
    const h = buildHeader(story(), config.story, lookup);
    expect(h).toMatchObject({
      id: '0130-9ob',
      title: 'Typed data model for collected context',
      purpose: 'Templates need values to pick from, not finished text.',
    });
  });

  it('chips are priority with its long label, effort, type label', () => {
    expect(buildHeader(story(), config.story, lookup).chips).toEqual(['P3 Medium', 'Effort S', 'Feature']);
  });

  it("a story's plans row links every linked plan by id and title, with the relation when not included", () => {
    const h = buildHeader(
      story({ links: { plans: [['0014-tqk', 'included', ['1.1']], ['0002-abc', 'depends']] } }),
      config.story,
      lookup,
    );
    const row = h.rows.find((r) => r.label === 'Plans')!;
    expect(row.parts).toEqual([
      { text: '0014-tqk · Implement context templates over a fresh context snapshot', link: { type: 'doc', kind: 'plan', id: '0014-tqk' } },
      { text: '0002-abc (depends)', link: { type: 'doc', kind: 'plan', id: '0002-abc' } },
    ]);
  });

  it("a plan's stories row links its stories", () => {
    const row = buildHeader(fullPlan, config.plan, lookup).rows.find((r) => r.label === 'Stories')!;
    expect(row.parts).toEqual([
      { text: '0130-9ob · Typed data model for collected context', link: { type: 'doc', kind: 'story', id: '0130-9ob' } },
      { text: '0999-zzz (blocks)', link: { type: 'doc', kind: 'story', id: '0999-zzz' } },
    ]);
    const plans = buildHeader(fullPlan, config.plan, lookup).rows.find((r) => r.label === 'Plans')!;
    expect(plans.parts[0]).toEqual({
      text: '0013-r1f · Context templates over a fresh context snapshot (parent)',
      link: { type: 'doc', kind: 'plan', id: '0013-r1f' },
    });
  });

  it('rows appear in order and empty ones are left out', () => {
    expect(labels(buildHeader(fullPlan, config.plan, lookup).rows)).toEqual([
      'Plans',
      'Stories',
      'Tags',
      'Due',
      'Milestone',
      'Planned',
      'Assignee',
      'Created',
      'Updated',
      'Started',
      'Completed',
      'Specs',
      'Files',
      'Web',
    ]);
    const bare: FullDoc = {
      kind: 'story',
      path: 'b.md',
      content: '',
      frontMatter: { id: '0200-bar', title: 'Bare', type: 'task', status: 'pending', priority: '4', created: '2026-12-01T00:00:00.000Z', updated: '2026-12-02T00:00:00.000Z', tags: [], milestone: '', due_date: '' },
    };
    expect(labels(buildHeader(bare, config.story, lookup).rows)).toEqual(['Created', 'Updated']);
  });

  it('progress is never shown', () => {
    const h = buildHeader(fullPlan, config.plan, lookup);
    expect(labels(h.rows)).not.toContain('Progress');
    // the fixture's only progress entry is `{status: 'pending'}`; the plan itself is in_progress
    expect(JSON.stringify(h)).not.toMatch(/pending/);
  });

  it('dates format as 15 Dec 2026', () => {
    expect(formatDate('2026-12-15T19:16:20.012Z')).toBe('15 Dec 2026');
    expect(formatDate('2026-12-15')).toBe('15 Dec 2026');
    expect(formatDate('soon')).toBe('soon');
    const h = buildHeader(fullPlan, config.plan, lookup);
    expect(h.rows.find((r) => r.label === 'Planned')!.parts.map((p) => p.text)).toEqual(['15 Dec 2026 → 15 Jan 2027']);
  });

  it('specs and repository files link as files, web links as urls', () => {
    const rows = buildHeader(fullPlan, config.plan, lookup).rows;
    expect(rows.find((r) => r.label === 'Specs')!.parts).toEqual([
      { text: 'docs/plans/0013-r1f-dsgn-context-templates.md', link: { type: 'file', path: 'docs/plans/0013-r1f-dsgn-context-templates.md' } },
    ]);
    expect(rows.find((r) => r.label === 'Files')!.parts[0]).toEqual({
      text: 'mind-palace/collect/ctxdata/ctxdata.go',
      link: { type: 'file', path: 'mind-palace/collect/ctxdata/ctxdata.go' },
    });
    expect(rows.find((r) => r.label === 'Web')!.parts).toEqual([
      { text: 'pull-request', link: { type: 'url', url: 'https://github.com/robbiebyrd/clued/pull/73' } },
    ]);
  });

  it('values that are not strings are shown as text', () => {
    const h = buildHeader(story({ priority: 3, tags: ['ok', { bad: 1 }] }), config.story, lookup);
    expect(h.chips[0]).toBe('P3 Medium');
    expect(h.rows.find((r) => r.label === 'Tags')!.parts.map((p) => p.text)).toEqual(['ok']);
  });
});

describe('parseFullDoc', () => {
  it('reads kind, path, front matter and content from a get result', () => {
    const d = parseFullDoc({ kind: 'story', path: 'x.md', frontMatter: { id: 'a' }, content: '# A' }, 'story');
    expect(d).toEqual({ kind: 'story', path: 'x.md', frontMatter: { id: 'a' }, content: '# A' });
    expect(parseFullDoc(null, 'plan')).toEqual({ kind: 'plan', path: '', frontMatter: {}, content: '' });
  });
});
