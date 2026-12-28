// A minimal stand-in for the `vscode` module, enough to activate the
// extension in vitest. Tests drive it through `stub`.
import { join } from 'node:path';

type Fn = (...args: any[]) => any;

const panelOf = new WeakMap<object, FakePanel>();

/** A webview panel that records what the extension does with it. */
export class FakePanel {
  title: string;
  /** The tab icon the extension set, if any. */
  iconPath: unknown = undefined;
  revealed = 0;
  disposed = false;
  private messageListeners: Fn[] = [];
  private disposeListeners: Fn[] = [];
  /** How many times the extension assigned webview.html. */
  htmlSets = 0;
  webview = {
    _html: '',
    get html() {
      return this._html;
    },
    set html(v: string) {
      this._html = v;
      panelOf.get(this)!.htmlSets += 1;
    },
    cspSource: 'vscode-webview://test',
    asWebviewUri: (u: { fsPath: string }) => ({ toString: () => `vscode-webview://test${u.fsPath}` }),
    /** Messages the extension posted to the page. */
    posted: [] as any[],
    postMessage: async (m: unknown) => {
      panelOf.get(this.webview)!.webview.posted.push(m);
      return true;
    },
    onDidReceiveMessage: (l: Fn) => {
      this.messageListeners.push(l);
      return { dispose: () => undefined };
    },
  };
  constructor(
    public viewType: string,
    title: string,
    public showOptions: any,
    public options: any,
  ) {
    this.title = title;
    panelOf.set(this.webview, this);
  }
  /** What the page shows now: the last in-place render, else the html it loaded. */
  get content(): string {
    const renders = this.webview.posted.filter((m) => m?.type === 'render');
    return renders.length ? renders[renders.length - 1].body : this.webview.html;
  }
  lastReveal: unknown[] = [];
  reveal(...args: unknown[]) {
    this.revealed += 1;
    this.lastReveal = args;
  }
  onDidDispose(l: Fn) {
    this.disposeListeners.push(l);
    return { dispose: () => undefined };
  }
  dispose() {
    if (this.disposed) return;
    this.disposed = true;
    for (const l of this.disposeListeners) l();
  }
  /** Posts a message as the page would, and waits for the handlers. */
  async send(message: unknown) {
    await Promise.all(this.messageListeners.map((l) => l(message)));
  }
}

export const stub = {
  folders: [] as { name: string; uri: { fsPath: string; scheme: string } }[],
  trusted: true,
  settings: {} as Record<string, unknown>,
  commands: new Map<string, Fn>(),
  views: new Map<string, { provider: any; message?: string; description?: string; visible: boolean; visibility: Fn[] }>(),
  /** Shows or hides a view, as the user collapsing its section would. */
  setVisible(id: string, visible: boolean) {
    const v = this.views.get(id)!;
    v.visible = visible;
    for (const l of v.visibility) l({ visible });
  },
  /** Answers a quick pick: one item, or with canPickMany the checked items; undefined dismisses it. */
  pick: undefined as undefined | ((items: any[], options?: any) => any),
  /** Answers a modal warning: the action to choose of `actions`, or undefined to dismiss it. */
  confirm: undefined as undefined | ((message: string, options: any, actions: string[]) => string | undefined),
  /** Whether a progress that can be cancelled reports that the user cancelled it. */
  cancelled: false,
  infos: [] as string[],
  errors: [] as string[],
  opened: [] as string[],
  /** When set, vscode.open rejects, as it does for a file that cannot be opened. */
  failOpen: false,
  panels: [] as FakePanel[],
  external: [] as string[],
  reset() {
    this.folders = [];
    this.trusted = true;
    this.settings = {};
    this.commands.clear();
    this.views.clear();
    this.pick = undefined;
    this.confirm = undefined;
    this.cancelled = false;
    this.infos = [];
    this.errors = [];
    this.opened = [];
    this.failOpen = false;
    this.panels = [];
    this.external = [];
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

export enum ViewColumn {
  Active = -1,
  One = 1,
}

export enum QuickPickItemKind {
  Separator = -1,
  Default = 0,
}

export enum ProgressLocation {
  SourceControl = 1,
  Window = 10,
  Notification = 15,
}

const fileUri = (p: string) => ({ fsPath: p, scheme: 'file', toString: () => `file://${p}` });
export const Uri = {
  file: fileUri,
  joinPath: (base: { fsPath: string }, ...parts: string[]) => fileUri(join(base.fsPath, ...parts)),
  parse: (s: string) => ({ scheme: s.split(':')[0], toString: () => s }),
};

export const env = {
  openExternal: async (u: { toString(): string }) => {
    stub.external.push(u.toString());
    return true;
  },
};

const disposable = { dispose: () => undefined };
const noopEvent = () => disposable;

export const window = {
  createOutputChannel: () => ({ appendLine: () => undefined, dispose: () => undefined }),
  createTreeView: (id: string, o: { treeDataProvider: unknown }) => {
    const visibility: Fn[] = [];
    const v = {
      provider: o.treeDataProvider,
      message: undefined,
      description: undefined,
      visible: true,
      visibility,
      onDidChangeVisibility: (l: Fn) => {
        visibility.push(l);
        return disposable;
      },
      dispose: () => undefined,
    };
    stub.views.set(id, v);
    return v;
  },
  showQuickPick: async (items: any[], options?: any) => stub.pick?.(items, options),
  showInformationMessage: async (m: string) => void stub.infos.push(m),
  showErrorMessage: async (m: string) => void stub.errors.push(m),
  showWarningMessage: async (m: string, o: unknown, ...actions: string[]) => stub.confirm?.(m, o, actions),
  withProgress: async (_o: unknown, fn: Fn) =>
    fn({ report: () => undefined }, { get isCancellationRequested() { return stub.cancelled; } }),
  createWebviewPanel: (viewType: string, title: string, showOptions: unknown, options: unknown) => {
    const p = new FakePanel(viewType, title, showOptions, options);
    stub.panels.push(p);
    return p;
  },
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
    if (id === 'vscode.open') {
      if (stub.failOpen) throw new Error('cannot open');
      stub.opened.push(args[0].fsPath);
    }
  },
};
