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

export function isValidUserModelRateLimit(value) {
  try {
    const limits = JSON.parse(value);
    if (!limits || typeof limits !== 'object' || Array.isArray(limits)) {
      return false;
    }
    return Object.entries(limits).every(([id, counts]) => {
      if (!/^[1-9][0-9]*$/.test(id) || id.length > 19) return false;
      if (BigInt(id) > 9223372036854775807n) return false;
      return (
        Array.isArray(counts) &&
        counts.length === 2 &&
        counts.every(
          (count) =>
            Number.isInteger(count) && count >= 0 && count <= 2147483647,
        )
      );
    });
  } catch {
    return false;
  }
}
