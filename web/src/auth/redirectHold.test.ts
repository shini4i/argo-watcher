import { describe, expect, it, vi } from 'vitest';
import { holdRedirects, redirectsReleased } from './redirectHold';

const settle = () => new Promise(resolve => setTimeout(resolve, 0));

describe('redirectHold', () => {
  it('waits for every hold, and counts a repeated release once', async () => {
    const releaseFirst = holdRedirects();
    const releaseSecond = holdRedirects();
    const released = vi.fn();
    void redirectsReleased().then(released);

    releaseFirst();
    releaseFirst();
    await settle();
    expect(released).not.toHaveBeenCalled();

    releaseSecond();
    await settle();
    expect(released).toHaveBeenCalled();
  });
});
