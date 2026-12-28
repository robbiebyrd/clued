import * as vscode from 'vscode';
import { ALL, ARCHIVED, buildGroups, isCompleteGroup, type Group } from '../model/group';
import { shownDocs } from '../model/hidden';
import { docRow, groupRow } from '../model/rows';
import type { Doc, Kind, KindConfig, ViewState } from '../model/types';

export type Node =
  | { type: 'group'; group: Group }
  | { type: 'doc'; doc: Doc; groupKey: string }
  | { type: 'error'; message: string };

/** The context value of the one group row that carries Archive All. */
const COMPLETE_GROUP = 'completeGroup';

/** The tree of one kind's documents, grouped and sorted by the view's state. */
export class DocTreeProvider implements vscode.TreeDataProvider<Node>, vscode.Disposable {
  private readonly emitter = new vscode.EventEmitter<Node | undefined | void>();
  readonly onDidChangeTreeData = this.emitter.event;

  private docs: Doc[] = [];
  private cfg: KindConfig | undefined;
  private planTitles = new Map<string, string>();
  private error: string | undefined;
  private session: string | undefined;
  /** What setData last showed, as text, to tell a load that changes nothing. */
  private data: string | undefined;

  constructor(
    readonly kind: Kind,
    public state: ViewState,
    /** The view's refresh command, run by a click on the error row. */
    private readonly refreshCommand: string,
  ) {}

  /** The configuration of this kind, once a load has succeeded. */
  get config(): KindConfig | undefined {
    return this.cfg;
  }

  /** The documents of the last successful load. */
  get documents(): readonly Doc[] {
    return this.docs;
  }

  /** The loaded documents the view lists whatever session is chosen: those whose status and type are not hidden. */
  get listed(): Doc[] {
    return shownDocs(this.docs, this.state);
  }

  /** Shows a load's documents. A load that brings what is shown already redraws nothing. */
  setData(docs: Doc[], cfg: KindConfig, planTitles: Map<string, string>): void {
    const data = JSON.stringify([docs, cfg, [...planTitles]]);
    const same = this.error === undefined && data === this.data;
    this.docs = docs;
    this.cfg = cfg;
    this.planTitles = planTitles;
    this.error = undefined;
    this.data = data;
    if (!same) this.emitter.fire();
  }

  setError(message: string): void {
    this.error = message;
    this.emitter.fire();
  }

  clear(): void {
    this.docs = [];
    this.cfg = undefined;
    this.error = undefined;
    this.data = undefined;
    this.emitter.fire();
  }

  /** Keeps only the documents the session wrote (front matter `sessions`); undefined shows them all. */
  setFilter(sessionId: string | undefined): void {
    if (sessionId === this.session) return;
    this.session = sessionId;
    this.emitter.fire();
  }

  /** Whether the tree shows nothing: no error row, no group and no document. */
  get isEmpty(): boolean {
    return this.getChildren().length === 0;
  }

  /** Whether the tree shows nothing only because every document it would list has a hidden status or type. */
  get allHidden(): boolean {
    return this.isEmpty && this.inSession().length > 0;
  }

  /** The loaded documents the chosen session wrote; all of them when no session is chosen. */
  private inSession(): Doc[] {
    const session = this.session;
    return session === undefined ? this.docs : this.docs.filter((d) => d.sessions.includes(session));
  }

  setState(state: ViewState): void {
    this.state = state;
    this.emitter.fire();
  }

  getChildren(node?: Node): Node[] {
    if (node) {
      return node.type === 'group' ? node.group.docs.map((doc) => ({ type: 'doc', doc, groupKey: node.group.key })) : [];
    }
    if (this.error !== undefined) return [{ type: 'error', message: this.error }];
    if (!this.cfg) return [];
    return buildGroups(this.inSession(), this.state, this.cfg, this.planTitles).flatMap((group): Node[] =>
      group.key === ALL
        ? group.docs.map((doc) => ({ type: 'doc', doc, groupKey: ALL }))
        : [{ type: 'group', group }],
    );
  }

  getTreeItem(node: Node): vscode.TreeItem {
    if (node.type === 'error') {
      const item = new vscode.TreeItem(`Could not load: ${node.message}`, vscode.TreeItemCollapsibleState.None);
      item.id = `error/${this.kind}`;
      item.iconPath = new vscode.ThemeIcon('warning', new vscode.ThemeColor('problemsWarningIcon.foreground'));
      item.tooltip = `${node.message}\n\nClick to retry. Details are in the Clued output channel.`;
      item.contextValue = 'error';
      item.command = { command: this.refreshCommand, title: 'Retry' };
      return item;
    }
    if (node.type === 'group') {
      const row = groupRow(node.group);
      const collapsed = node.group.key === ARCHIVED;
      const item = new vscode.TreeItem(
        row.label,
        collapsed ? vscode.TreeItemCollapsibleState.Collapsed : vscode.TreeItemCollapsibleState.Expanded,
      );
      item.id = row.id;
      item.description = row.description;
      item.tooltip = row.tooltip;
      item.contextValue = isCompleteGroup(node.group, this.state) ? COMPLETE_GROUP : 'group';
      return item;
    }
    const cfg = this.cfg;
    if (!cfg) return new vscode.TreeItem(node.doc.title);
    const row = docRow(node.doc, node.groupKey, cfg);
    const item = new vscode.TreeItem(row.label, vscode.TreeItemCollapsibleState.None);
    item.id = row.id;
    item.description = row.description;
    item.tooltip = row.tooltip;
    item.iconPath = new vscode.ThemeIcon(row.icon, new vscode.ThemeColor(row.color));
    item.contextValue = 'doc';
    item.command = { command: 'clued.open', title: 'Open', arguments: [node] };
    return item;
  }

  dispose(): void {
    this.emitter.dispose();
  }
}
