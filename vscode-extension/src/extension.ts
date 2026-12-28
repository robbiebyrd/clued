import * as vscode from 'vscode';
import { existsSync } from 'node:fs';
import { homedir } from 'node:os';
import { join } from 'node:path';
import { CliDataSource, type DataSource } from './cli/dataSource';
import { locateBinary } from './cli/locate';
import { advanceStatus, type Ui } from './commands/advanceStatus';
import { archiveComplete, type ArchiveUi } from './commands/archiveGroup';
import { isCompleteGroup } from './model/group';
import { showsArchived, statusChoices, typeChoices, type HideChoice } from './model/hidden';
import { CliError } from './model/parse';
import type { RepoOrigin, Session } from './model/sessions';
import { SORT_FIELDS, type Config, type GroupField, type Kind, type SortField, type ViewState } from './model/types';
import { PreviewPanel } from './preview/panel';
import { isFile, resolveFile } from './view/files';
import { DocTreeProvider, type Node } from './view/provider';
import { Refresher } from './view/refresher';
import { SessionTreeProvider, type SessionNode } from './view/sessions';
import { groupFields, loadSession, loadState, saveSession, saveState } from './view/state';
import { watchTargets } from './view/watch';

const VIEW: Record<Kind, string> = { plan: 'plans', story: 'stories' };
const NAME: Record<Kind, string> = { plan: 'Plans', story: 'Stories' };
const KINDS: Kind[] = ['plan', 'story'];
const EMPTY: Record<Kind, string> = {
  plan: 'No plans name this session.',
  story: 'No stories name this session.',
};
const ALL_HIDDEN: Record<Kind, string> = {
  plan: 'Every plan here has a status or type that Show/Hide hides.',
  story: 'Every story here has a status or type that Show/Hide hides.',
};

/** An entry of the Show/Hide menu; a part's separator carries neither field nor value. */
type HideItem = vscode.QuickPickItem & { field?: 'status' | 'type'; value?: string };

/** One part of the Show/Hide menu under its separator, the hidden values checked; nothing when it has no value. */
function hidePart(field: 'status' | 'type', title: string, choices: HideChoice[]): HideItem[] {
  if (choices.length === 0) return [];
  return [
    { label: title, kind: vscode.QuickPickItemKind.Separator },
    ...choices.map((c) => ({ label: c.label, picked: c.hidden, field, value: c.name })),
  ];
}
/** How often the Sessions view lists the sessions again while it is visible (live states change). */
export const SESSIONS_REFRESH_MS = 60_000;
/** How often the documents are read again while Plans or Stories is visible, for what no file event tells of. */
export const DOCS_REFRESH_MS = 60_000;

const GROUP_LABELS: Record<GroupField, string> = {
  none: 'None',
  type: 'Type',
  status: 'Status',
  priority: 'Priority',
  effort: 'Effort',
  plan: 'Plan',
};
const SORT_LABELS: Record<SortField, string> = {
  type: 'Type',
  status: 'Status',
  priority: 'Priority',
  effort: 'Effort',
  created: 'Created',
  updated: 'Updated',
  tags: 'Tags',
  milestone: 'Milestone',
  due_date: 'Due date',
  order: 'Order',
};

/** The first workspace folder that holds a mind-palace config or a plans or stories directory. */
function findRoot(): vscode.WorkspaceFolder | undefined {
  const markers = ['mind-palace.config.yaml', 'mind-palace.config.json', join('docs', 'plans'), join('docs', 'stories')];
  return vscode.workspace.workspaceFolders?.find(
    (f) => f.uri.scheme === 'file' && markers.some((m) => existsSync(join(f.uri.fsPath, m))),
  );
}

/** Everything the views need from one workspace folder. */
export class Controller implements vscode.Disposable {
  readonly providers: Record<Kind, DocTreeProvider>;
  readonly views: Record<Kind, vscode.TreeView<Node>>;
  readonly refresher: Refresher;
  readonly output: vscode.OutputChannel;
  readonly sessions: SessionTreeProvider;
  readonly sessionsView: vscode.TreeView<SessionNode>;

