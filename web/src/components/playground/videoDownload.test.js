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

import { describe, expect, test } from 'bun:test';
import { resolveVideoDownload } from './videoDownload';

const ORIGIN = 'https://console.example.com'; // 测试里固定的控制台源
// 默认带上固定源，个别用例再覆盖任务号或跨源策略。
const resolve = (resultURL, taskID = 'task_1', options = {}) =>
  resolveVideoDownload(resultURL, taskID, { origin: ORIGIN, ...options });

describe('resolveVideoDownload', () => {
  test('keeps a same-origin result link and names the file after the task', () => {
    // 同源直链保留原地址，文件名用任务号加路径扩展名。
    expect(resolve(`${ORIGIN}/data/video-results/a.mp4`)).toEqual({
      url: `${ORIGIN}/data/video-results/a.mp4`,
      filename: 'task_1.mp4',
    });
    // 相对路径按控制台源解析，仍然是同源。
    expect(resolve('/docs/sglang/minimax-h3-results/b.mov').filename).toBe(
      'task_1.mov',
    );
  });

  test('routes a cross-origin result link through the gateway download', () => {
    // http 成品地址出现在 https 控制台里属于跨源，download 属性会被浏览器忽略。
    expect(
      resolve('http://console.example.com/data/video-results/a.mp4'),
    ).toEqual({
      url: '/v1/videos/task_1/content?download=1',
    });
    expect(resolve('https://cdn.example.com/a.mp4').url).toBe(
      '/v1/videos/task_1/content?download=1',
    );
  });

  test('can keep a cross-origin link for channels the gateway cannot fetch', () => {
    // direct 表示网关未必能代取，跨源也保留直链和对应扩展名。
    expect(
      resolve('https://cdn.example.com/a.mov', 'task_1', {
        crossOrigin: 'direct',
      }),
    ).toEqual({ url: 'https://cdn.example.com/a.mov', filename: 'task_1.mov' });
  });

  test('falls back to the gateway when there is no direct link', () => {
    // 没有直链时用网关内容接口；查询参数里的扩展名不影响文件名。
    expect(resolve('').url).toBe('/v1/videos/task_1/content?download=1');
    expect(resolve(undefined).url).toBe('/v1/videos/task_1/content?download=1');
    // 查询参数里的扩展名不算文件扩展名。
    expect(resolve(`${ORIGIN}/a.mp4?name=b.mov`).filename).toBe('task_1.mp4');
  });

  test('returns an empty link without a task id', () => {
    // 没有任务号时，跨源或空地址无法下载；同源直链仍可用，只是不带文件名。
    expect(resolve('', '').url).toBe('');
    expect(resolve('https://cdn.example.com/a.mp4', '').url).toBe('');
    expect(resolve(`${ORIGIN}/a.mp4`, '')).toEqual({
      url: `${ORIGIN}/a.mp4`,
      filename: undefined,
    });
  });
});
