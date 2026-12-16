/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import {
  AUTH_USER_ID_CONFIG_KEY,
  expireStoredSessionIfCurrent,
  getRequestAuthUserId,
  getStoredUserId,
  normalizeUserId,
  parseStoredUser,
  resolveUnauthorizedAction,
  resolveUnauthorizedActionForError,
  resolveUserStorageAction,
  usersEqual,
} from './authSession';

const originalLocalStorage = globalThis.localStorage;

function createMemoryStorage(initial = {}) {
  const store = new Map(Object.entries(initial));
  return {
    getItem: (key) => (store.has(key) ? store.get(key) : null),
    setItem: (key, value) => store.set(key, String(value)),
    removeItem: (key) => store.delete(key),
    clear: () => store.clear(),
  };
}

describe('normalizeUserId', () => {
  test('accepts positive integers and numeric strings', () => {
    [1, 42, '7', ' 128 '].forEach((value) => {
      expect(normalizeUserId(value)).toBe(Number(value));
    });
  });

  test('rejects invalid ids', () => {
    [
      -1,
      0,
      '0',
      '-3',
      'abc',
      1.5,
      Number.MAX_SAFE_INTEGER + 1,
      null,
      undefined,
      [],
      {},
    ].forEach((value) => {
      expect(normalizeUserId(value)).toBeNull();
    });
  });
});

describe('parseStoredUser', () => {
  test('parses a stored user object', () => {
    expect(parseStoredUser('{"id":3,"username":"alice"}')).toEqual({
      id: 3,
      username: 'alice',
    });
  });

  test('rejects malformed user values', () => {
    [null, '', '{broken', 'null', '[]', '"text"', '3'].forEach((raw) => {
      expect(parseStoredUser(raw)).toBeNull();
    });
  });
});

describe('getStoredUserId', () => {
  afterEach(() => {
    globalThis.localStorage = originalLocalStorage;
  });

  test('reads numeric or string user ids safely', () => {
    globalThis.localStorage = createMemoryStorage({
      user: '{"id":"9"}',
    });
    expect(getStoredUserId()).toBe(9);
  });

  test('returns null for malformed or missing storage', () => {
    globalThis.localStorage = createMemoryStorage({ user: '{broken' });
    expect(getStoredUserId()).toBeNull();
    globalThis.localStorage = createMemoryStorage();
    expect(getStoredUserId()).toBeNull();
  });
});

describe('resolveUnauthorizedAction', () => {
  test('ignores non-401 statuses', () => {
    expect(
      resolveUnauthorizedAction({
        status: 403,
        requestUserId: 1,
        currentUserId: 1,
      }),
    ).toBe('ignore');
  });

  test('returns no-current-user without a valid current user', () => {
    expect(
      resolveUnauthorizedAction({
        status: 401,
        requestUserId: 1,
        currentUserId: null,
      }),
    ).toBe('no-current-user');
  });

  test('expires matching current user requests', () => {
    expect(
      resolveUnauthorizedAction({
        status: 401,
        requestUserId: 5,
        currentUserId: 5,
      }),
    ).toBe('expire');
  });

  test('expires legacy errors without a request snapshot', () => {
    expect(
      resolveUnauthorizedAction({
        status: 401,
        requestUserId: undefined,
        currentUserId: 5,
      }),
    ).toBe('expire');
  });

  test('treats another user or logged-out request as stale', () => {
    expect(
      resolveUnauthorizedAction({
        status: 401,
        requestUserId: 4,
        currentUserId: 5,
      }),
    ).toBe('stale');
    expect(
      resolveUnauthorizedAction({
        status: 401,
        requestUserId: null,
        currentUserId: 5,
      }),
    ).toBe('stale');
  });
});

describe('request snapshot and expiry helpers', () => {
  beforeEach(() => {
    globalThis.localStorage = createMemoryStorage({
      user: '{"id":5}',
    });
  });
  afterEach(() => {
    globalThis.localStorage = originalLocalStorage;
  });

  test('reads the request snapshot before headers', () => {
    expect(
      getRequestAuthUserId({
        config: {
          [AUTH_USER_ID_CONFIG_KEY]: 5,
          headers: { 'New-Api-User': '8' },
        },
      }),
    ).toBe(5);
    expect(
      getRequestAuthUserId({
        config: { [AUTH_USER_ID_CONFIG_KEY]: null },
      }),
    ).toBeNull();
  });

  test('falls back to the request header or legacy undefined', () => {
    expect(
      getRequestAuthUserId({
        config: { headers: { 'new-api-user': '8' } },
      }),
    ).toBe(8);
    expect(getRequestAuthUserId({ config: {} })).toBeUndefined();
    expect(getRequestAuthUserId({ config: { headers: {} } })).toBeUndefined();
  });

  test('classifies errors through the helper', () => {
    expect(
      resolveUnauthorizedActionForError(
        { response: { status: 401 }, config: { [AUTH_USER_ID_CONFIG_KEY]: 5 } },
        5,
      ),
    ).toBe('expire');
    expect(
      resolveUnauthorizedActionForError(
        { response: { status: 401 }, config: { [AUTH_USER_ID_CONFIG_KEY]: 4 } },
        5,
      ),
    ).toBe('stale');
  });

  test('expires stored session only for the current user', () => {
    const staleError = {
      response: { status: 401 },
      config: { [AUTH_USER_ID_CONFIG_KEY]: 4 },
    };
    expect(expireStoredSessionIfCurrent(staleError)).toBe(false);
    expect(globalThis.localStorage.getItem('user')).toBe('{"id":5}');

    const currentError = {
      response: { status: 401 },
      config: { [AUTH_USER_ID_CONFIG_KEY]: 5 },
    };
    expect(expireStoredSessionIfCurrent(currentError)).toBe(true);
    expect(globalThis.localStorage.getItem('user')).toBeNull();
  });
});

describe('resolveUserStorageAction', () => {
  test('logs in for a valid user JSON', () => {
    expect(resolveUserStorageAction('{"id":2}')).toEqual({
      type: 'login',
      payload: { id: 2 },
    });
  });

  test('logs out for invalid storage values', () => {
    [null, '', '{broken', '[]'].forEach((raw) => {
      expect(resolveUserStorageAction(raw)).toEqual({ type: 'logout' });
    });
  });
});

describe('usersEqual', () => {
  test('compares serialized user objects', () => {
    expect(usersEqual({ id: 1 }, { id: 1 })).toBe(true);
    expect(usersEqual({ id: 1 }, { id: 2 })).toBe(false);
    expect(usersEqual(undefined, undefined)).toBe(true);
    expect(usersEqual(undefined, { id: 1 })).toBe(false);
  });
});