  root: vscode.WorkspaceFolder | undefined;
  ds: DataSource | undefined;
  config: Config | undefined;
  /** Run after every successful load, so an open preview shows the change too. */
  onLoaded: (() => Promise<void>) | undefined;
  private watchers: vscode.Disposable[] = [];
  /** The watch targets the watchers were made for, to tell when they change. */
  private watched = '';
  /** The folder's git origin and repository top, looked up once per reset. */
  private repo: RepoOrigin | undefined;
  /** The sessions of the last successful list; undefined until one succeeds, or after a failure. */
  private sessionList: Session[] | undefined;
  /** The session the user chose (kept in workspace state); undefined for all sessions. */
  private selected: string | undefined;
  /** Whether the trees hold the documents of a successful load. */
  private treesLoaded = false;
  private timer: ReturnType<typeof setInterval> | undefined;
  private docsTimer: ReturnType<typeof setInterval> | undefined;
  /** Whether Plans or Stories was visible when the timers were last set. */
  private docsShown = false;
  private readonly subscriptions: vscode.Disposable[] = [];

  constructor(private readonly context: vscode.ExtensionContext) {
    this.output = vscode.window.createOutputChannel('Clued');
    const showArchived = vscode.workspace.getConfiguration('clued').get<boolean>('showArchived', false);
    this.providers = {
      plan: new DocTreeProvider('plan', loadState(context.workspaceState, 'plan', showArchived), 'clued.plans.refresh'),
      story: new DocTreeProvider('story', loadState(context.workspaceState, 'story', showArchived), 'clued.stories.refresh'),
    };
    this.views = {
      plan: vscode.window.createTreeView('clued.plans', { treeDataProvider: this.providers.plan, showCollapseAll: true }),
      story: vscode.window.createTreeView('clued.stories', { treeDataProvider: this.providers.story, showCollapseAll: true }),
    };
    this.sessions = new SessionTreeProvider();
    this.sessionsView = vscode.window.createTreeView('clued.sessions', { treeDataProvider: this.sessions });
    this.selected = loadSession(context.workspaceState);
    this.subscriptions.push(
      this.sessionsView.onDidChangeVisibility(() => this.schedule()),
      ...KINDS.map((k) => this.views[k].onDidChangeVisibility(() => this.schedule())),
    );
    // A background run is the timer's: nobody waits for it, so it shows no progress, and the sessions keep their own timer.
    this.refresher = new Refresher((background) => (background ? this.load(false) : this.loadWithProgress()));
    this.reset();
    this.schedule();
  }

  /**
   * Starts and stops the two timers with what is visible: the sessions are
   * listed again every minute while the Sessions view is, and the documents
   * are read again every minute while Plans or Stories is.
   */
  private schedule(): void {
    if (this.sessionsView.visible && !this.timer) {
      this.timer = setInterval(() => void this.refreshSessions(), SESSIONS_REFRESH_MS);
    } else if (!this.sessionsView.visible && this.timer) {
      clearInterval(this.timer);
      this.timer = undefined;
    }
    const shown = KINDS.some((k) => this.views[k].visible);
    if (shown && !this.docsTimer) {
      this.docsTimer = setInterval(() => this.poll(), DOCS_REFRESH_MS);
    } else if (!shown && this.docsTimer) {
      clearInterval(this.docsTimer);
      this.docsTimer = undefined;
    }
    // What changed while nobody looked shows as soon as somebody does.
    if (shown && !this.docsShown) this.poll();
    this.docsShown = shown;
  }

  /**
   * Reads the documents again in the background: what no file event tells
   * of (a change on the server, an event the system lost, a load that
   * failed). Not while a load is on its way already.
   */
  private poll(): void {
    if (!this.ds || this.refresher.busy) return;
    this.refresher.request(true);
  }

  /** Picks the folder and the binary again, then reloads. */
  reset(): void {
    this.root = findRoot();
    this.ds = undefined;
    this.config = undefined;
    this.repo = undefined;
    this.sessionList = undefined;
    this.treesLoaded = false;
    this.unwatch();
    const multi = (vscode.workspace.workspaceFolders?.length ?? 0) > 1;
    for (const k of KINDS) this.views[k].description = multi ? this.root?.name : undefined;
    if (this.root) {
      const setting = vscode.workspace.getConfiguration('clued').get<string>('binaryPath', '');
      const found = locateBinary({
        setting,
        root: this.root.uri.fsPath,
        trusted: vscode.workspace.isTrusted,
        env: process.env,
        home: homedir(),
        exists: isFile,
      });
      if (found) {
        this.ds = new CliDataSource(found.path, this.root.uri.fsPath);
        // Until the first load settles the trees are empty, and VSCode would
        // show the welcome text that says there is nothing here.
        for (const k of KINDS) this.views[k].message = 'Loading plans and stories…';
        this.output.appendLine(`Using ${found.path} (${found.source}) in ${this.root.uri.fsPath}`);
      }
    }
    this.refresher.request();
  }

