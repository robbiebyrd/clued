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

  it('dispose cancels a pending run', async () => {
    const t = deferredTask();
    const r = new Refresher(t.task, 300);
    r.request();
    r.dispose();
    await vi.advanceTimersByTimeAsync(1000);
    expect(t.runs).toBe(0);
  });
});
