import * as vscode from 'vscode';
import { randomBytes } from 'node:crypto';
import { readFileSync, realpathSync } from 'node:fs';
import { join } from 'node:path';
import type { DataSource } from '../cli/dataSource';
import type { Controller } from '../extension';
import { CliError, toDocs } from '../model/parse';
import type { Kind, KindConfig } from '../model/types';
import { isFile, resolveFile } from '../view/files';
import { buildHeader, parseFullDoc, type FullDoc, type Lookup } from './header';
import { resolveImage, resolveLink, type LinkContext } from './links';
import { scanCheckboxes } from './checkboxes';
import { messageBody, pageBody, pageTitle, shell, type PageAssets } from './page';
import { stripFrontMatter } from './source';

const KINDS: Kind[] = ['plan', 'story'];

/** A plan or story file's Markdown body, or undefined when it cannot be read. */
function readBody(file: string): string | undefined {
  try {
    return stripFrontMatter(readFileSync(file, 'utf8'));
  } catch {
    return undefined;
  }
}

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
  /** The panel whose page has loaded, and what it shows now. */
  private loaded: vscode.WebviewPanel | undefined;
  private body = '';
  private pageTitle = '';
  /**
   * What the page shows with clickable checkboxes: set only for a body built
   * from the store's own copy (the `get` result) in a trusted workspace, so a
   * click never acts on a stale file or a page still loading.
   */
  private checkable: Shown | undefined;
  /** How many checkboxes the checkable page's document has: sent with a click as a guard. */
  private checkboxCount = 0;
  /**
   * The checkbox saves, one after the other: each rewrites the whole
   * document, so two at once could lose one of the ticks.
   */
  private saving: Promise<void> = Promise.resolve();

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
      // Kept while hidden, so a document swapped in while the tab is in the
      // background is not lost.
      { enableScripts: true, retainContextWhenHidden: true, localResourceRoots: roots },
    );
    panel.iconPath = {
      light: vscode.Uri.joinPath(this.extensionUri, 'media', 'tab-light.png'),
      dark: vscode.Uri.joinPath(this.extensionUri, 'media', 'tab-dark.png'),
    };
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
    // A reload of a page that already shows the store's copy keeps it on
    // screen, boxes enabled, until the new copy arrives.
    const current = same && this.checkable !== undefined && this.checkable === this.shown;
    this.shown = { kind, id, file: same ? this.shown?.file : this.fileOf(kind, id) };
    const shown = this.shown;
    if (current) this.checkable = shown;

    const cfg = this.c.config?.[kind];
    const root = this.c.root?.uri.fsPath;
    if (!cfg || !root) {
      this.setPage(panel, id, messageBody(`Could not load ${id}`, 'Plans and stories are not loaded yet.', true, Boolean(shown.file)));
      return;
    }

    // At once, from what is already here: the header from the front matter
    // the tree listed, the body from the file on disk, or a loading line.
    const listed = this.c.providers[kind].documents.find((d) => d.id === id);
    let early = current;
    if (current) {
      // Already on screen.
    } else if (listed?.frontMatter) {
      const content = shown.file ? readBody(shown.file) : undefined;
      const doc: FullDoc = { kind, path: listed.path, frontMatter: listed.frontMatter, content: content ?? '' };
      this.showDoc(panel, doc, cfg, root, content === undefined, false);
      early = content !== undefined;
    } else {
      this.setPage(panel, id, messageBody(`Loading ${id}…`, '', false, false));
    }

    // Then the store's own version, which can be newer than this checkout's
    // file in remote mode; it is swapped in only when it differs.
    const ds = this.c.ds;
    if (!ds) {
      if (!early) this.setPage(panel, id, messageBody(`Could not load ${id}`, 'mind-palace was not found.', true, Boolean(shown.file)));
      return;
    }
    try {
      const result = await ds.get(kind, id);
      if (seq !== this.seq || this.panel !== panel) return;
      const got = toDocs([result], kind)[0];
      if (got) shown.file = resolveFile(root, cfg.dir, got, isFile);
      this.showDoc(panel, parseFullDoc(result, kind), cfg, root, false, vscode.workspace.isTrusted);
    } catch (e) {
      if (seq !== this.seq || this.panel !== panel) return;
      const message = e instanceof Error ? e.message : String(e);
      if (early && !(e instanceof CliError && e.kind === 'NotFound')) {
        // The file is already on screen; a failed check is only logged.
        this.c.output.appendLine(`Preview of ${id}: ${message}`);
        return;
      }
      if (e instanceof CliError && e.kind === 'NotFound') {
        shown.file = undefined;
        this.setPage(panel, id, messageBody(`${id} no longer exists`, message, true, false));
        return;
      }
      this.setPage(panel, id, messageBody(`Could not load ${id}`, message, true, Boolean(shown.file)));
    }
  }

  private showDoc(panel: vscode.WebviewPanel, doc: FullDoc, cfg: KindConfig, root: string, loading: boolean, checkboxes: boolean): void {
    const header = buildHeader(doc, cfg, this.lookup());
    const links = this.linkContext(root);
    const image = (src: string) => {
      const r = resolveImage(src, links);
      if (r.type === 'url') return r.url;
      if (r.type === 'file') return panel.webview.asWebviewUri(vscode.Uri.file(r.path)).toString();
      return undefined;
    };
    this.setPage(panel, pageTitle(header), pageBody(header, doc.content, { image, loading, checkboxes }), checkboxes ? this.shown : undefined);
    if (checkboxes) this.checkboxCount = scanCheckboxes(doc.content).length;
  }

  /**
   * Shows a page body. The first one loads the page; later ones are swapped
   * into it in place, so moving between documents never reloads the webview.
   */
  private setPage(panel: vscode.WebviewPanel, title: string, body: string, checkable?: Shown): void {
    panel.title = title;
    this.checkable = checkable;
    if (this.loaded !== panel) {
      this.loaded = panel;
      this.body = body;
      this.pageTitle = title;
      panel.webview.html = shell(title, body, this.assets(panel.webview));
      return;
    }
    if (body === this.body && title === this.pageTitle) return;
    this.body = body;
    this.pageTitle = title;
    void panel.webview.postMessage({ type: 'render', title, body });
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

  /**
   * A click on a checkbox of the page. The page has disabled the box; it is
   * enabled again by the re-render that follows a save, or by checkboxFailed.
   */
  private async saveCheckbox(m: { index?: unknown; checked?: unknown; text?: unknown }): Promise<void> {
    const { index, checked, text } = m;
    if (typeof index !== 'number' || !Number.isInteger(index) || index < 1 || typeof checked !== 'boolean' || typeof text !== 'string') return;
    const panel = this.panel;
    const shown = this.shown;
    const ds = this.c.ds;
    // Only to the page the click came from: another document may be shown by the time a save answers.
    const stillShown = () => this.panel === panel && this.shown?.kind === shown?.kind && this.shown?.id === shown?.id;
    const putBack = () => {
      if (stillShown()) void panel?.webview.postMessage({ type: 'checkboxFailed', index, checked: !checked });
    };
    if (!panel || !shown || this.checkable !== shown || !ds || !vscode.workspace.isTrusted) {
      putBack();
      return;
    }
    const count = this.checkboxCount;
    const saved = () => {
      if (stillShown()) void panel.webview.postMessage({ type: 'checkboxSaved', index, checked });
    };
    const save = this.saving.then(() => this.writeCheckbox(ds, shown, index, checked, text, count, putBack, saved));
    this.saving = save.catch(() => undefined);
    await save;
  }

  private async writeCheckbox(
    ds: DataSource,
    shown: Shown,
    index: number,
    checked: boolean,
    text: string,
    count: number,
    putBack: () => void,
    saved: () => void,
  ): Promise<void> {
    try {
      await ds.setCheckbox(shown.kind, shown.id, index, checked ? 'done' : 'open', text, count);
    } catch (e) {
      putBack();
      if (e instanceof CliError && e.kind === 'Conflict') {
        void vscode.window.showErrorMessage('This checkbox changed since the page was shown; the page has been reloaded.');
        await this.reload();
        return;
      }
      if (e instanceof CliError && e.kind === 'UnknownCheckbox') {
        void vscode.window.showErrorMessage('This checkbox is no longer in the document; the page has been reloaded.');
        await this.reload();
        return;
      }
      // A release from before set-checkbox: cobra refuses the unknown --text flag with exit 2 and prints nothing.
      const old = e instanceof CliError && e.kind === 'Exit' && e.exitCode === 2 && !e.stderr.trim();
      const message = old ? 'this mind-palace has no set-checkbox. Update clued to a newer release.' : e instanceof Error ? e.message : String(e);
      void vscode.window.showErrorMessage(`Could not save the checkbox: ${message}`);
      return;
    }
    // Enabled again at once: the reload replaces the page, but if it fails the box is not left stuck.
    saved();
    await this.reload();
    this.c.refresher.request();
  }

  /** Renders the open document again, even when its body reads the same, so every box is reset from the store. */
  private async reload(): Promise<void> {
    this.body = '';
    await this.refresh();
  }

  private async onMessage(m: unknown): Promise<void> {
    if (typeof m !== 'object' || m === null) return;
    const msg = m as { type?: unknown; href?: unknown };
    if (msg.type === 'openText') return this.openText();
    if (msg.type === 'retry') return this.refresh();
    if (msg.type === 'checkbox') return this.saveCheckbox(m as { index?: unknown; checked?: unknown; text?: unknown });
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
