import { useEffect } from 'react';
import { act, renderHook } from '@testing-library/react';
import type { Location } from 'react-router-dom';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { blockStorageAccess } from '../../test/blockStorage';
import { useFilterState, type FilterStateSchema } from './useFilterState';

interface HistoryFilters {
  app: string;
  start: number | null;
  end: number | null;
}

const schema: FilterStateSchema<HistoryFilters> = {
  app: {
    fromUrl: raw => raw ?? '',
    toUrl: value => value || null,
    storage: true,
  },
  start: {
    fromUrl: raw => (raw ? Number(raw) : null),
    toUrl: value => (value === null ? null : String(value)),
    urlKey: 'startDate',
    storage: true,
  },
  end: {
    fromUrl: raw => (raw ? Number(raw) : null),
    toUrl: value => (value === null ? null : String(value)),
    urlKey: 'endDate',
    storage: true,
  },
};

const defaults: HistoryFilters = { app: '', start: null, end: null };

interface HarnessOptions {
  initialEntry?: string;
}

let lastLocation: Location | undefined;

const LocationProbe = () => {
  const location = useLocation();
  useEffect(() => {
    lastLocation = location;
  }, [location]);
  return null;
};

const wrapperFactory = ({ initialEntry = '/' }: HarnessOptions) => {
  const Wrapper = ({ children }: { children: React.ReactNode }) => (
    <MemoryRouter initialEntries={[initialEntry]}>
      <LocationProbe />
      {children}
    </MemoryRouter>
  );
  Wrapper.displayName = 'TestWrapper';
  return Wrapper;
};