  private loadWithProgress(): Promise<void> {
    const load = this.load();
    for (const k of KINDS) {
      void vscode.window.withProgress({ location: { viewId: `clued.${VIEW[k]}` } }, () => load);
    }
    return load;
  }

  /** Reads the configuration and the documents into the trees; without `withSessions` the sessions stay as last listed. */
  private async load(withSessions = true): Promise<void> {
    if (!this.root) {
      for (const k of KINDS) {
        this.views[k].message = undefined;
        this.providers[k].clear();
      }
      this.sessions.clear();
      return;
    }
    if (!this.ds) {
      for (const k of KINDS) {
        this.views[k].message = 'mind-palace was not found. Set clued.binaryPath.';
        this.providers[k].clear();
      }
      this.sessions.clear();
      return;
    }
    // Listed alongside the documents; it never rejects, and its failure only shows in the Sessions view.
    // The trees wait for it only when a session is chosen (they need its filter); otherwise a slow or
    // failing session store must not hold them up.
    const sessions = withSessions ? this.fetchSessions() : Promise.resolve();
    const waitForSessions = withSessions && this.selected !== undefined;
    const later = () => {
      if (!waitForSessions) void sessions.then(() => this.applySessions());
    };
    try {
      const config = await this.ds.config();
      const [plans, stories] = await Promise.all([
        this.ds.list('plan', { archived: showsArchived(this.providers.plan.state) }),
        this.ds.list('story', { archived: showsArchived(this.providers.story.state) }),
      ]);
      if (waitForSessions) await sessions;
      this.config = config;
      const titles = new Map(plans.map((p) => [p.id, p.title]));
      // The filter goes on before the data, so the trees never show everything first.
      for (const k of KINDS) this.providers[k].setFilter(this.filter());
      this.providers.plan.setData(plans, config.plan, titles);
      this.providers.story.setData(stories, config.story, titles);
      this.treesLoaded = true;
      for (const k of KINDS) this.views[k].message = undefined;
      this.applySessions();
      later();
      this.watch(config);
      // Not awaited: a slow or failing preview never holds up or fails the trees.
      this.onLoaded?.().catch((e: unknown) =>
        this.output.appendLine(`Preview refresh failed: ${e instanceof Error ? e.message : String(e)}`),
      );
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      this.output.appendLine(`Load failed: ${message}`);
      if (e instanceof CliError && e.stderr) this.output.appendLine(e.stderr);
      this.treesLoaded = false;
      for (const k of KINDS) {
        this.views[k].message = undefined;
        this.providers[k].setError(message);
      }
      if (waitForSessions) await sessions;
      this.applySessions();
      later();
    }
  }

  /** Lists the repository's sessions; a failure shows in the Sessions view and turns the filter off. */
  private async fetchSessions(): Promise<void> {
    const ds = this.ds;
    if (!ds) return;
    try {
      // git reads the repository's own config, so an untrusted folder is only looked up by its path.
      this.repo ??= vscode.workspace.isTrusted ? await ds.origin() : { top: this.root?.uri.fsPath ?? '' };
      this.sessionList = await ds.sessions(this.repo);
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      this.output.appendLine(`Listing sessions failed: ${message}`);
      if (e instanceof CliError && e.stderr) this.output.appendLine(e.stderr);
      this.sessionList = undefined;
      this.sessions.setError(message);
    }
  }

  /** The Sessions view's refresh: the sessions only, then the filter, counts and descriptions again. */
  async refreshSessions(): Promise<void> {
    await this.fetchSessions();
    this.applySessions();
  }

  /**
   * The session the trees are filtered by: the chosen one while it is
   * listed. A successful list without it forgets the choice; a failed list
   * keeps it but filters nothing.
   */
  private filter(): string | undefined {
    const id = this.selected;
    if (id === undefined || this.sessionList === undefined) return undefined;
    if (this.sessionList.some((s) => s.id === id)) return id;
    this.selected = undefined;
    void saveSession(this.context.workspaceState, undefined);
    return undefined;
  }

