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

// 浏览器对跨源链接会忽略 download 属性（例如 https 控制台里的 http 成品地址），
// 点击后只会跳转播放而不是下载。
const isSameOriginURL = (rawURL, origin) => {
  if (typeof rawURL !== 'string' || !origin) return false; // 没有地址或没有参照源时按跨源处理
  try {
    return new URL(rawURL, origin).origin === origin; // 相对地址按控制台源补全后再比
  } catch {
    return false; // 无法解析的地址不当作同源直链
  }
};

// 只看路径部分的扩展名，查询参数里的不算。
const hasExtension = (rawURL, origin, extension) => {
  try {
    return new URL(rawURL, origin).pathname.toLowerCase().endsWith(extension); // 只看路径，查询参数里的不算
  } catch {
    return false; // 解析失败时按默认 mp4 处理
  }
};

/**
 * 计算视频下载链接。
 * @param {string} resultURL - 成品的公开地址，为空表示没有直链。
 * @param {string} taskID - 本站任务 ID，网关内容接口按它找到成品。
 * @param {Object} [options]
 * @param {'gateway'|'direct'} [options.crossOrigin] - 直链与控制台跨源时的处理：
 *   gateway（默认）改用网关内容接口，由它返回 Content-Disposition: attachment；
 *   direct 保留直链，行为与 download 属性被忽略时一致。
 * @param {string} [options.origin] - 控制台源，默认取当前页面。
 * @returns {{ url: string, filename?: string }} url 为空表示无法下载；
 *   filename 只在直链下载时提供，网关接口会自行决定文件名。
 */
export const resolveVideoDownload = (resultURL, taskID, options = {}) => {
  // 默认跨源走网关；没传 origin 时用当前页面。
  const { crossOrigin = 'gateway', origin = window.location.origin } = options;
  const direct =
    typeof resultURL === 'string' && resultURL.trim() ? resultURL.trim() : ''; // 空白地址视为没有直链
  // 调用方要求保留直链，或直链与控制台同源时，继续用直链。
  if (direct && (crossOrigin === 'direct' || isSameOriginURL(direct, origin))) {
    const format = hasExtension(direct, origin, '.mov') ? 'mov' : 'mp4'; // 只有路径以 .mov 结尾才用 mov
    return {
      url: direct,
      filename: taskID ? `${taskID}.${format}` : undefined, // 没有任务号就不指定文件名
    };
  }
  if (!taskID) return { url: '' }; // 跨源又没有任务号时无法下载
  return {
    url: `/v1/videos/${encodeURIComponent(taskID)}/content?download=1`, // 由响应头的附件声明触发下载
  };
};
