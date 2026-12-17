import type { DataSource } from '../cli/dataSource';
import type { Doc, KindConfig } from '../model/types';

/** The few window calls Advance Status makes, so it can run without VSCode in tests. */
export interface Ui {
  pick(items: { label: string; description: string; value: string }[], placeholder: string): Promise<string | undefined>;
  info(message: string): void;
  error(message: string): void;
}

export type AdvanceResult = 'moved' | 'cancelled' | 'none' | 'busy' | 'failed';

const messageOf = (e: unknown) => (e instanceof Error ? e.message : String(e));

/**
 * Offers the workflow's next statuses for one document and applies the choice
 * through the CLI. The service's own rules decide; a refusal is shown as it
 * comes. The tree is re-read after any write attempt, never patched locally.
 */
export async function advanceStatus(
  doc: Doc,
  ds: DataSource,
  cfg: KindConfig,
  ui: Ui,
  inFlight: Set<string>,
  refresh: () => Promise<void>,
): Promise<AdvanceResult> {
  const key = `${doc.kind}:${doc.id}`;
  if (inFlight.has(key)) return 'busy';
  inFlight.add(key);
  const label = (status: string) => cfg.statuses.find((s) => s.name === status)?.label ?? status;
  try {
    let next: string[];
    try {
      next = await ds.transitions(doc.kind, doc.id);
    } catch (e) {
      ui.error(`Could not read the next statuses of ${doc.id}: ${messageOf(e)}`);
      return 'failed';
    }
    if (next.length === 0) {
      ui.info(`${doc.id} has no next status from ${label(doc.status)}.`);
      return 'none';
    }
    const choice = await ui.pick(
      next.map((s) => ({ label: label(s), description: s, value: s })),
      `Move ${doc.id} from ${label(doc.status)} to…`,
    );
    if (choice === undefined) return 'cancelled';
    try {
      await ds.setStatus(doc.kind, doc.id, choice);
    } catch (e) {
      ui.error(`Could not move ${doc.id} to ${label(choice)}: ${messageOf(e)}`);
      await refresh();
      return 'failed';
    }
    await refresh();
    return 'moved';
  } finally {
    inFlight.delete(key);
  }
}
