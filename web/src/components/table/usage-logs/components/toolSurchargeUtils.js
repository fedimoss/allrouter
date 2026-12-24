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

export function toolSurchargeSummary(rawItems, groupRatio = 1, userGroupRatio) {
  const ratio =
    Number.isFinite(userGroupRatio) && userGroupRatio >= 0
      ? userGroupRatio
      : Number.isFinite(groupRatio) && groupRatio >= 0
        ? groupRatio
        : 1;
  const items = (Array.isArray(rawItems) ? rawItems : [])
    .filter(
      (item) =>
        item &&
        typeof item.name === 'string' &&
        item.name &&
        Number.isSafeInteger(item.count) &&
        item.count > 0 &&
        Number.isFinite(item.price) &&
        item.price >= 0,
    )
    .map((item) => ({
      ...item,
      amount: ((item.count * item.price) / 1000) * ratio,
    }));
  return {
    items,
    ratio,
    total: items.reduce((total, item) => total + item.amount, 0),
  };
}
