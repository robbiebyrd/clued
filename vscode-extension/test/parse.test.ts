import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { CliError, parseConfig, parseEnvelope, toDocs } from '../src/model/parse';

const fixture = (name: string) => readFileSync(join(__dirname, 'fixtures', name), 'utf8');

describe('parseEnvelope', () => {
  it('parseEnvelope returns result on ok:true', () => {
    expect(parseEnvelope('{"ok":true,"result":[1,2]}')).toEqual([1, 2]);
  });

  it("parseEnvelope throws CliError kind 'NotFound' with the envelope message on ok:false", () => {
    const out = '{"error":{"kind":"NotFound","message":"\\"x\\" is neither a story id nor a story file name"},"ok":false}';
    let err: unknown;
    try {
      parseEnvelope(out);
    } catch (e) {
      err = e;
    }
    expect(err).toBeInstanceOf(CliError);
    expect((err as CliError).kind).toBe('NotFound');
    expect((err as CliError).message).toBe('"x" is neither a story id nor a story file name');
  });

  it("parseEnvelope throws CliError kind 'BadOutput' on non-JSON", () => {
    expect(() => parseEnvelope('downloading mind-palace...')).toThrowError(
      expect.objectContaining({ kind: 'BadOutput' }),
    );
  });
});

describe('toDocs', () => {
  const stories = toDocs(parseEnvelope(fixture('story-list.json')), 'story');
  const byId = (id: string) => {
    const d = stories.find((s) => s.id === id);
    if (!d) throw new Error(`no ${id}`);
    return d;
  };

  it('toDocs reads sessions, missing gives []', () => {
    const docs = toDocs(
      [
        { path: 'a.md', frontMatter: { id: '0001-aaa', sessions: ['352f2a42-91c8-4af2-a448-4a4af0bcfac6', 7] } },
        { path: 'b.md', frontMatter: { id: '0002-bbb', sessions: 'x' } },
        { path: 'c.md', frontMatter: { id: '0003-ccc' } },
      ],
      'plan',
    );
    expect(docs.map((d) => d.sessions)).toEqual([['352f2a42-91c8-4af2-a448-4a4af0bcfac6'], [], []]);
  });

  it('toDocs fills defaults', () => {
    const bare = byId('0200-bar');
    expect(bare).toMatchObject({ kind: 'story', effort: '', tags: [], plans: [], order: 0, milestone: '', due_date: '' });
    expect(bare.path).toBe('0200-bar-task-a-bare-story.md');
  });

  it('toDocs keeps only included plan links', () => {
    const docs = toDocs(
      [
        {
          kind: 'story',
          path: 'x.md',
          frontMatter: {
            id: '0300-abc',
            title: 'T',
            type: 'feat',
            status: 'ready',
            priority: '3',
            links: { plans: [['0014-tqk', 'included', ['1.1']], ['0013-r1f', 'included'], ['0002-abc', 'depends']] },
          },
        },
      ],
      'story',
    );
    expect(docs[0]?.plans).toEqual(['0014-tqk', '0013-r1f']);
    expect(byId('0201-dep').plans).toEqual([]);
  });

  it('toDocs keeps the raw front matter for the preview', () => {
    expect(byId('0130-9ob').frontMatter?.purpose).toBe('Templates need values to pick from, not finished text.');
  });

  it('toDocs reads every front matter field', () => {
    expect(byId('0130-9ob')).toMatchObject({
      id: '0130-9ob',
      title: 'Typed data model for collected context',
      type: 'feat',
      priority: '3',
      effort: 'S',
      order: 1,
      tags: ['context', 'templates'],
      created: '2026-12-15T19:16:20.012Z',
    });
  });
});

describe('parseConfig', () => {
  it('parseConfig reads order and labels', () => {
    const cfg = parseConfig(parseEnvelope(fixture('config.json')));
    expect(cfg.story.statuses[3]).toEqual({ name: 'in_progress', label: 'In Progress' });
    expect(cfg.plan.priorities[2]).toEqual({ name: '2', label: 'P2', long: 'High' });
    expect(cfg.story.types[0]).toEqual({ name: 'bugs', label: 'Bug' });
    expect(cfg.plan.efforts[0]).toEqual({ name: 'XS', label: 'XS' });
    expect(cfg.story.efforts[0]).toEqual({ name: 'XS', label: 'XS' });
    expect(cfg.plan.priorities[3]?.long).toBe('Medium');
    expect(cfg.plan.dir).toBe('docs/plans');
    expect(cfg.story.dir).toBe('docs/stories');
  });
});
