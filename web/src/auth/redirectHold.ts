let holds = 0;
let released: Promise<void> = Promise.resolve();
let release: () => void = () => undefined;

/**
 * Keeps the browser on this page: no sign-in or sign-out redirect starts until every
 * hold is released. For content that a redirect would destroy.
 *
 * @returns the release; calling it again does nothing
 */
export const holdRedirects = (): (() => void) => {
  if (holds === 0) {
    released = new Promise(resolve => {
      release = resolve;
    });
  }
  holds += 1;

  let held = true;
  return () => {
    if (!held) {
      return;
    }
    held = false;
    holds -= 1;
    if (holds === 0) {
      release();
    }
  };
};

/** Resolves once nothing holds the page, at once when nothing does. */
export const redirectsReleased = (): Promise<void> => released;