  /** Applies the chosen session to both trees, their descriptions and empty messages, and the Sessions rows. */
  private applySessions(): void {
    const filter = this.filter();
    for (const k of KINDS) this.providers[k].setFilter(filter);
    if (this.sessionList && this.root) {
      const counts = new Map<string, number>();
      for (const k of KINDS) {
        for (const d of this.providers[k].listed) {
          for (const id of new Set(d.sessions)) counts.set(id, (counts.get(id) ?? 0) + 1);
        }
      }
      this.sessions.setData(this.sessionList, {
        counts,
        selected: filter,
        root: this.root.uri.fsPath,
        top: this.repo?.top ?? this.root.uri.fsPath,
      });
    }
    const session = filter ? this.sessionList?.find((s) => s.id === filter) : undefined;
    const title = session ? session.title || session.id.slice(0, 8) : undefined;
    const multi = (vscode.workspace.workspaceFolders?.length ?? 0) > 1;
    const description = [multi ? this.root?.name : undefined, title].filter((p) => p).join(' · ');
    for (const k of KINDS) {
      this.views[k].description = description || undefined;
      if (!this.treesLoaded) continue;
      const p = this.providers[k];
      this.views[k].message = p.allHidden ? ALL_HIDDEN[k] : filter && p.isEmpty ? EMPTY[k] : undefined;
    }
  }

  /** Filters the trees to one session, or shows everything for undefined; the choice is kept per workspace. */
  async select(id: string | undefined): Promise<void> {
    this.selected = id;
    await saveSession(this.context.workspaceState, id);
    this.applySessions();
  }

  /** Watches both kinds' directories and the config files; set up again when what to watch changes. */
  private watch(config: Config): void {
    const root = this.root;
    if (!root) return;
    const targets = watchTargets(root.uri.fsPath, config);
    const key = JSON.stringify(targets);
    if (key === this.watched) return;
    this.unwatch();
    this.watched = key;
    for (const t of targets) {
      // The folder itself where it is the base, so the watcher VSCode already has on it serves the pattern.
      const base = t.base === root.uri.fsPath ? root : vscode.Uri.file(t.base);
      const w = vscode.workspace.createFileSystemWatcher(new vscode.RelativePattern(base, t.pattern));
      const poke = () => this.refresher.request();
      this.watchers.push(w, w.onDidCreate(poke), w.onDidChange(poke), w.onDidDelete(poke));
    }
  }

  private unwatch(): void {
    for (const w of this.watchers) w.dispose();
    this.watchers = [];
    this.watched = '';
  }

  async update(kind: Kind, change: Partial<ViewState>): Promise<void> {
    const p = this.providers[kind];
    const next = { ...p.state, ...change };
    await saveState(this.context.workspaceState, kind, next);
    p.setState(next);
    this.applySessions();
  }

  dispose(): void {
    this.refresher.dispose();
    if (this.timer) clearInterval(this.timer);
    this.timer = undefined;
    if (this.docsTimer) clearInterval(this.docsTimer);
    this.docsTimer = undefined;
    for (const s of this.subscriptions) s.dispose();
    this.sessionsView.dispose();
    this.sessions.dispose();
    this.unwatch();
    for (const k of KINDS) {
      this.views[k].dispose();
      this.providers[k].dispose();
    }
    this.output.dispose();
  }
}

