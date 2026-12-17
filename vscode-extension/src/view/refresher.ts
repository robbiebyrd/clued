/**
 * Runs a refresh task debounced, one at a time: requests during the debounce
 * collapse into one run, and requests during a run give exactly one more run
 * after it. A failing task does not stop later runs (the task reports its own
 * errors).
 */
export class Refresher {
  private timer: ReturnType<typeof setTimeout> | undefined;
  private running = false;
  private again = false;
  private disposed = false;
  private waiters: (() => void)[] = [];

  constructor(
    private readonly task: () => Promise<void>,
    private readonly debounceMs = 300,
  ) {}

  request(): void {
    if (this.disposed) return;
    if (this.running) {
      this.again = true;
      return;
    }
    if (this.timer) clearTimeout(this.timer);
    this.timer = setTimeout(() => void this.runOnce(), this.debounceMs);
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
    try {
      await this.task();
    } catch {
      // The task reports its own failures; a later request must still run.
    } finally {
      this.running = false;
    }
    if (this.again && !this.disposed) {
      this.again = false;
      this.request();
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
