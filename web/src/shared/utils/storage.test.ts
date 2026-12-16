import { afterEach, describe, expect, it, vi } from 'vitest';
import { blockStorageAccess } from '../../test/blockStorage';
import { safeGetItem, safeRemoveItem, safeSetItem } from './storage';

describe('safe storage helpers', () => {
  afterEach(() => {
    localStorage.clear();
    vi.restoreAllMocks();
  });

  it('round-trips a value', () => {
    safeSetItem('probe.key', 'value');
    expect(safeGetItem('probe.key')).toBe('value');

    safeRemoveItem('probe.key');
    expect(safeGetItem('probe.key')).toBeNull();
  });

  it('reports a missing key as null', () => {
    expect(safeGetItem('probe.absent')).toBeNull();
  });

  it('falls back to memory when the storage property throws', () => {
    const restore = blockStorageAccess();
    try {
      expect(safeGetItem('probe.key')).toBeNull();

      // Kept in memory, so a pin or a preference holds until the page is left.
      safeSetItem('probe.key', 'value');
      expect(safeGetItem('probe.key')).toBe('value');

      safeRemoveItem('probe.key');
      expect(safeGetItem('probe.key')).toBeNull();
    } finally {
      restore();
    }
    expect(localStorage.getItem('probe.key')).toBeNull();
  });

  it('survives a getItem that throws', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError');
    });

    expect(safeGetItem('probe.key')).toBeNull();
  });

  it('swallows a full quota on write', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('quota', 'QuotaExceededError');
    });

    expect(() => safeSetItem('probe.key', 'value')).not.toThrow();
  });

  it('swallows a removeItem that throws', () => {
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError');
    });

    expect(() => safeRemoveItem('probe.key')).not.toThrow();
  });

  // Some sandboxed frames report no storage at all instead of throwing.
  it('falls back to memory when there is no localStorage', () => {
    const real = Object.getOwnPropertyDescriptor(window, 'localStorage');
    Object.defineProperty(window, 'localStorage', { configurable: true, value: undefined });
    try {
      safeSetItem('probe.key', 'value');
      expect(safeGetItem('probe.key')).toBe('value');
      safeRemoveItem('probe.key');
      expect(safeGetItem('probe.key')).toBeNull();
    } finally {
      Object.defineProperty(window, 'localStorage', real!);
    }
  });
});
