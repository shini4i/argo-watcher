import { describe, expect, it } from 'vitest';
import {
  parseSearch,
  stringifySearch,
  validateHistorySearch,
  validateOverviewSearch,
  validateRecentSearch,
} from './search';

describe('query string', () => {
  // The router's default parser would read these as a number, a boolean and an object.
  it.each(['123', 'true', '{"a":1}', '1e3', '007'])('keeps an application named %s a string', app => {
    expect(parseSearch(stringifySearch({ app }))).toEqual({ app });
  });

  it('reads the links earlier releases produced', () => {
    expect(parseSearch('?status=in+progress&search=a%20b&app=x%26y')).toEqual({
      status: 'in progress',
      search: 'a b',
      app: 'x&y',
    });
  });

  it('keeps the first of a repeated parameter', () => {
    expect(parseSearch('?app=one&app=two')).toEqual({ app: 'one' });
  });

  it('drops undefined params and writes numbers plainly', () => {
    expect(stringifySearch({ app: undefined, startDate: 1700000000 })).toBe('?startDate=1700000000');
    expect(stringifySearch({ app: undefined })).toBe('');
  });
});

describe('validateRecentSearch', () => {
  it('accepts every filter', () => {
    expect(validateRecentSearch({ app: 'a', status: 'failed', search: ' x ', scope: 'mine' })).toEqual({
      app: 'a',
      status: 'failed',
      search: 'x',
      scope: 'mine',
    });
  });

  // The router merges this over the raw params, so a rejected key must be present as undefined.
  it('overwrites blank and unknown values with undefined', () => {
    const search = validateRecentSearch({ app: 'null', status: '', search: ' ', scope: 'theirs' });
    expect(Object.entries(search)).toEqual([
      ['app', undefined],
      ['status', undefined],
      ['search', undefined],
      ['scope', undefined],
    ]);
  });
});

describe('validateHistorySearch', () => {
  it('reads dates as numbers', () => {
    expect(validateHistorySearch({ app: 'a', startDate: '1700000000', endDate: '1700100000' })).toEqual({
      app: 'a',
      startDate: 1700000000,
      endDate: 1700100000,
    });
  });

  it('drops dates that are not numbers', () => {
    expect(validateHistorySearch({ startDate: 'soon', endDate: '' })).toEqual({});
  });
});

describe('validateOverviewSearch', () => {
  // An empty list is how a link shares "nothing pinned".
  it('keeps an empty pin list apart from a missing one', () => {
    expect(validateOverviewSearch({ pinned: '' }).pinned).toBe('');
    expect(validateOverviewSearch({}).pinned).toBeUndefined();
  });
});
