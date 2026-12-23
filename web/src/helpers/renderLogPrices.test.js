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

import { afterAll, beforeAll, expect, mock, test } from 'bun:test';
import i18next from 'i18next';
import { createContext, createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { getLogOther } from './log';

// Keep browser-only UI dependencies out of the billing render tests.
mock.module('@douyinfe/semi-ui', () => ({
  Modal: {},
  Tag: {},
  Typography: {},
  Avatar: {},
}));
mock.module('./utils', () => ({ copy() {}, showSuccess() {} }));
mock.module('@lobehub/icons', () =>
  Object.fromEntries(
    'OpenAI Claude Gemini Moonshot Zhipu Qwen DeepSeek Minimax Wenxin Spark Midjourney Hunyuan Cohere Cloudflare Ai360 Yi Jina Mistral XAI Ollama Doubao Suno Xinference OpenRouter Dify Coze SiliconCloud FastGPT Kling Jimeng Perplexity Replicate'
      .split(' ')
      .map((name) => [name, null]),
  ),
);
mock.module('../constants', () => ({
  ITEMS_PER_PAGE: 10,
  BILLING_PRICING_VARS: [],
  BILLING_VAR_KEY_TO_FIELD: {},
  BILLING_VAR_REGEX: /./,
}));
mock.module('../context/User', () => ({ UserContext: createContext([{}]) }));
mock.module('react-i18next', () => ({
  useTranslation: () => ({ t: (key) => key, i18n: i18next }),
}));
mock.module('../hooks/common/useTableCompactMode', () => ({
  useTableCompactMode: () => [false],
}));

const storage = globalThis.localStorage;
let useLogsData;
beforeAll(async () => {
  globalThis.localStorage = { getItem: () => null };
  await i18next.init({ lng: 'zh-CN', resources: {} });
  const render = await import('./render');
  mock.module('./index', () => ({
    ...render,
    getLogOther,
    API: {},
    isAdmin: () => true,
    getTodayStartTimestamp: () => 0,
    timestamp2string: String,
    showSuccess() {},
    showError() {},
    copy() {},
  }));
  ({ useLogsData } = await import('../hooks/usage-logs/useUsageLogsData'));
});
afterAll(() => {
  globalThis.localStorage = storage;
  mock.restore();
});

const discount = { ratio: 0.6, cache_ratio: 1 };

// Exercise the actual field mapping between the stored log and both renderers.
function expandLog(other, prompt = 196, completion = 45) {
  const record = {
    id: 1,
    type: 2,
    prompt_tokens: prompt,
    completion_tokens: completion,
    other: JSON.stringify({
      model_ratio: 0.15,
      model_price: -1,
      completion_ratio: 4,
      group_ratio: 1,
      user_group_ratio: -1,
      cache_ratio: 0.02,
      main_site_discount: discount,
      ...other,
    }),
  };
  const fields = {};
  function ExpandedLog() {
    const { expandData, setLogsFormat } = useLogsData();
    if (!expandData[1]) {
      setLogsFormat([record]);
      return null;
    }
    for (const { key, value } of expandData[1]) fields[key] = value;
    return null;
  }
  renderToStaticMarkup(createElement(ExpandedLog));
  return {
    summary: fields['日志详情'],
    process: renderToStaticMarkup(fields['计费过程']),
  };
}

for (const [input, output, cached, total] of [
  [25513, 86, 0, '$0.004654'],
  [196, 45, 25344, '$0.000220'],
]) {
  test(`OpenAI-compatible usage with ${cached} cached tokens`, () => {
    const { summary, process } = expandLog(
      {
        request_path: '/v1/messages',
        request_conversion: ['Claude Messages', 'OpenAI Compatible'],
        cache_tokens: cached,
      },
      input + cached,
      output,
    );
    for (const text of [summary, process]) {
      expect(text).toContain('$0.180000');
      expect(text).toContain('$0.720000');
      expect(text).not.toContain('$0.300000');
      expect(text).not.toContain('$1.200000');
    }
    expect(summary).toContain('$0.006000');
    if (cached) expect(process).toContain('$0.006000');
    expect(process).toContain(total);
  });
}

test('Claude read and split cache writes use their own discount', () => {
  const { summary, process } = expandLog({
    claude: true,
    main_site_discount: { ratio: 0.6, cache_ratio: 0.5 },
    cache_tokens: 100,
    cache_creation_tokens: 30,
    cache_creation_tokens_5m: 10,
    cache_creation_ratio_5m: 1.25,
    cache_creation_tokens_1h: 20,
    cache_creation_ratio_1h: 2,
  });
  for (const text of [summary, process]) {
    for (const price of [
      '$0.180000',
      '$0.720000',
      '$0.003000',
      '$0.187500',
      '$0.300000',
    ]) {
      expect(text).toContain(price);
    }
  }
});

test('legacy logs, zero cache prices and per-call prices', () => {
  expect(expandLog({ main_site_discount: undefined }).summary).toContain(
    '$0.300000',
  );
  expect(expandLog({ cache_ratio: 0 }).summary).toContain('$0.000000');
  expect(expandLog({ model_price: 0.5 }).summary).toContain('$0.300000');
});

test('a cache-only discount leaves input and output prices unchanged', () => {
  const { summary, process } = expandLog({
    main_site_discount: { cache_ratio: 0.5 },
    cache_tokens: 10,
  });
  for (const text of [summary, process]) {
    expect(text).toContain('$0.300000');
    expect(text).toContain('$1.200000');
    expect(text).toContain('$0.003000');
  }
});

test('audio billing uses the same discounted input price', () => {
  const { summary, process } = expandLog({
    audio: true,
    text_input: 20,
    text_output: 10,
    audio_input: 2,
    audio_output: 3,
    audio_ratio: 2,
    audio_completion_ratio: 4,
  });
  expect(summary).toContain('$0.180000');
  expect(process).toContain('$0.180000');
});
