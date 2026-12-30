import type { Locator, Page } from '@playwright/test';

export interface StubTask {
  id: string;
  app: string;
  author: string;
  project: string;
  created: number;
  updated: number;
  images: { image: string; tag: string }[];
  status: string;
}

/** A canned answer that replaces the stub's own, e.g. to model an outage. */
interface StubFailure {
  status: number;
  body?: unknown;
}

export interface TasksApi {
  /** What the endpoint serves. Replace it to change what the next request sees. */
  tasks: StubTask[];
  /** While set, every list request is answered with this instead of `tasks`. */
  failure: StubFailure | null;
  /** While set, every list request waits for this before it is answered. */
  gate: Promise<void> | null;
  /** Query parameters of every list request, the table's and the tab counts' alike. */
  readonly requests: URLSearchParams[];
}

/** @returns the name `buildTasks` gives the task at a 1-based position. */
export const appName = (index: number): string => `service-${String(index).padStart(2, '0')}`;

/**
 * @description Builds tasks a minute apart, newest first, as the server orders them.
 * @param count how many to build; the first is `service-01`
 * @param overrides fields to replace, given each task's 1-based position
 */
export const buildTasks = (
  count: number,
  overrides: (index: number) => Partial<StubTask> = () => ({}),
): StubTask[] => {
  const now = Math.floor(Date.now() / 1000);
  return Array.from({ length: count }, (_, position) => {
    const index = position + 1;
    const created = now - index * 60;
    return {
      id: `00000000-0000-4000-8000-${String(index).padStart(12, '0')}`,
      app: appName(index),
      author: 'e2e',
      project: 'e2e',
      created,
      updated: created + 30,
      images: [{ image: 'app', tag: `v${index}` }],
      status: 'deployed',
      ...overrides(index),
    };
  });
};

/** Applies the list endpoint's filters, as the server's GET /api/v1/tasks handler does. */
const filterTasks = (tasks: StubTask[], params: URLSearchParams): StubTask[] => {
  const from = Number(params.get('from_timestamp') ?? 0);
  const to = Number(params.get('to_timestamp') ?? Number.POSITIVE_INFINITY);
  const app = params.get('app');
  const statuses = params.getAll('status');
  const author = params.get('author')?.toLowerCase();
  const search = params.get('search')?.toLowerCase();

  return tasks.filter(task => {
    const haystack = [task.app, task.author, ...task.images.map(({ image, tag }) => `${image}:${tag}`)];
    return (
      task.created > from &&
      task.created <= to &&
      (!app || task.app === app) &&
      (statuses.length === 0 || statuses.includes(task.status)) &&
      (!author || task.author.toLowerCase() === author) &&
      (!search || haystack.some(value => value.toLowerCase().includes(search)))
    );
  });
};

/**
 * @description Serves the tasks endpoints from memory. The mock Argo CD only ever
 * deploys one application successfully and the server's state is shared by every
 * spec, so exact counts, several pages and failures cannot come from the real one.
 * @param page the page whose requests are intercepted; call before navigating
 * @param tasks what to serve, newest first
 */
export const stubTasksApi = async (page: Page, tasks: StubTask[]): Promise<TasksApi> => {
  const api: TasksApi = { tasks, failure: null, gate: null, requests: [] };

  await page.route(
    url => url.pathname === '/api/v1/tasks',
    async route => {
      const params = new URL(route.request().url()).searchParams;
      api.requests.push(params);
      await api.gate;
      if (api.failure) {
        return route.fulfill({ status: api.failure.status, json: api.failure.body ?? {} });
      }
      const matching = filterTasks(api.tasks, params);
      const offset = Number(params.get('offset') ?? 0);
      const limit = Number(params.get('limit'));
      return route.fulfill({
        json: { tasks: matching.slice(offset, offset + limit), total: matching.length },
      });
    },
  );

  await page.route(
    url => url.pathname.startsWith('/api/v1/tasks/'),
    route => {
      const id = new URL(route.request().url()).pathname.split('/').at(-1);
      const task = api.tasks.find(candidate => candidate.id === id);
      return task
        ? route.fulfill({ json: task })
        : route.fulfill({ status: 404, json: { status: 'task not found' } });
    },
  );

  return api;
};

/** @returns the filters of every list request so far, reduced to the named parameters. */
export const requestedFilters = (api: TasksApi, names: string[]): Record<string, string | null>[] =>
  api.requests.map(params => Object.fromEntries(names.map(name => [name, params.get(name)])));

/** The table cell naming an application, i.e. proof that its row is on screen. */
export const appCell = (page: Page, app: string): Locator =>
  page.getByRole('cell', { name: app, exact: true });

/** One View link per task row, so its count is the number of tasks listed. */
export const viewLinks = (page: Page): Locator =>
  page.getByRole('link', { name: 'View', exact: true });