export function activate(context: vscode.ExtensionContext): void {
  const c = new Controller(context);
  context.subscriptions.push(c);

  const register = (id: string, fn: (...args: never[]) => unknown) =>
    context.subscriptions.push(vscode.commands.registerCommand(id, fn));

  for (const kind of KINDS) {
    const v = VIEW[kind];
    register(`clued.${v}.groupBy`, async () => {
      const current = c.providers[kind].state.group;
      const pick = await vscode.window.showQuickPick(
        groupFields(kind).map((g) => ({ label: `${g === current ? '$(check) ' : ''}${GROUP_LABELS[g]}`, value: g })),
        { placeHolder: 'Group by' },
      );
      if (pick) await c.update(kind, { group: pick.value });
    });
    register(`clued.${v}.sortBy`, async () => {
      const current = c.providers[kind].state.sort;
      const pick = await vscode.window.showQuickPick(
        SORT_FIELDS.map((s) => ({ label: `${s === current ? '$(check) ' : ''}${SORT_LABELS[s]}`, value: s })),
        { placeHolder: 'Sort by' },
      );
      if (pick) await c.update(kind, { sort: pick.value });
    });
    register(`clued.${v}.reverseSort`, async () => {
      await c.update(kind, { direction: c.providers[kind].state.direction === 'asc' ? 'desc' : 'asc' });
    });
    register(`clued.${v}.showHide`, async () => {
      const p = c.providers[kind];
      const before = p.state;
      const picks = await vscode.window.showQuickPick<HideItem>(
        [
          ...hidePart('status', 'Status', statusChoices(p.config?.statuses ?? [], p.documents, before.hiddenStatuses)),
          ...hidePart('type', 'Type', typeChoices(p.config?.types ?? [], p.documents, before.hiddenTypes)),
        ],
        { canPickMany: true, title: `Show/Hide ${NAME[kind]}`, placeHolder: 'Check the statuses and types to hide' },
      );
      if (!picks) return;
      const checked = (field: HideItem['field']) =>
        picks.flatMap((i) => (i.field === field && i.value !== undefined ? [i.value] : []));
      const change = { hiddenStatuses: checked('status'), hiddenTypes: checked('type') };
      await c.update(kind, change);
      // Archived documents are only listed when asked for, so only that change needs the CLI.
      if (showsArchived(before) !== showsArchived(change)) c.refresher.request();
    });
    register(`clued.${v}.refresh`, () => c.refresher.request());
  }

  register('clued.sessions.refresh', () => c.refreshSessions());
  register('clued.sessions.select', (node?: SessionNode) =>
    c.select(node?.type === 'session' ? node.session.id : undefined),
  );

  const preview = new PreviewPanel(c, context.extensionUri);
  context.subscriptions.push(preview);
  c.onLoaded = () => preview.refresh();

  register('clued.open', async (node: Node) => {
    if (node?.type !== 'doc') return;
    await preview.show(node.doc.kind, node.doc.id);
  });

  // From a row's inline button, or with no argument from the preview's title bar.
  register('clued.openText', async (node?: Node) => {
    if (node === undefined) return preview.openText();
    if (node.type !== 'doc' || !c.root) return;
    const cfg = c.providers[node.doc.kind].config;
    if (!cfg) return;
    const file = resolveFile(c.root.uri.fsPath, cfg.dir, node.doc, isFile);
    await vscode.commands.executeCommand('vscode.open', vscode.Uri.file(file));
  });

  const inFlight = new Set<string>();
  const ui: Ui = {
    pick: async (items, placeholder) => (await vscode.window.showQuickPick(items, { placeHolder: placeholder }))?.value,
    info: (m) => void vscode.window.showInformationMessage(m),
    error: (m) => void vscode.window.showErrorMessage(m),
  };
  register('clued.advanceStatus', async (node: Node) => {
    if (node?.type !== 'doc') return;
    if (!vscode.workspace.isTrusted) {
      ui.info('Status changes are disabled in an untrusted workspace.');
      return;
    }
    const ds = c.ds;
    const cfg = c.providers[node.doc.kind].config;
    if (!ds || !cfg) return;
    const refresh = async () => {
      c.refresher.request();
      await c.refresher.idle();
    };
    await vscode.window.withProgress({ location: { viewId: `clued.${VIEW[node.doc.kind]}` } }, () =>
      advanceStatus(node.doc, ds, cfg, ui, inFlight, refresh),
    );
  });

  const archiveUi: ArchiveUi = {
    confirm: async (message, detail, action) =>
      (await vscode.window.showWarningMessage(message, { modal: true, detail }, action)) === action,
    info: ui.info,
    error: ui.error,
    progress: (title, total, work) =>
      vscode.window.withProgress(
        { location: vscode.ProgressLocation.Notification, title, cancellable: true },
        (progress, token) => {
          let done = 0;
          const step = () => progress.report({ increment: 100 / total, message: `${++done} of ${total}` });
          return work(step, () => token.isCancellationRequested);
        },
      ),
  };
  // From the inline button of the Complete group, in a section grouped by status.
  register('clued.archiveComplete', async (node?: Node) => {
    const kind = node?.type === 'group' ? node.group.docs[0]?.kind : undefined;
    if (node?.type !== 'group' || !kind || !isCompleteGroup(node.group, c.providers[kind].state)) return;
    if (!vscode.workspace.isTrusted) {
      ui.info('Status changes are disabled in an untrusted workspace.');
      return;
    }
    const ds = c.ds;
    if (!ds) return;
    const refresh = async () => {
      c.refresher.request();
      await c.refresher.idle();
    };
    await vscode.window.withProgress({ location: { viewId: `clued.${VIEW[kind]}` } }, () =>
      archiveComplete(kind, node.group.docs, ds, archiveUi, inFlight, refresh),
    );
  });

  context.subscriptions.push(
    vscode.workspace.onDidChangeWorkspaceFolders(() => c.reset()),
    vscode.workspace.onDidGrantWorkspaceTrust(() => c.reset()),
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration('clued.binaryPath')) c.reset();
    }),
  );
}

export function deactivate(): void {}
