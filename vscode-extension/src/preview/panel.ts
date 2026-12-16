import * as vscode from 'vscode';
import { randomBytes } from 'node:crypto';
import { realpathSync } from 'node:fs';
import { join } from 'node:path';
import type { Controller } from '../extension';
import { CliError, toDocs } from '../model/parse';
import type { Kind } from '../model/types';
import { isFile, resolveFile } from '../view/files';
import { buildHeader, parseFullDoc, type Lookup } from './header';
import { resolveImage, resolveLink, type LinkContext } from './links';
import { renderMessage, renderPage, type PageAssets } from './page';

const KINDS: Kind[] = ['plan', 'story'];

interface Shown {
  kind: Kind;
  id: string;
  /** The document's file, once a load found it. */
  file: string | undefined;
}

/** One reused webview panel that shows a plan or story with a formatted header. */
export class PreviewPanel implements vscode.Disposable {
  private panel: vscode.WebviewPanel | undefined;
  private shown: Shown | undefined;
  /** Bumped by every render, so a slow `get` never overwrites a newer one. */
  private seq = 0;
  /**
   * One nonce per panel: a reload that changes nothing then renders the same
   * HTML, and the page is left alone instead of flickering.
   */
  private nonce = '';

  constructor(
    private readonly c: Controller,
    private readonly extensionUri: vscode.Uri,
  ) {}

  get current(): Readonly<Shown> | undefined {
    return this.shown;
  }

  async show(kind: Kind, id: string): Promise<void> {
    // preserveFocus keeps the tree focused, so the keyboard can walk it like Explorer previews.
    if (this.panel) this.panel.reveal(undefined, true);
    else this.panel = this.create(id);
    await this.render(kind, id);
  }

  /** Renders the open document again, after the lists reload. */
  async refresh(): Promise<void> {
    if (this.panel && this.shown) await this.render(this.shown.kind, this.shown.id);
  }

  dispose(): void {
    this.panel?.dispose();
  }

  private create(title: string): vscode.WebviewPanel {
    this.nonce = randomBytes(16).toString('base64');
    const roots = [vscode.Uri.joinPath(this.extensionUri, 'media')];
    // The workspace folder too, so a document's own images can load.
    if (this.c.root) roots.push(this.c.root.uri);
    const panel = vscode.window.createWebviewPanel(
      'clued.preview',
      title,
      { viewColumn: vscode.ViewColumn.Active, preserveFocus: true },
      { enableScripts: true, localResourceRoots: roots },
    );
    panel.onDidDispose(() => {
      if (this.panel === panel) {
        this.panel = undefined;
        this.shown = undefined;
      }
    });
    panel.webview.onDidReceiveMessage((m: unknown) =>
      this.onMessage(m).catch((e: unknown) => this.c.output.appendLine(`Preview message failed: ${e instanceof Error ? e.message : String(e)}`)),
    );
    return panel;
  }

  private assets(webview: vscode.Webview): PageAssets {
    const media = (f: string) => webview.asWebviewUri(vscode.Uri.joinPath(this.extensionUri, 'media', f)).toString();
    return {
      cspSource: webview.cspSource,
      styleUri: media('preview.css'),
      scriptUri: media('preview.js'),
      nonce: this.nonce,
    };
  }

