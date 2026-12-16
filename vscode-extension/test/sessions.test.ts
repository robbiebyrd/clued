import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { parseEnvelope } from '../src/model/parse';
import { ago, originPattern, parseSessions, sessionRow, type Session } from '../src/model/sessions';

const sessions = parseSessions(parseEnvelope(readFileSync(join(__dirname, 'fixtures', 'session-find.json'), 'utf8')));
const byId = (id: string): Session => {
  const s = sessions.find((x) => x.id === id);
  if (!s) throw new Error(`no ${id}`);
  return s;
};
const now = new Date('2026-12-16T18:10:30.000Z');

describe('parseSessions', () => {
  it('keeps titled or active sessions, newest first', () => {
    expect(sessions.map((s) => s.id)).toEqual([
      '4cdd0fad-8b1a-49a4-8ee3-ab57ae55774f',
      '352f2a42-91c8-4af2-a448-4a4af0bcfac6',
      '77777777-old',
    ]);
    expect(byId('352f2a42-91c8-4af2-a448-4a4af0bcfac6')).toEqual({
      id: '352f2a42-91c8-4af2-a448-4a4af0bcfac6',
      title: 'VSCode stories and plans extension',
      liveState: 'working',
      lastSeen: '2026-12-16T18:07:20.725Z',
      startedAt: '2026-12-15T19:47:31.050Z',
      cwd: '/repo/.worktrees/vscode-extension/vscode-extension',
      model: 'claude-opus-5-5',
      prLink: 'https://github.com/robbiebyrd/clued/pull/73',
      eventCount: 3417,
    });
  });

  it('anything that is not a list gives no sessions', () => {
    expect(parseSessions(null)).toEqual([]);
    expect(parseSessions({ a: 1 })).toEqual([]);
  });
});

describe('originPattern', () => {
  const matches = (origin: string, other: string) => new RegExp(originPattern(origin)).test(other);

  it('matches the same repository in every URL form', () => {
    for (const other of [
      'https://github.com/robbiebyrd/clued',
      'https://github.com/robbiebyrd/clued.git',
      'https://github.com/robbiebyrd/clued/',
      'git@github.com:robbiebyrd/clued.git',
      'ssh://git@github.com/robbiebyrd/clued',
      'ssh://git@github.com:22/robbiebyrd/clued.git',
      'https://user@github.com/robbiebyrd/clued.git',
    ]) {
      expect(matches('https://github.com/robbiebyrd/clued', other), other).toBe(true);
      expect(matches('git@github.com:robbiebyrd/clued.git', other), other).toBe(true);
    }
  });

  it('does not match another repository, owner or host', () => {
    for (const other of [
      'https://github.com/robbiebyrd/clued2',
      'https://github.com/robbiebyrd/clued-cloud',
      'https://github.com/other/clued',
      'https://github.com/x/robbiebyrd/clued',
      'https://gitlab.com/robbiebyrd/clued',
      'https://githubXcom/robbiebyrd/clued',
      'https://evil.example/github.com/robbiebyrd/clued',
    ]) {
      expect(matches('https://github.com/robbiebyrd/clued', other), other).toBe(false);
    }
  });

  it('an origin it cannot read is matched as it is, with an optional .git', () => {
    expect(originPattern('/srv/git/r.git')).toBe('^/srv/git/r(\\.git)?$');
    expect(matches('/srv/git/r.git', '/srv/git/r')).toBe(true);
  });
});

describe('ago', () => {
  it('says now under a minute, then minutes, hours and days', () => {
    expect(ago('2026-12-16T18:10:00.000Z', now)).toBe('now');
    expect(ago('2026-12-16T18:02:30.000Z', now)).toBe('8m');
    expect(ago('2026-12-16T15:10:30.000Z', now)).toBe('3h');
    expect(ago('2026-12-14T18:10:30.000Z', now)).toBe('2d');
    expect(ago('2026-12-16T18:20:00.000Z', now)).toBe('now');
    expect(ago('nonsense', now)).toBe('');
  });
});

describe('sessionRow', () => {
  const o = { now, root: '/repo/.worktrees/vscode-extension', top: '/repo', docs: 0, selected: false };

  it('the label is the title, else the id prefix', () => {
    expect(sessionRow(byId('4cdd0fad-8b1a-49a4-8ee3-ab57ae55774f'), o).label).toBe('Clued local-to-remote plan file linking');
    expect(sessionRow(byId('77777777-old'), o).label).toBe('77777777');
  });

  it('the description is state, age, documents and another folder', () => {
    const mine = byId('352f2a42-91c8-4af2-a448-4a4af0bcfac6');
    expect(sessionRow(mine, { ...o, docs: 3 }).description).toBe('working · 3m · 3 docs');
    expect(sessionRow(mine, { ...o, docs: 1 }).description).toBe('working · 3m · 1 doc');
    expect(sessionRow(mine, o).description).toBe('working · 3m');
    expect(sessionRow(byId('4cdd0fad-8b1a-49a4-8ee3-ab57ae55774f'), o).description).toBe('waiting · now · in repo');
    const other = { ...mine, cwd: '/repo/.worktrees/x' };
    expect(sessionRow(other, o).description).toBe('working · 3m · in .worktrees/x');
  });

  it('the icon follows the live state, and the selected row has a check', () => {
    expect(sessionRow(byId('352f2a42-91c8-4af2-a448-4a4af0bcfac6'), o).icon).toBe('pulse');
    expect(sessionRow(byId('4cdd0fad-8b1a-49a4-8ee3-ab57ae55774f'), o).icon).toBe('bell');
    expect(sessionRow(byId('77777777-old'), o).icon).toBe('circle-outline');
    expect(sessionRow(byId('77777777-old'), { ...o, selected: true }).icon).toBe('check');
  });

  it('the tooltip lists id, times, model, folder and PR', () => {
    const t = sessionRow(byId('352f2a42-91c8-4af2-a448-4a4af0bcfac6'), o).tooltip;
    for (const part of [
      '352f2a42-91c8-4af2-a448-4a4af0bcfac6',
      'Started 15 Dec 2026',
      'Last seen 16 Dec 2026',
      'claude-opus-5-5',
      '/repo/.worktrees/vscode-extension/vscode-extension',
      'https://github.com/robbiebyrd/clued/pull/73',
    ]) {
      expect(t).toContain(part);
    }
  });

  it('row ids are stable per session', () => {
    expect(sessionRow(byId('77777777-old'), o).id).toBe('session/77777777-old');
  });
});
