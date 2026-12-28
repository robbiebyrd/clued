/**
 * Runs a refresh task debounced, one at a time: requests during the debounce
 * collapse into one run, and requests during a run give exactly one more run
 * after it. A failing task does not stop later runs (the task reports its own
 * errors).
 *
 * A request may be a background one, which nobody is waiting for (a timer's).
 * The task is told whether its run is a background run: it is one only when
 * every request it answers was.
 */
export class Refresher {
  private timer: ReturnType<typeof setTimeout> | undefined;
  private running = false;
  private again = false;
  private disposed = false;
  /** Whether every request since the last run started was a background one. */
  private background = true;
  private waiters: (() => void)[] = [];

  constructor(
    private readonly task: (background: boolean) => Promise<void>,
    private readonly debounceMs = 300,
  ) {}

  request(background = false): void {
    if (this.disposed) return;
    this.background &&= background;
    if (this.running) {
      this.again = true;
      return;
    }
    if (this.timer) clearTimeout(this.timer);
    this.timer = setTimeout(() => void this.runOnce(), this.debounceMs);
  }

  /** Whether a run is scheduled or running. */
  get busy(): boolean {
    return !this.isIdle();
  }

  /** Resolves when no run is scheduled or running. */
  idle(): Promise<void> {
    if (this.isIdle()) return Promise.resolve();
    return new Promise((resolve) => this.waiters.push(resolve));
  }

  dispose(): void {
    this.disposed = true;
    if (this.timer) clearTimeout(this.timer);
    this.timer = undefined;
    this.again = false;
    this.notifyIdle();
  }

  private isIdle(): boolean {
    return !this.timer && !this.running && !this.again;
  }

  private async runOnce(): Promise<void> {
    this.timer = undefined;
    this.running = true;
    const background = this.background;
    // From here on a request belongs to the run after this one.
    this.background = true;
    try {
      await this.task(background);
    } catch {
      // The task reports its own failures; a later request must still run.
    } finally {
      this.running = false;
    }
    if (this.again && !this.disposed) {
      this.again = false;
      // Not a request of its own: what the requests during the run asked for stands.
      this.request(true);
    }
    this.notifyIdle();
  }

  private notifyIdle(): void {
    if (!this.isIdle()) return;
    const ws = this.waiters;
    this.waiters = [];
    for (const w of ws) w();
  }
}
