import { delimiter, isAbsolute, join } from 'node:path';

export interface Located {
  path: string;
  source: 'setting' | 'workspace' | 'path' | 'pluginData';
}

export interface LocateOptions {
  /**
   * The `clued.binaryPath` setting; empty when unset. It is machine-scoped, so a
   * workspace cannot set it, and only an absolute path is honoured.
   */
  setting: string;
  /** The workspace folder the views read. */
  root: string;
  /** Whether the workspace is trusted; an untrusted one never runs its own scripts. */
  trusted: boolean;
  env: Record<string, string | undefined>;
  home: string;
  exists: (p: string) => boolean;
  platform?: NodeJS.Platform;
}

/**
 * Finds the mind-palace binary: the setting, the workspace's scripts/clued shim
 * (trusted workspaces only), mind-palace on PATH, then the plugin's data directory.
 */
export function locateBinary(o: LocateOptions): Located | undefined {
  const win = (o.platform ?? process.platform) === 'win32';
  const exe = win ? 'mind-palace.exe' : 'mind-palace';

  if (o.setting && isAbsolute(o.setting) && o.exists(o.setting)) return { path: o.setting, source: 'setting' };

  // scripts/clued is a bash script, so it cannot run on Windows.
  if (o.trusted && !win) {
    const shim = join(o.root, 'scripts', 'clued');
    if (o.exists(shim)) return { path: shim, source: 'workspace' };
  }

  for (const dir of (o.env.PATH ?? '').split(delimiter)) {
    if (!dir || !isAbsolute(dir)) continue;
    const p = join(dir, exe);
    if (o.exists(p)) return { path: p, source: 'path' };
  }

  const data = o.env.CLAUDE_PLUGIN_DATA || join(o.home, '.claude', 'plugins', 'data', 'clued');
  const p = join(data, 'bin', exe);
  if (o.exists(p)) return { path: p, source: 'pluginData' };
  return undefined;
}
