import { describe, expect, it } from 'vitest';
import { delimiter, join } from 'node:path';
import { locateBinary } from '../src/cli/locate';

const root = '/work/repo';
const home = '/home/u';
const base = { setting: '', root, trusted: true, env: {}, home };
const existsOnly = (...paths: string[]) => (p: string) => paths.includes(p);
const shim = join(root, 'scripts', 'clued');

describe('locateBinary', () => {
  it('the setting wins when the file exists', () => {
    const r = locateBinary({ ...base, setting: '/opt/mp', exists: existsOnly('/opt/mp', shim) });
    expect(r).toEqual({ path: '/opt/mp', source: 'setting' });
  });

  it('a setting that does not exist is skipped', () => {
    const r = locateBinary({ ...base, setting: '/opt/missing', exists: existsOnly(shim) });
    expect(r).toEqual({ path: shim, source: 'workspace' });
  });

  it('a relative setting is ignored, so it cannot name a file inside the workspace', () => {
    const r = locateBinary({ ...base, setting: 'tools/evil', exists: () => true });
    expect(r).toEqual({ path: shim, source: 'workspace' });
  });

  it("the workspace's scripts/clued is used only when trusted", () => {
    expect(locateBinary({ ...base, exists: existsOnly(shim) })).toEqual({ path: shim, source: 'workspace' });
    expect(locateBinary({ ...base, trusted: false, exists: existsOnly(shim) })).toBeUndefined();
  });

  it('untrusted skips scripts/clued and uses PATH', () => {
    const r = locateBinary({
      ...base,
      trusted: false,
      env: { PATH: ['/usr/bin', '/usr/local/bin'].join(delimiter) },
      exists: existsOnly(shim, '/usr/local/bin/mind-palace'),
    });
    expect(r).toEqual({ path: '/usr/local/bin/mind-palace', source: 'path' });
  });

  it('relative PATH entries are skipped, since they would resolve inside the workspace', () => {
    const r = locateBinary({ ...base, trusted: false, env: { PATH: ['.', 'bin', '/b'].join(delimiter) }, exists: () => true });
    expect(r).toEqual({ path: '/b/mind-palace', source: 'path' });
  });

  it('PATH lookup splits on the platform delimiter', () => {
    const r = locateBinary({
      ...base,
      env: { PATH: ['/a', '/b'].join(delimiter) },
      exists: existsOnly('/b/mind-palace'),
    });
    expect(r?.path).toBe('/b/mind-palace');
  });

  it('then $CLAUDE_PLUGIN_DATA/bin/mind-palace, else ~/.claude/plugins/data/clued/bin/mind-palace', () => {
    expect(
      locateBinary({ ...base, env: { CLAUDE_PLUGIN_DATA: '/pd' }, exists: existsOnly('/pd/bin/mind-palace') }),
    ).toEqual({ path: '/pd/bin/mind-palace', source: 'pluginData' });
    const dflt = join(home, '.claude', 'plugins', 'data', 'clued', 'bin', 'mind-palace');
    expect(locateBinary({ ...base, exists: existsOnly(dflt) })).toEqual({ path: dflt, source: 'pluginData' });
  });

  it('nothing found gives undefined', () => {
    expect(locateBinary({ ...base, env: { PATH: '/x' }, exists: () => false })).toBeUndefined();
  });
});
