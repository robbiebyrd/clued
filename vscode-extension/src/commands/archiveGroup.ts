import type { DataSource } from '../cli/dataSource';
import { COMPLETE_STATUS } from '../model/group';
import { ARCHIVED_STATUS } from '../model/hidden';
import type { Doc, Kind } from '../model/types';

/** How many documents are written at once: each write is its own process, and the service locks per document. */
const AT_ONCE = 4;

/** How many refused documents the closing message names. */
const NAMED = 3;

/** The few window calls Archive All makes, so it can run without VSCode in tests. */
export interface ArchiveUi {
  /** A modal question; resolves true when the user chose `action`. */
  confirm(message: string, detail: string, action: string): Promise<boolean>;
  info(message: string): void;
  error(message: string): void;
  /**
   * Shows `title` while `work` runs. `work` calls `step` after each of the
   * `total` documents, and starts no further one once `cancelled` is true.
   */
  progress(title: string, total: number, work: (step: () => void, cancelled: () => boolean) => Promise<void>): PromiseLike<void>;
}

export type ArchiveResult = 'archived' | 'partial' | 'cancelled' | 'none' | 'busy' | 'failed';

const NOUN: Record<Kind, [one: string, many: string]> = { plan: ['plan', 'plans'], story: ['story', 'stories'] };

const messageOf = (e: unknown) => (e instanceof Error ? e.message : String(e));

/**
 * Moves the complete documents of `docs` to archived through the CLI, after
 * one confirmation. The service's own rules decide: it is asked first whether
 * the workflow has that move at all, and a document it then refuses is
 * reported without stopping the others. The tree is re-read after the writes,
 * never patched locally.
 */
export async function archiveComplete(
  kind: Kind,
  docs: readonly Doc[],
  ds: DataSource,
  ui: ArchiveUi,
  inFlight: Set<string>,
  refresh: () => Promise<void>,
): Promise<ArchiveResult> {
  const [one, many] = NOUN[kind];
  const noun = (n: number) => (n === 1 ? one : many);
  const count = (n: number) => `${n} ${noun(n)}`;
  const todo = docs.filter((d) => d.status === COMPLETE_STATUS);
  const first = todo[0];
  if (!first) {
    ui.info(`There is no complete ${one} to archive.`);
    return 'none';
  }
  const key = `archive:${kind}`;
  if (inFlight.has(key)) return 'busy';
  inFlight.add(key);
  try {
    // Every document here has the same status, so the first one's next statuses hold for all of them.
    let next: string[];
    try {
      next = await ds.transitions(kind, first.id);
    } catch (e) {
      ui.error(`Could not read the next statuses of ${first.id}: ${messageOf(e)}`);
      return 'failed';
    }
    if (!next.includes(ARCHIVED_STATUS)) {
      ui.error(`The workflow does not let a complete ${one} move to archived.`);
      return 'failed';
    }
    const confirmed = await ui.confirm(
      `Archive ${todo.length} complete ${noun(todo.length)}?`,
      `Archived ${many} leave the section unless Show/Hide shows Archived.`,
      'Archive',
    );
    if (!confirmed) return 'cancelled';

    // By position in the list, so the message names them in the order the group shows.
    const refused = new Map<number, string>();
    let started = 0;
    let archived = 0;
    await ui.progress(`Archiving ${count(todo.length)}`, todo.length, async (step, cancelled) => {
      const worker = async () => {
        while (started < todo.length && !cancelled()) {
          const at = started++;
          const doc = todo[at]!;
          try {
            await ds.setStatus(kind, doc.id, ARCHIVED_STATUS);
            archived += 1;
          } catch (e) {
            refused.set(at, `${doc.id}: ${messageOf(e)}`);
          }
          step();
        }
      };
      await Promise.all(Array.from({ length: Math.min(AT_ONCE, todo.length) }, worker));
    });
    await refresh();

    if (archived === todo.length) {
      ui.info(`Archived ${count(archived)}.`);
      return 'archived';
    }
    const head = `Archived ${archived} of ${count(todo.length)}${started < todo.length ? ' before it was stopped' : ''}.`;
    if (refused.size === 0) {
      ui.info(head);
      return 'partial';
    }
    const reasons = [...refused.entries()].sort(([a], [b]) => a - b).map(([, reason]) => reason);
    const more = reasons.length > NAMED ? `; and ${reasons.length - NAMED} more` : '';
    ui.error(`${head} Not archived: ${reasons.slice(0, NAMED).join('; ')}${more}`);
    return 'partial';
  } finally {
    inFlight.delete(key);
  }
}
