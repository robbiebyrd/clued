import * as vscode from 'vscode';
import { sessionRow, type Session } from '../model/sessions';

export type SessionNode = { type: 'all' } | { type: 'session'; session: Session } | { type: 'error'; message: string };

/** The Sessions view: All sessions, then the repository's sessions newest first. */
export class SessionTreeProvider implements vscode.TreeDataProvider<SessionNode>, vscode.Disposable {
  private readonly emitter = new vscode.EventEmitter<SessionNode | undefined | void>();
  readonly onDidChangeTreeData = this.emitter.event;

  private sessions: Session[] = [];
  private counts = new Map<string, number>();
  private selected: string | undefined;
  private error: string | undefined;
  private where = { root: '', top: '' };

  /** The sessions of the last successful list. */
  get list(): readonly Session[] {
    return this.sessions;
  }

  setData(
    sessions: Session[],
    o: { counts: Map<string, number>; selected: string | undefined; root: string; top: string },
  ): void {
    this.sessions = sessions;
    this.counts = o.counts;
    this.selected = o.selected;
    this.where = { root: o.root, top: o.top };
    this.error = undefined;
    this.emitter.fire();
  }

  setError(message: string): void {
    this.error = message;
    this.emitter.fire();
  }

  clear(): void {
    this.sessions = [];
    this.counts = new Map();
    this.error = undefined;
    this.emitter.fire();
  }

  getChildren(node?: SessionNode): SessionNode[] {
    if (node) return [];
    if (this.error !== undefined) return [{ type: 'error', message: this.error }];
    if (this.sessions.length === 0) return [];
    return [{ type: 'all' }, ...this.sessions.map((session): SessionNode => ({ type: 'session', session }))];
  }

  getTreeItem(node: SessionNode): vscode.TreeItem {
    const select = { command: 'clued.sessions.select', title: 'Show this session', arguments: [node] };
    if (node.type === 'error') {
      const item = new vscode.TreeItem(`Could not list sessions: ${node.message}`, vscode.TreeItemCollapsibleState.None);
      item.id = 'error/sessions';
      item.iconPath = new vscode.ThemeIcon('warning', new vscode.ThemeColor('problemsWarningIcon.foreground'));
      item.tooltip = `${node.message}\n\nClick to retry. Details are in the Clued output channel.`;
      item.contextValue = 'error';
      item.command = { command: 'clued.sessions.refresh', title: 'Retry' };
      return item;
    }
    if (node.type === 'all') {
      const item = new vscode.TreeItem('All sessions', vscode.TreeItemCollapsibleState.None);
      item.id = 'all';
      item.iconPath = new vscode.ThemeIcon(this.selected === undefined ? 'check' : 'list-flat');
      item.tooltip = 'Show every plan and story';
      item.contextValue = 'all';
      item.command = select;
      return item;
    }
    const row = sessionRow(node.session, {
      now: new Date(),
      ...this.where,
      docs: this.counts.get(node.session.id) ?? 0,
      selected: node.session.id === this.selected,
    });
    const item = new vscode.TreeItem(row.label, vscode.TreeItemCollapsibleState.None);
    item.id = row.id;
    item.description = row.description;
    item.tooltip = row.tooltip;
    item.iconPath = new vscode.ThemeIcon(row.icon);
    item.contextValue = 'session';
    item.command = select;
    return item;
  }

  dispose(): void {
    this.emitter.dispose();
  }
}
