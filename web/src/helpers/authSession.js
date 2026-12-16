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

export const AUTH_USER_ID_CONFIG_KEY = '__newApiRequestUserId';

const AUTH_HEADER_NAME = 'New-Api-User';

// 用户 ID 在请求头和会话比较中只接受正整数；-1 仍作为未登录哨兵保留给旧调用方。
export function normalizeUserId(value) {
  if (typeof value === 'number') {
    return Number.isSafeInteger(value) && value > 0 ? value : null;
  }
  if (typeof value === 'string') {
    const trimmed = value.trim();
    if (!/^\d+$/.test(trimmed)) return null;
    const parsed = Number(trimmed);
    return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : null;
  }
  return null;
}

export function parseStoredUser(raw) {
  if (typeof raw !== 'string' || raw === '') return null;
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return null;
    }
    return parsed;
  } catch {
    return null;
  }
}

export function getUserIdFromUser(user) {
  if (!user || typeof user !== 'object' || Array.isArray(user)) return null;
  return normalizeUserId(user.id);
}

export function getStoredUserId() {
  if (typeof localStorage === 'undefined') return null;
  try {
    return getUserIdFromUser(parseStoredUser(localStorage.getItem('user')));
  } catch {
    return null;
  }
}

export function usersEqual(a, b) {
  if (a === b) return true;
  if (!a || !b) return false;
  try {
    return JSON.stringify(a) === JSON.stringify(b);
  } catch {
    return false;
  }
}

function readHttpHeader(headers, name) {
  if (!headers) return undefined;
  if (typeof headers.get === 'function') {
    const value = headers.get(name);
    if (value !== undefined && value !== null) return value;
  }
  if (typeof headers === 'object') {
    const lowerName = name.toLowerCase();
    for (const key of Object.keys(headers)) {
      if (key.toLowerCase() === lowerName) {
        return headers[key];
      }
    }
  }
  return undefined;
}

// 返回请求发出时的用户 ID：undefined 表示旧错误没有快照，null 表示当时未登录。
export function getRequestAuthUserId(error) {
  const config = error?.config;
  if (!config) return undefined;
  if (Object.prototype.hasOwnProperty.call(config, AUTH_USER_ID_CONFIG_KEY)) {
    const value = config[AUTH_USER_ID_CONFIG_KEY];
    return value === null ? null : normalizeUserId(value);
  }
  const headerValue = readHttpHeader(config.headers, AUTH_HEADER_NAME);
  if (headerValue === undefined || headerValue === null || headerValue === '') {
    return undefined;
  }
  return normalizeUserId(headerValue);
}

export function resolveUnauthorizedAction({
  status,
  requestUserId,
  currentUserId,
}) {
  if (Number(status) !== 401) return 'ignore';

  const currentId = normalizeUserId(currentUserId);
  if (currentId == null) return 'no-current-user';

  if (requestUserId === undefined) return 'expire';
  const requestId = normalizeUserId(requestUserId);
  if (requestId == null) return 'stale';

  return requestId === currentId ? 'expire' : 'stale';
}

export function resolveUnauthorizedActionForError(
  error,
  currentUserId = getStoredUserId(),
) {
  return resolveUnauthorizedAction({
    status: error?.response?.status,
    requestUserId: getRequestAuthUserId(error),
    currentUserId,
  });
}

export function expireStoredSessionIfCurrent(
  error,
  currentUserId = getStoredUserId(),
) {
  const action = resolveUnauthorizedActionForError(error, currentUserId);
  if (action !== 'expire') return false;
  try {
    localStorage.removeItem('user');
    return true;
  } catch {
    return false;
  }
}

export function resolveUserStorageAction(rawNewValue) {
  const user = parseStoredUser(rawNewValue);
  if (!user) return { type: 'logout' };
  return { type: 'login', payload: user };
}
