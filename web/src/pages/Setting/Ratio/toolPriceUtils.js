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

export const TOOL_PRICE_OPTION_KEY = 'tool_price_setting.prices';

// Defaults from QuantumNous/new-api 69b6fd004 (2026-12-22).
export const DEFAULT_TOOL_PRICES = Object.freeze({
  web_search: 10,
  web_search_preview: 10,
  'web_search_preview:gpt-4o*': 25,
  'web_search_preview:gpt-4.1*': 25,
  'web_search_preview:gpt-4o-mini*': 25,
  'web_search_preview:gpt-4.1-mini*': 25,
  file_search: 2.5,
  google_search: 14,
  'google_search:gemini-2.5*': 0,
  'google_search:gemini-2.0*': 0,
  'google_search:gemini-1.5*': 0,
  'google_search_grounded_prompt:gemini-2.5*': 35,
  'google_search_grounded_prompt:gemini-2.0*': 35,
  'google_search_grounded_prompt:gemini-1.5*': 35,
  image_generation: 150,
  search_std: 10,
  search_pro: 30,
  search_pro_sogou: 50,
  search_pro_quark: 50,
  search_strategy_turbo: 3,
  search_strategy_max: 4,
  search_strategy_agent: 4,
  search_strategy_agent_max: 4,
  bing_web_search: 14,
  'web_search:grok*': 5,
  x_search_posts: 5,
  x_search_profiles: 10,
  deepseek_search: 0.75,
  deepseek_fetch: 0.75,
});

export function parseToolPrice(value) {
  if (typeof value !== 'number' && typeof value !== 'string') return null;
  if (typeof value === 'string' && value.trim() === '') return null;
  const price = Number(value);
  return Number.isFinite(price) && price >= 0 ? price : null;
}

function priceError(code) {
  const error = new Error(code);
  error.code = code;
  return error;
}

export function toolPriceRowsToObject(rows) {
  const entries = [];
  const seen = new Set();
  for (const row of rows) {
    const key = row.key.trim();
    if (!key) throw priceError('key');
    if (seen.has(key)) throw priceError('duplicate');
    const price = parseToolPrice(row.price);
    if (price === null) throw priceError('price');
    seen.add(key);
    entries.push([key, price]);
  }
  return Object.fromEntries(entries);
}

export function parseToolPricesJson(text) {
  const prices = JSON.parse(text);
  if (!prices || typeof prices !== 'object' || Array.isArray(prices)) {
    throw priceError('object');
  }
  if (Object.values(prices).some((price) => typeof price !== 'number')) {
    throw priceError('price');
  }
  return toolPriceRowsToObject(
    Object.entries(prices).map(([key, price]) => ({ key, price })),
  );
}

export function initialToolPrices(raw) {
  let overrides = {};
  try {
    const parsed = typeof raw === 'string' ? JSON.parse(raw) : raw;
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      overrides = Object.fromEntries(
        Object.entries(parsed).filter(
          ([key, price]) =>
            key.trim() &&
            typeof price === 'number' &&
            parseToolPrice(price) !== null,
        ),
      );
    }
  } catch {
    // Invalid historical options must not hide the built-in fallbacks.
  }
  return { ...DEFAULT_TOOL_PRICES, ...overrides };
}