describe('useFilterState', () => {
  beforeEach(() => {
    lastLocation = undefined;
    localStorage.clear();
  });

  afterEach(() => {
    localStorage.clear();
  });

  it('reads URL params on mount and projects them into the filter', () => {
    const wrapper = wrapperFactory({ initialEntry: '/?startDate=1700000000&endDate=1700100000&app=demo' });

    const { result } = renderHook(() => useFilterState({ storageKey: 'history', schema, defaults }), {
      wrapper,
    });

    expect(result.current.values).toEqual({ app: 'demo', start: 1700000000, end: 1700100000 });
    expect(result.current.filter).toEqual({ app: 'demo', start: 1700000000, end: 1700100000 });
  });

  it('falls back to localStorage when URL is empty', () => {
    localStorage.setItem('history.app', 'beta');
    localStorage.setItem('history.start', '1700000000');
    const wrapper = wrapperFactory({});

    const { result } = renderHook(() => useFilterState({ storageKey: 'history', schema, defaults }), {
      wrapper,
    });

    expect(result.current.values.app).toBe('beta');
    expect(result.current.values.start).toBe(1700000000);
    expect(result.current.values.end).toBeNull();
  });

  it('tracks dirty state after setValue and clears it on apply', () => {
    const wrapper = wrapperFactory({});

    const { result } = renderHook(() => useFilterState({ storageKey: 'history', schema, defaults }), {
      wrapper,
    });

    expect(result.current.isDirty).toBe(false);
    act(() => result.current.setValue('app', 'demo'));
    expect(result.current.isDirty).toBe(true);

    act(() => result.current.apply());
    expect(result.current.isDirty).toBe(false);
    expect(result.current.applied.app).toBe('demo');
  });

  it('writes URL params, localStorage, and the filter on apply', () => {
    const wrapper = wrapperFactory({});

    const { result } = renderHook(() => useFilterState({ storageKey: 'history', schema, defaults }), {
      wrapper,
    });

    act(() =>
      result.current.setMany({ app: 'demo', start: 1700000000, end: 1700100000 }),
    );
    act(() => result.current.apply());

    expect(result.current.filter).toEqual({ app: 'demo', start: 1700000000, end: 1700100000 });
    expect(localStorage.getItem('history.app')).toBe('demo');
    expect(localStorage.getItem('history.start')).toBe('1700000000');
    expect(localStorage.getItem('history.end')).toBe('1700100000');

    const params = new URLSearchParams(lastLocation?.search ?? '');
    expect(params.get('app')).toBe('demo');
    expect(params.get('startDate')).toBe('1700000000');
    expect(params.get('endDate')).toBe('1700100000');
  });

  // `initial` is computed during render, so an unguarded read here would take
  // the whole list page down rather than lose a remembered filter.
  it('falls back to defaults and still applies when storage is blocked', () => {
    const restore = blockStorageAccess();
    try {
      const wrapper = wrapperFactory({});

      const { result } = renderHook(
        () => useFilterState({ storageKey: 'history', schema, defaults }),
        { wrapper },
      );

      expect(result.current.values).toEqual(defaults);

      act(() => result.current.apply({ app: 'demo', start: null, end: null }));

      // The failed storage write must not abort the URL write or the filter the list reads.
      expect(result.current.filter).toEqual({ app: 'demo' });
      expect(new URLSearchParams(lastLocation?.search ?? '').get('app')).toBe('demo');
    } finally {
      restore();
    }
  });

  it('removes URL params and storage entries when values are cleared', () => {
    localStorage.setItem('history.app', 'demo');
    const wrapper = wrapperFactory({ initialEntry: '/?app=demo' });

    const { result } = renderHook(() => useFilterState({ storageKey: 'history', schema, defaults }), {
      wrapper,
    });

    act(() => result.current.setValue('app', ''));
    act(() => result.current.apply());

    expect(localStorage.getItem('history.app')).toBeNull();
    const params = new URLSearchParams(lastLocation?.search ?? '');
    expect(params.has('app')).toBe(false);
  });

  it('reset returns values to defaults but keeps applied stable until apply', () => {
    const wrapper = wrapperFactory({ initialEntry: '/?app=demo' });

    const { result } = renderHook(() => useFilterState({ storageKey: 'history', schema, defaults }), {
      wrapper,
    });

    expect(result.current.applied.app).toBe('demo');
    act(() => result.current.reset());
    expect(result.current.values.app).toBe('');
    expect(result.current.applied.app).toBe('demo');
    expect(result.current.isDirty).toBe(true);
  });

  it('URL takes precedence over localStorage on mount', () => {
    localStorage.setItem('history.app', 'fromStorage');
    const wrapper = wrapperFactory({ initialEntry: '/?app=fromUrl' });

    const { result } = renderHook(() => useFilterState({ storageKey: 'history', schema, defaults }), {
      wrapper,
    });

    expect(result.current.values.app).toBe('fromUrl');
    expect(result.current.applied.app).toBe('fromUrl');
  });

  it('falls back to defaults when neither URL nor storage have values', () => {
    const wrapper = wrapperFactory({});

    const { result } = renderHook(() => useFilterState({ storageKey: 'history', schema, defaults }), {
      wrapper,
    });

    expect(result.current.values).toEqual(defaults);
    expect(result.current.applied).toEqual(defaults);
    expect(result.current.isDirty).toBe(false);
  });

  it('does not write to localStorage when schema field opts out (storage: false)', () => {
    interface EphemeralFilters {
      app: string;
      query: string;
    }

    const ephemeralSchema: FilterStateSchema<EphemeralFilters> = {
      app: {
        fromUrl: raw => raw ?? '',
        toUrl: value => value || null,
        storage: true,
      },
      query: {
        fromUrl: raw => raw ?? '',
        toUrl: value => value || null,
        storage: false,
      },
    };
    const ephemeralDefaults: EphemeralFilters = { app: '', query: '' };

    const wrapper = wrapperFactory({});
    const { result } = renderHook(
      () =>
        useFilterState({
          storageKey: 'recent',
          schema: ephemeralSchema,
          defaults: ephemeralDefaults,
        }),
      { wrapper },
    );

    act(() => result.current.setMany({ app: 'demo', query: 'transient' }));
    act(() => result.current.apply());

    expect(localStorage.getItem('recent.app')).toBe('demo');
    expect(localStorage.getItem('recent.query')).toBeNull();
  });

  // The signed-in address arrives after mount, so a Mine scope taken from the
  // URL has to start filtering by it without another apply.
  it('re-projects the filter when the schema changes', () => {
    interface ScopeFilters {
      scope: string;
    }
    const scopeSchema = (email: string): FilterStateSchema<ScopeFilters> => ({
      scope: {
        fromUrl: raw => raw ?? 'everyone',
        toUrl: value => (value === 'mine' ? 'mine' : null),
        filterKey: 'author',
        toFilter: value => (value === 'mine' && email ? email : undefined),
      },
    });
    const scopeDefaults: ScopeFilters = { scope: 'everyone' };
    const wrapper = wrapperFactory({ initialEntry: '/?scope=mine' });

    const { result, rerender } = renderHook(
      ({ email }: { email: string }) =>
        useFilterState({ storageKey: 'recent', schema: scopeSchema(email), defaults: scopeDefaults }),
      { wrapper, initialProps: { email: '' } },
    );
    expect(result.current.filter).toEqual({});

    rerender({ email: 'me@example.com' });

    expect(result.current.filter).toEqual({ author: 'me@example.com' });
  });
});
