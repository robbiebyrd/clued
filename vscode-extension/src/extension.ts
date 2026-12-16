import * as vscode from 'vscode';
import { existsSync } from 'node:fs';
import { homedir } from 'node:os';
import { join } from 'node:path';
import { CliDataSource, type DataSource } from './cli/dataSource';
import { locateBinary } from './cli/locate';
import { advanceStatus, type Ui } from './commands/advanceStatus';
import { CliError } from './model/parse';
import { SORT_FIELDS, type Config, type GroupField, type Kind, type SortField, type ViewState } from './model/types';
import { PreviewPanel } from './preview/panel';
import { isFile, resolveFile } from './view/files';
import { DocTreeProvider, type Node } from './view/provider';
import { Refresher } from './view/refresher';
import { groupFields, loadState, saveState } from './view/state';

const VIEW: Record<Kind, string> = { plan: 'plans', story: 'stories' };
const KINDS: Kind[] = ['plan', 'story'];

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

  root: vscode.WorkspaceFolder | undefined;
  ds: DataSource | undefined;
  config: Config | undefined;
  /** Run after every successful load, so an open preview shows the change too. */
  onLoaded: (() => Promise<void>) | undefined;
  private watchers: vscode.Disposable[] = [];
  private watchedDirs = '';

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
    this.refresher = new Refresher(() => this.loadWithProgress());
    this.reset();
  }

  /** Picks the folder and the binary again, then reloads. */
  reset(): void {
    this.root = findRoot();
    this.ds = undefined;
    this.config = undefined;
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

  private async load(): Promise<void> {
    if (!this.root) {
      for (const k of KINDS) {
        this.views[k].message = undefined;
        this.providers[k].clear();
      }
      return;
    }
    if (!this.ds) {
      for (const k of KINDS) {
        this.views[k].message = 'mind-palace was not found. Set clued.binaryPath.';
        this.providers[k].clear();
      }
      return;
    }
    try {
      const config = await this.ds.config();
      const [plans, stories] = await Promise.all([
        this.ds.list('plan', { archived: this.providers.plan.state.showArchived }),
        this.ds.list('story', { archived: this.providers.story.state.showArchived }),
      ]);
      this.config = config;
      const titles = new Map(plans.map((p) => [p.id, p.title]));
      this.providers.plan.setData(plans, config.plan, titles);
      this.providers.story.setData(stories, config.story, titles);
      for (const k of KINDS) this.views[k].message = undefined;
      this.watch(config);
      // Not awaited: a slow or failing preview never holds up or fails the trees.
      this.onLoaded?.().catch((e: unknown) =>
        this.output.appendLine(`Preview refresh failed: ${e instanceof Error ? e.message : String(e)}`),
      );
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      this.output.appendLine(`Load failed: ${message}`);
      if (e instanceof CliError && e.stderr) this.output.appendLine(e.stderr);
      for (const k of KINDS) {
        this.views[k].message = undefined;
        this.providers[k].setError(message);
      }
    }
  }

  /** Watches both kinds' directories and the config files; set up again when the directories change. */
  private watch(config: Config): void {
    const root = this.root;
    if (!root) return;
    const dirs = `${config.plan.dir}\n${config.story.dir}`;
    if (dirs === this.watchedDirs) return;
    this.unwatch();
    this.watchedDirs = dirs;
    const patterns = [
      `${config.plan.dir}/**/*.md`,
      `${config.story.dir}/**/*.md`,
      'mind-palace.config.{yaml,json}',
    ];
    for (const pattern of patterns) {
      const w = vscode.workspace.createFileSystemWatcher(new vscode.RelativePattern(root, pattern));
      const poke = () => this.refresher.request();
      this.watchers.push(w, w.onDidCreate(poke), w.onDidChange(poke), w.onDidDelete(poke));
    }
  }

  private unwatch(): void {
    for (const w of this.watchers) w.dispose();
    this.watchers = [];
    this.watchedDirs = '';
  }

  async update(kind: Kind, change: Partial<ViewState>): Promise<void> {
    const p = this.providers[kind];
    const next = { ...p.state, ...change };
    await saveState(this.context.workspaceState, kind, next);
    p.setState(next);
  }

  dispose(): void {
    this.refresher.dispose();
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
    register(`clued.${v}.toggleArchived`, async () => {
      await c.update(kind, { showArchived: !c.providers[kind].state.showArchived });
      // Archived documents are only listed when asked for, so this one needs the CLI.
      c.refresher.request();
    });
    register(`clued.${v}.refresh`, () => c.refresher.request());
  }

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

  context.subscriptions.push(
    vscode.workspace.onDidChangeWorkspaceFolders(() => c.reset()),
    vscode.workspace.onDidGrantWorkspaceTrust(() => c.reset()),
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration('clued.binaryPath')) c.reset();
    }),
  );
}

export function deactivate(): void {}
