import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Refresher } from '../src/view/refresher';

function deferredTask() {
  let running = 0;
  let maxRunning = 0;
  let runs = 0;
  const pending: (() => void)[] = [];
  const task = () =>
    new Promise<void>((resolve) => {
      runs += 1;
      running += 1;
      maxRunning = Math.max(maxRunning, running);
      pending.push(() => {
        running -= 1;
        resolve();
      });
    });
  return {
    task,
    finishOne: async () => {
      pending.shift()?.();
      await vi.advanceTimersByTimeAsync(0);
    },
    get runs() {
      return runs;
    },
    get maxRunning() {
      return maxRunning;
    },
  };
}

describe('Refresher', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('five requests within the debounce run the task once', async () => {
    const t = deferredTask();
    const r = new Refresher(t.task, 300);
    for (let i = 0; i < 5; i++) {
      r.request();
      await vi.advanceTimersByTimeAsync(50);
    }
    await vi.advanceTimersByTimeAsync(300);
    expect(t.runs).toBe(1);
    await t.finishOne();
    await vi.advanceTimersByTimeAsync(1000);
    expect(t.runs).toBe(1);
  });

  it('a request while the task runs gives exactly one more run after it', async () => {
    const t = deferredTask();
    const r = new Refresher(t.task, 300);
    r.request();
    await vi.advanceTimersByTimeAsync(300);
    expect(t.runs).toBe(1);
    r.request();
    r.request();
    await vi.advanceTimersByTimeAsync(1000);
    expect(t.runs).toBe(1);
    await t.finishOne();
    await vi.advanceTimersByTimeAsync(300);
    expect(t.runs).toBe(2);
    await t.finishOne();
    await vi.advanceTimersByTimeAsync(1000);
    expect(t.runs).toBe(2);
  });

  it('two runs never overlap', async () => {
    const t = deferredTask();
    const r = new Refresher(t.task, 300);
    for (let i = 0; i < 4; i++) {
      r.request();
      await vi.advanceTimersByTimeAsync(400);
      await t.finishOne();
    }
    expect(t.maxRunning).toBe(1);
  });

  it('a failing task does not stop later requests', async () => {
    let runs = 0;
    const r = new Refresher(async () => {
      runs += 1;
      if (runs === 1) throw new Error('boom');
    }, 300);
    r.request();
    await vi.advanceTimersByTimeAsync(300);
    r.request();
    await vi.advanceTimersByTimeAsync(300);
    expect(runs).toBe(2);
  });

  it('idle resolves once no run is pending or running', async () => {
    const t = deferredTask();
    const r = new Refresher(t.task, 300);
    r.request();
    let idle = false;
    void r.idle().then(() => (idle = true));
    await vi.advanceTimersByTimeAsync(300);
    expect(idle).toBe(false);
    await t.finishOne();
    expect(idle).toBe(true);
  });

  describe('background requests', () => {
    /** A task that records, per run, whether it was a background run; `hold` keeps a run going until released. */
    function recorder() {
      const runs: boolean[] = [];
      let release: (() => void) | undefined;
      let held = false;
      const task = (background: boolean) => {
        runs.push(background);
        return held ? new Promise<void>((resolve) => (release = resolve)) : Promise.resolve();
      };
      return {
        task,
        runs,
        hold: () => (held = true),
        release: async () => {
          held = false;
          release?.();
          await vi.advanceTimersByTimeAsync(0);
        },
      };
    }

    it('a request is not a background one unless it says so', async () => {
      const t = recorder();
      const r = new Refresher(t.task, 300);
      r.request();
      await vi.advanceTimersByTimeAsync(300);
      r.request(true);
      await vi.advanceTimersByTimeAsync(300);
      expect(t.runs).toEqual([false, true]);
    });

    it('a run is a background run only when every request it answers was one', async () => {
      const t = recorder();
      const r = new Refresher(t.task, 300);
      r.request(true);
      r.request();
      await vi.advanceTimersByTimeAsync(300);
      r.request();
      r.request(true);
      await vi.advanceTimersByTimeAsync(300);
      r.request(true);
      r.request(true);
      await vi.advanceTimersByTimeAsync(300);
      expect(t.runs).toEqual([false, false, true]);
    });

    it('the run after a run is a background run only when every request during it was one', async () => {
      const t = recorder();
      const r = new Refresher(t.task, 300);
      t.hold();
      r.request();
      await vi.advanceTimersByTimeAsync(300);
      r.request(true);
      await t.release();
      await vi.advanceTimersByTimeAsync(300);
      expect(t.runs).toEqual([false, true]);

      t.hold();
      r.request(true);
      await vi.advanceTimersByTimeAsync(300);
      r.request(true);
      r.request();
      await t.release();
      await vi.advanceTimersByTimeAsync(300);
      expect(t.runs).toEqual([false, true, true, false]);
    });

    it('busy from a request until its run has ended', async () => {
      const t = recorder();
      const r = new Refresher(t.task, 300);
      expect(r.busy).toBe(false);
      t.hold();
      r.request();
      expect(r.busy).toBe(true);
      await vi.advanceTimersByTimeAsync(300);
      expect(r.busy).toBe(true);
      await t.release();
      expect(r.busy).toBe(false);
    });
  });

  it('dispose cancels a pending run', async () => {
    const t = deferredTask();
    const r = new Refresher(t.task, 300);
    r.request();
    r.dispose();
    await vi.advanceTimersByTimeAsync(1000);
    expect(t.runs).toBe(0);
  });
});
