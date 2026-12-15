// A minimal stand-in for the `vscode` module, enough to activate the
// extension in vitest. Tests drive it through `stub`.
type Fn = (...args: any[]) => any;

export const stub = {
  folders: [] as { name: string; uri: { fsPath: string; scheme: string } }[],
  trusted: true,
  settings: {} as Record<string, unknown>,
  commands: new Map<string, Fn>(),
  views: new Map<string, { provider: any; message?: string; description?: string }>(),
  pick: undefined as undefined | ((items: any[]) => any),
  infos: [] as string[],
  errors: [] as string[],
  opened: [] as string[],
  reset() {
    this.folders = [];
    this.trusted = true;
    this.settings = {};
    this.commands.clear();
    this.views.clear();
    this.pick = undefined;
    this.infos = [];
    this.errors = [];
    this.opened = [];
  },
};

export class EventEmitter<T> {
  private listeners: ((e: T) => void)[] = [];
  event = (l: (e: T) => void) => {
    this.listeners.push(l);
    return { dispose: () => undefined };
  };
  fire(e?: T) {
    for (const l of this.listeners) l(e as T);
  }
  dispose() {}
}

export enum TreeItemCollapsibleState {
  None = 0,
  Collapsed = 1,
  Expanded = 2,
}

export class TreeItem {
  id?: string;
  description?: string;
  tooltip?: string;
  iconPath?: unknown;
  contextValue?: string;
  command?: unknown;
  constructor(
    public label: string,
    public collapsibleState?: TreeItemCollapsibleState,
  ) {}
}

export class ThemeIcon {
  constructor(
    public id: string,
    public color?: ThemeColor,
  ) {}
}

export class ThemeColor {
  constructor(public id: string) {}
}

export class RelativePattern {
  constructor(
    public base: unknown,
    public pattern: string,
  ) {}
}

export const Uri = { file: (p: string) => ({ fsPath: p, scheme: 'file' }) };

const disposable = { dispose: () => undefined };
const noopEvent = () => disposable;

export const window = {
  createOutputChannel: () => ({ appendLine: () => undefined, dispose: () => undefined }),
  createTreeView: (id: string, o: { treeDataProvider: unknown }) => {
    const v = { provider: o.treeDataProvider, message: undefined, description: undefined, dispose: () => undefined };
    stub.views.set(id, v);
    return v;
  },
  showQuickPick: async (items: any[]) => stub.pick?.(items),
  showInformationMessage: async (m: string) => void stub.infos.push(m),
  showErrorMessage: async (m: string) => void stub.errors.push(m),
  withProgress: async (_o: unknown, fn: Fn) => fn(),
};

export const workspace = {
  get workspaceFolders() {
    return stub.folders;
  },
  get isTrusted() {
    return stub.trusted;
  },
  getConfiguration: () => ({
    get: <T>(k: string, d: T) => (k in stub.settings ? (stub.settings[k] as T) : d),
  }),
  createFileSystemWatcher: () => ({
    onDidCreate: noopEvent,
    onDidChange: noopEvent,
    onDidDelete: noopEvent,
    dispose: () => undefined,
  }),
  onDidChangeWorkspaceFolders: noopEvent,
  onDidGrantWorkspaceTrust: noopEvent,
  onDidChangeConfiguration: noopEvent,
};

export const commands = {
  registerCommand: (id: string, fn: Fn) => {
    stub.commands.set(id, fn);
    return disposable;
  },
  executeCommand: async (id: string, ...args: any[]) => {
    if (id === 'vscode.open') stub.opened.push(args[0].fsPath);
  },
};