  private async render(kind: Kind, id: string): Promise<void> {
    const seq = ++this.seq;
    const panel = this.panel;
    if (!panel) return;
    const same = this.shown?.kind === kind && this.shown.id === id;
    this.shown = { kind, id, file: same ? this.shown?.file : this.fileOf(kind, id) };

    const ds = this.c.ds;
    const cfg = this.c.config?.[kind];
    const root = this.c.root?.uri.fsPath;
    if (!ds || !cfg || !root) {
      this.setPage(panel, id, renderMessage(`Could not load ${id}`, 'Plans and stories are not loaded yet.', this.assets(panel.webview), true, Boolean(this.shown.file)));
      return;
    }
    try {
      const result = await ds.get(kind, id);
      if (seq !== this.seq || this.panel !== panel) return;
      const doc = parseFullDoc(result, kind);
      const listed = toDocs([result], kind)[0];
      if (listed) this.shown.file = resolveFile(root, cfg.dir, listed, isFile);
      const header = buildHeader(doc, cfg, this.lookup());
      const links = this.linkContext(root);
      const image = (src: string) => {
        const r = resolveImage(src, links);
        if (r.type === 'url') return r.url;
        if (r.type === 'file') return panel.webview.asWebviewUri(vscode.Uri.file(r.path)).toString();
        return undefined;
      };
      this.setPage(panel, `${id} · ${header.title}`, renderPage(header, doc.content, this.assets(panel.webview), { image }));
    } catch (e) {
      if (seq !== this.seq || this.panel !== panel) return;
      const message = e instanceof Error ? e.message : String(e);
      if (e instanceof CliError && e.kind === 'NotFound') {
        this.shown.file = undefined;
        this.setPage(panel, id, renderMessage(`${id} no longer exists`, message, this.assets(panel.webview), true, false));
        return;
      }
      this.setPage(panel, id, renderMessage(`Could not load ${id}`, message, this.assets(panel.webview), true, Boolean(this.shown?.file)));
    }
  }

  private setPage(panel: vscode.WebviewPanel, title: string, html: string): void {
    panel.title = title;
    if (panel.webview.html !== html) panel.webview.html = html;
  }

  /** The file of a loaded document, if the tree has it. */
  private fileOf(kind: Kind, id: string): string | undefined {
    const root = this.c.root?.uri.fsPath;
    const cfg = this.c.providers[kind].config;
    const doc = this.c.providers[kind].documents.find((d) => d.id === id);
    return root && cfg && doc ? resolveFile(root, cfg.dir, doc, isFile) : undefined;
  }

  private lookup(): Lookup {
    return { title: (kind, id) => this.c.providers[kind].documents.find((d) => d.id === id)?.title };
  }

  private linkContext(root: string): LinkContext {
    return {
      root,
      docFile: this.shown?.file ?? join(root, 'index.md'),
      docAt: (path) => {
        for (const kind of KINDS) {
          const cfg = this.c.providers[kind].config;
          if (!cfg) continue;
          const doc = this.c.providers[kind].documents.find((d) => resolveFile(root, cfg.dir, d, isFile) === path);
          if (doc) return { kind, id: doc.id };
        }
        return undefined;
      },
      realpath: (p) => realpathSync.native(p),
    };
  }

  /** Opens the shown document's file in a text editor. */
  async openText(): Promise<void> {
    if (!this.shown) {
      void vscode.window.showInformationMessage('Open a plan or story first.');
      return;
    }
    if (!this.shown.file) {
      void vscode.window.showInformationMessage(`${this.shown.id} has no file to open.`);
      return;
    }
    await this.open(this.shown.file);
  }

  /** Opens a file in an editor, and says so when that fails. */
  private async open(file: string): Promise<void> {
    try {
      await vscode.commands.executeCommand('vscode.open', vscode.Uri.file(file));
    } catch (e) {
      void vscode.window.showErrorMessage(`Could not open ${file}: ${e instanceof Error ? e.message : String(e)}`);
    }
  }

  private async onMessage(m: unknown): Promise<void> {
    if (typeof m !== 'object' || m === null) return;
    const msg = m as { type?: unknown; href?: unknown };
    if (msg.type === 'openText') return this.openText();
    if (msg.type === 'retry') return this.refresh();
    if (msg.type !== 'link' || typeof msg.href !== 'string') return;
    const root = this.c.root?.uri.fsPath;
    if (!root) return;
    const action = resolveLink(msg.href, this.linkContext(root));
    switch (action.type) {
      case 'preview':
        // Only documents the panel has loaded; an id from a hand-written link is not passed to the CLI.
        if (!this.c.providers[action.kind].documents.some((d) => d.id === action.id)) return;
        return this.show(action.kind, action.id);
      case 'openFile':
        return this.open(action.path);
      case 'external':
        try {
          await vscode.env.openExternal(vscode.Uri.parse(action.url));
        } catch (e) {
          void vscode.window.showErrorMessage(`Could not open ${action.url}: ${e instanceof Error ? e.message : String(e)}`);
        }
        return;
    }
  }
}
