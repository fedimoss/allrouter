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

import { Toast, Pagination } from '@douyinfe/semi-ui';
import {
  BILLING_PRICING_VARS,
  BILLING_VAR_REGEX,
  toastConstants,
} from '../constants';
import React from 'react';
import { toast } from 'react-toastify';
import {
  THINK_TAG_REGEX,
  MESSAGE_ROLES,
} from '../constants/playground.constants';
import { TABLE_COMPACT_MODES_KEY } from '../constants';
import { MOBILE_BREAKPOINT } from '../hooks/common/useIsMobile';
import {
  MAIN_PERMISSION_KEYS,
  PROVIDER_PERMISSION_KEYS,
} from './permissionModules';
import { expireStoredSessionIfCurrent, getStoredUserId } from './authSession';

const DEFAULT_PUBLIC_BASE_URL = 'https://allrouter.ai';
const DEFAULT_DOCS_BRAND_NAME_PATTERN = /AllRouter(?:\.AI)?/g;

const HTMLToastContent = ({ htmlContent }) => {
  return <div dangerouslySetInnerHTML={{ __html: htmlContent }} />;
};
export default HTMLToastContent;
export function isAdmin() {
  let user = localStorage.getItem('user');
  if (!user) return false;
  user = JSON.parse(user);
  return user.role >= 10;
}

export function isRoot() {
  let user = localStorage.getItem('user');
  if (!user) return false;
  user = JSON.parse(user);
  return user.role >= 100;
}

export function isProviderOwner() {
  let user = localStorage.getItem('user');
  if (!user) return false;
  user = JSON.parse(user);
  return user.is_provider_owner === true;
}

// 当前登录用户被授予的页面级模块权限（仅普通用户会被授权；管理员/超管天然全量）
export function getUserPermissions() {
  let user = localStorage.getItem('user');
  if (!user) return [];
  try {
    user = JSON.parse(user);
    const perms = user.module_permissions ?? user.permissions;
    return Array.isArray(perms) ? perms : [];
  } catch (e) {
    return [];
  }
}

// 是否主站用户（provider_id=0）。模块权限按站点隔离：主站用户只能持有主站模块，
// 服务商用户只能持有服务商模块。
export function isMainSiteUser() {
  return getProviderId() === 0;
}

// 判断当前用户是否可访问某个模块页面：管理员/超管直接放行，
// 普通用户按所属站点的模块目录校验授权。
export function hasUserPermission(module) {
  if (isAdmin()) return true;
  const perms = getUserPermissions();
  if (!perms.includes(module)) return false;
  return isMainSiteUser()
    ? MAIN_PERMISSION_KEYS.includes(module)
    : PROVIDER_PERMISSION_KEYS.includes(module);
}

export function getProviderId() {
  let user = localStorage.getItem('user');
  if (!user) return 0;
  user = JSON.parse(user);
  const id = Number(user.provider_id);
  return Number.isFinite(id) && id > 0 ? id : 0;
}

export function getSystemName() {
  let system_name = localStorage.getItem('system_name');
  // if (!system_name) return 'All Router';
  return system_name;
}

export function getLogo() {
  let logo = localStorage.getItem('logo');
  // if (!logo) return '/logo-white.svg';
  return logo;
}

export function getWechatSupportList() {
  try {
    const raw = localStorage.getItem('wechat_support_list');
    const list = raw ? JSON.parse(raw) : null;
    return Array.isArray(list) ? list : [];
  } catch {
    return [];
  }
}

export function getQQSupportList() {
  try {
    const raw = localStorage.getItem('qq_support_list');
    const list = raw ? JSON.parse(raw) : null;
    return Array.isArray(list) ? list : [];
  } catch {
    return [];
  }
}

export function getTelegramSupportList() {
  try {
    const raw = localStorage.getItem('telegram_support_list');
    const list = raw ? JSON.parse(raw) : null;
    return Array.isArray(list) ? list : [];
  } catch {
    return [];
  }
}

// 每个客服渠道支持的最大二维码数量（与后端 common.SupportQRCodeMaxCount 一致）
export const SUPPORT_QRCODE_MAX_COUNT = 4;

// 解析单个渠道的二维码列表：优先 *_list 数组字段，回退旧标量字段（旧格式单 URL，描述已废弃不兼容）。
const parseSupportChannelList = (list, legacyImage) => {
  if (Array.isArray(list) && list.length > 0) {
    return list.filter((item) => item && (item.url || item.desc));
  }
  const image = String(legacyImage || '').trim();
  if (!image) return [];
  return [{ url: image, desc: '' }];
};

// 统一计算浮动客服配置：优先 provider_config（启用时），否则 status，最后回退 localStorage。
// 三渠道各返回 [{url, desc}] 二维码列表（SUPPORT_QRCODE_MAX_COUNT 张以内）。
export function buildSupportConfig(status) {
  if (!status) {
    return {
      wechatList: getWechatSupportList(),
      qqList: getQQSupportList(),
      telegramList: getTelegramSupportList(),
    };
  }
  const providerConfig = status.provider_config;
  if (providerConfig?.enabled) {
    return {
      wechatList: parseSupportChannelList(
        providerConfig.wechat_support_list,
        providerConfig.wechat_support,
      ),
      qqList: parseSupportChannelList(
        providerConfig.qq_support_list,
        providerConfig.qq_support_qrcode,
      ),
      telegramList: parseSupportChannelList(
        providerConfig.telegram_support_list,
        providerConfig.telegram_support,
      ),
    };
  }
  return {
    wechatList: parseSupportChannelList(
      status.wechat_support_list,
      status.wechat_support,
    ),
    qqList: parseSupportChannelList(
      status.qq_support_list,
      status.qq_support_qrcode,
    ),
    telegramList: parseSupportChannelList(
      status.telegram_support_list,
      status.telegram_support,
    ),
  };
}

export function applyBranding({
  systemName = getSystemName(),
  logo = getLogo(),
} = {}) {
  if (systemName) {
    document.title = systemName;
  }

  if (!logo) return;

  let linkElement = document.querySelector("link[rel~='icon']");
  if (!linkElement) {
    linkElement = document.createElement('link');
    linkElement.rel = 'icon';
    document.head.appendChild(linkElement);
  }
  linkElement.href = logo;
}

export function getBrowserBaseUrl() {
  if (typeof window === 'undefined' || !window.location?.origin) {
    return DEFAULT_PUBLIC_BASE_URL;
  }
  return window.location.origin;
}

export function withBrowserBaseUrl(path = '') {
  if (!path) return getBrowserBaseUrl();
  return `${getBrowserBaseUrl()}${path.startsWith('/') ? path : `/${path}`}`;
}

export function replaceAllRouterBaseUrl(content = '') {
  if (typeof content !== 'string') return content;
  return content.replaceAll(DEFAULT_PUBLIC_BASE_URL, getBrowserBaseUrl());
}

export function replaceAllRouterBrandName(
  content = '',
  systemName = getSystemName(),
) {
  if (!systemName) return content;
  if (Array.isArray(content)) {
    return content.map((item) => replaceAllRouterBrandName(item, systemName));
  }
  if (content && typeof content === 'object') {
    return Object.fromEntries(
      Object.entries(content).map(([key, value]) => [
        key,
        replaceAllRouterBrandName(value, systemName),
      ]),
    );
  }
  if (typeof content !== 'string') return content;
  return content.replace(DEFAULT_DOCS_BRAND_NAME_PATTERN, systemName);
}

export function getUserIdFromLocalStorage() {
  return getStoredUserId() ?? -1;
}

export function getFooterHTML() {
  return localStorage.getItem('footer_html');
}

export async function copy(text) {
  let okay = true;
  try {
    await navigator.clipboard.writeText(text);
  } catch (e) {
    try {
      // 构建 textarea 执行复制命令，保留多行文本格式
      const textarea = window.document.createElement('textarea');
      textarea.value = text;
      textarea.setAttribute('readonly', '');
      textarea.style.position = 'fixed';
      textarea.style.left = '-9999px';
      textarea.style.top = '-9999px';
      window.document.body.appendChild(textarea);
      textarea.select();
      window.document.execCommand('copy');
      window.document.body.removeChild(textarea);
    } catch (e) {
      okay = false;
      console.error(e);
    }
  }
  return okay;
}

// isMobile 函数已移除，请改用 useIsMobile Hook

let showErrorOptions = { autoClose: toastConstants.ERROR_TIMEOUT };
let showWarningOptions = { autoClose: toastConstants.WARNING_TIMEOUT };
let showSuccessOptions = { autoClose: toastConstants.SUCCESS_TIMEOUT };
let showInfoOptions = { autoClose: toastConstants.INFO_TIMEOUT };
let showNoticeOptions = { autoClose: false };

const isMobileScreen = window.matchMedia(
  `(max-width: ${MOBILE_BREAKPOINT - 1}px)`,
).matches;
if (isMobileScreen) {
  showErrorOptions.position = 'top-center';
  // showErrorOptions.transition = 'flip';

  showSuccessOptions.position = 'top-center';
  // showSuccessOptions.transition = 'flip';

  showInfoOptions.position = 'top-center';
  // showInfoOptions.transition = 'flip';

  showNoticeOptions.position = 'top-center';
  // showNoticeOptions.transition = 'flip';
}

export function showError(error) {
  console.error(error);
  if (error.message) {
    if (error.name === 'AxiosError') {
      switch (error.response?.status) {
        case 401:
          // 只清理当前用户的失效会话，忽略切换账号前发出的迟到请求。
          if (expireStoredSessionIfCurrent(error)) {
            if (window.location.pathname !== '/login') {
              window.location.href = '/login?expired=true';
            }
          }
          break;
        case 429:
          Toast.error('错误：请求次数过多，请稍后再试！');
          break;
        case 500:
          Toast.error('错误：服务器内部错误，请联系管理员！');
          break;
        case 405:
          Toast.info('本站仅作演示之用，无服务端！');
          break;
        default:
          Toast.error('错误：' + error.message);
      }
      return;
    }
    Toast.error('错误：' + error.message);
  } else {
    Toast.error('错误：' + error);
  }
}

export function showWarning(message) {
  Toast.warning(message);
}

export function showSuccess(message) {
  Toast.success(message);
}

export function showInfo(message) {
  Toast.info(message);
}

export function showNotice(message, isHTML = false) {
  if (isHTML) {
    toast(<HTMLToastContent htmlContent={message} />, showNoticeOptions);
  } else {
    Toast.info(message);
  }
}

export function openPage(url) {
  window.open(url);
}

export function removeTrailingSlash(url) {
  if (!url) return '';
  if (url.endsWith('/')) {
    return url.slice(0, -1);
  } else {
    return url;
  }
}

export function getTodayStartTimestamp() {
  var now = new Date();
  now.setHours(0, 0, 0, 0);
  return Math.floor(now.getTime() / 1000);
}

// getUserTimezone 从 localStorage 中读取当前用户在个人中心设置的时区（如 "Asia/Shanghai"）
// 如果用户未设置时区，返回 undefined，后续格式化时将回退到浏览器默认时区
function getUserTimezone() {
  try {
    // 从 localStorage 取出登录后缓存的用户信息 JSON 字符串
    const raw = localStorage.getItem('user');
    if (raw) {
      const user = JSON.parse(raw);
      // 如果用户对象中有时区字段且非空，直接返回该时区
      if (user?.timezone) return user.timezone;
    }
  } catch {
    /* JSON 解析失败时静默忽略，回退到浏览器本地时区 */
  }
  // 未登录或未配置时区，返回 undefined
  return undefined;
}

// timestamp2string 将 Unix 秒级时间戳转换为 "YYYY-MM-DD HH:mm:ss" 格式的字符串
// 优先使用用户在个人中心配置的时区进行格式化，未配置时使用浏览器本地时区
export function timestamp2string(timestamp) {
  // 获取用户配置的时区，可能为 undefined
  const timezone = getUserTimezone();
  // 构造 Intl.DateTimeFormat 的格式化选项
  const options = {
    year: 'numeric', // 年份完整显示（如 2026）
    month: '2-digit', // 月份两位数（如 04）
    day: '2-digit', // 日期两位数（如 19）
    hour: '2-digit', // 小时两位数（如 08）
    minute: '2-digit', // 分钟两位数（如 31）
    second: '2-digit', // 秒两位数（如 31）
    hour12: false, // 使用 24 小时制
  };
  // 如果用户配置了时区，将其注入格式化选项
  if (timezone) {
    options.timeZone = timezone;
  }
  // 使用 sv-SE（瑞典语）locale，其日期格式天然为 YYYY-MM-DD
  // formatToParts 返回拆分后的日期时间片段数组，方便精确拼接
  const parts = new Intl.DateTimeFormat('sv-SE', options).formatToParts(
    // 将 Unix 秒级时间戳转为 JavaScript 毫秒级 Date 对象
    new Date(timestamp * 1000),
  );
  // 从 parts 数组中按类型查找对应值的辅助函数
  const get = (type) => parts.find((p) => p.type === type)?.value || '';
  // 拼接为 "YYYY-MM-DD HH:mm:ss" 格式返回
  return `${get('year')}-${get('month')}-${get('day')} ${get('hour')}:${get('minute')}:${get('second')}`;
}

export function timestamp2string1(
  timestamp,
  dataExportDefaultTime = 'hour',
  showYear = false,
) {
  let date = new Date(timestamp * 1000);
  let year = date.getFullYear();
  let month = (date.getMonth() + 1).toString();
  let day = date.getDate().toString();
  let hour = date.getHours().toString();
  if (month.length === 1) {
    month = '0' + month;
  }
  if (day.length === 1) {
    day = '0' + day;
  }
  if (hour.length === 1) {
    hour = '0' + hour;
  }
  // 仅在跨年时显示年份
  let str = showYear ? year + '-' + month + '-' + day : month + '-' + day;
  if (dataExportDefaultTime === 'hour') {
    str += ' ' + hour + ':00';
  } else if (dataExportDefaultTime === 'week') {
    let nextWeek = new Date(timestamp * 1000 + 6 * 24 * 60 * 60 * 1000);
    let nextWeekYear = nextWeek.getFullYear();
    let nextMonth = (nextWeek.getMonth() + 1).toString();
    let nextDay = nextWeek.getDate().toString();
    if (nextMonth.length === 1) {
      nextMonth = '0' + nextMonth;
    }
    if (nextDay.length === 1) {
      nextDay = '0' + nextDay;
    }
    // 周视图结束日期也仅在跨年时显示年份
    let nextStr = showYear
      ? nextWeekYear + '-' + nextMonth + '-' + nextDay
      : nextMonth + '-' + nextDay;
    str += ' - ' + nextStr;
  }
  return str;
}

// 检查时间戳数组是否跨年
export function isDataCrossYear(timestamps) {
  if (!timestamps || timestamps.length === 0) return false;
  const years = new Set(
    timestamps.map((ts) => new Date(ts * 1000).getFullYear()),
  );
  return years.size > 1;
}

export function downloadTextAsFile(text, filename) {
  let blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
  let url = URL.createObjectURL(blob);
  let a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.click();
}

export const verifyJSON = (str) => {
  try {
    JSON.parse(str);
  } catch (e) {
    return false;
  }
  return true;
};

export function verifyJSONPromise(value) {
  try {
    JSON.parse(value);
    return Promise.resolve();
  } catch (e) {
    return Promise.reject('不是合法的 JSON 字符串');
  }
}

export function shouldShowPrompt(id) {
  let prompt = localStorage.getItem(`prompt-${id}`);
  return !prompt;
}

export function setPromptShown(id) {
  localStorage.setItem(`prompt-${id}`, 'true');
}

/**
 * 比较两个对象的属性，找出有变化的属性，并返回包含变化属性信息的数组
 * @param {Object} oldObject - 旧对象
 * @param {Object} newObject - 新对象
 * @return {Array} 包含变化属性信息的数组，每个元素是一个对象，包含 key, oldValue 和 newValue
 */
export function compareObjects(oldObject, newObject) {
  const changedProperties = [];

  // 比较两个对象的属性
  for (const key in oldObject) {
    if (oldObject.hasOwnProperty(key) && newObject.hasOwnProperty(key)) {
      if (oldObject[key] !== newObject[key]) {
        changedProperties.push({
          key: key,
          oldValue: oldObject[key],
          newValue: newObject[key],
        });
      }
    }
  }

  return changedProperties;
}

// playground message

// 生成唯一ID
let messageId = 4;
export const generateMessageId = () => `${messageId++}`;

// 提取消息中的文本内容
export const getTextContent = (message) => {
  if (!message || !message.content) return '';

  if (Array.isArray(message.content)) {
    const textContent = message.content.find((item) => item.type === 'text');
    return textContent?.text || '';
  }
  return typeof message.content === 'string' ? message.content : '';
};

// 处理 think 标签
export const processThinkTags = (content, reasoningContent = '') => {
  if (!content || !content.includes('<think>')) {
    return { content, reasoningContent };
  }

  const thoughts = [];
  const replyParts = [];
  let lastIndex = 0;
  let match;

  THINK_TAG_REGEX.lastIndex = 0;
  while ((match = THINK_TAG_REGEX.exec(content)) !== null) {
    replyParts.push(content.substring(lastIndex, match.index));
    thoughts.push(match[1]);
    lastIndex = match.index + match[0].length;
  }
  replyParts.push(content.substring(lastIndex));

  const processedContent = replyParts
    .join('')
    .replace(/<\/?think>/g, '')
    .trim();
  const thoughtsStr = thoughts.join('\n\n---\n\n');
  const processedReasoningContent =
    reasoningContent && thoughtsStr
      ? `${reasoningContent}\n\n---\n\n${thoughtsStr}`
      : reasoningContent || thoughtsStr;

  return {
    content: processedContent,
    reasoningContent: processedReasoningContent,
  };
};

// 处理未完成的 think 标签
export const processIncompleteThinkTags = (content, reasoningContent = '') => {
  if (!content) return { content: '', reasoningContent };

  const lastOpenThinkIndex = content.lastIndexOf('<think>');
  if (lastOpenThinkIndex === -1) {
    return processThinkTags(content, reasoningContent);
  }

  const fragmentAfterLastOpen = content.substring(lastOpenThinkIndex);
  if (!fragmentAfterLastOpen.includes('</think>')) {
    const unclosedThought = fragmentAfterLastOpen
      .substring('<think>'.length)
      .trim();
    const cleanContent = content.substring(0, lastOpenThinkIndex);
    const processedReasoningContent = unclosedThought
      ? reasoningContent
        ? `${reasoningContent}\n\n---\n\n${unclosedThought}`
        : unclosedThought
      : reasoningContent;

    return processThinkTags(cleanContent, processedReasoningContent);
  }

  return processThinkTags(content, reasoningContent);
};

// 构建消息内容（包含图片）
export const buildMessageContent = (
  textContent,
  imageUrls = [],
  imageEnabled = false,
) => {
  if (!textContent && (!imageUrls || imageUrls.length === 0)) {
    return '';
  }

  const validImageUrls = imageUrls.filter((url) => url && url.trim() !== '');

  if (imageEnabled && validImageUrls.length > 0) {
    return [
      { type: 'text', text: textContent || '' },
      ...validImageUrls.map((url) => ({
        type: 'image_url',
        image_url: { url: url.trim() },
      })),
    ];
  }

  return textContent || '';
};

// 创建新消息
export const createMessage = (role, content, options = {}) => ({
  role,
  content,
  createAt: Date.now(),
  id: generateMessageId(),
  ...options,
});

// 创建加载中的助手消息
export const createLoadingAssistantMessage = () =>
  createMessage(MESSAGE_ROLES.ASSISTANT, '', {
    reasoningContent: '',
    isReasoningExpanded: true,
    isThinkingComplete: false,
    hasAutoCollapsed: false,
    status: 'loading',
  });

// 检查消息是否包含图片
export const hasImageContent = (message) => {
  return (
    message &&
    Array.isArray(message.content) &&
    message.content.some((item) => item.type === 'image_url')
  );
};

// 格式化消息用于API请求
export const formatMessageForAPI = (message) => {
  if (!message) return null;

  return {
    role: message.role,
    content: message.content,
  };
};

// 验证消息是否有效
export const isValidMessage = (message) => {
  return message && message.role && (message.content || message.content === '');
};

// 获取最后一条用户消息
export const getLastUserMessage = (messages) => {
  if (!Array.isArray(messages)) return null;

  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role === MESSAGE_ROLES.USER) {
      return messages[i];
    }
  }
  return null;
};

// 获取最后一条助手消息
export const getLastAssistantMessage = (messages) => {
  if (!Array.isArray(messages)) return null;

  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role === MESSAGE_ROLES.ASSISTANT) {
      return messages[i];
    }
  }
  return null;
};

// 计算相对时间（几天前、几小时前等）
export const getRelativeTime = (publishDate, t = (key) => key) => {
  if (!publishDate) return '';

  const now = new Date();
  const pubDate = new Date(publishDate);

  // 如果日期无效，返回原始字符串
  if (isNaN(pubDate.getTime())) return publishDate;

  const diffMs = now.getTime() - pubDate.getTime();
  const diffSeconds = Math.floor(diffMs / 1000);
  const diffMinutes = Math.floor(diffSeconds / 60);
  const diffHours = Math.floor(diffMinutes / 60);
  const diffDays = Math.floor(diffHours / 24);
  const diffWeeks = Math.floor(diffDays / 7);
  const diffMonths = Math.floor(diffDays / 30);
  const diffYears = Math.floor(diffDays / 365);

  // 如果是未来时间，显示具体日期
  if (diffMs < 0) {
    return formatDateString(pubDate);
  }

  // 根据时间差返回相应的描述
  if (diffSeconds < 60) {
    return `${t('刚刚')}`;
  } else if (diffMinutes < 60) {
    return `${diffMinutes} ${t('分钟前')}`;
  } else if (diffHours < 24) {
    return `${diffHours} ${t('小时前')}`;
  } else if (diffDays < 7) {
    return `${diffDays} ${t('天前')}`;
  } else if (diffWeeks < 4) {
    return `${diffWeeks} ${t('周前')}`;
  } else if (diffMonths < 12) {
    return `${diffMonths} ${t('月前')}`;
  } else if (diffYears < 2) {
    return `${diffYears} ${t('年前')}`;
  } else {
    // 超过2年显示具体日期
    return formatDateString(pubDate);
  }
};

// 格式化日期字符串
export const formatDateString = (date) => {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  return `${year}-${month}-${day}`;
};

// 格式化日期时间字符串（包含时间）
export const formatDateTimeString = (date) => {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  const hours = String(date.getHours()).padStart(2, '0');
  const minutes = String(date.getMinutes()).padStart(2, '0');
  return `${year}-${month}-${day} ${hours}:${minutes}`;
};

function readTableCompactModes() {
  try {
    const json = localStorage.getItem(TABLE_COMPACT_MODES_KEY);
    return json ? JSON.parse(json) : {};
  } catch {
    return {};
  }
}

function writeTableCompactModes(modes) {
  try {
    localStorage.setItem(TABLE_COMPACT_MODES_KEY, JSON.stringify(modes));
  } catch {
    // ignore
  }
}

export function getTableCompactMode(tableKey = 'global') {
  const modes = readTableCompactModes();
  return !!modes[tableKey];
}

export function setTableCompactMode(compact, tableKey = 'global') {
  const modes = readTableCompactModes();
  modes[tableKey] = compact;
  writeTableCompactModes(modes);
}

// -------------------------------
// Select 组件统一过滤逻辑
// 使用方式： <Select filter={selectFilter} ... />
// 统一的 Select 搜索过滤逻辑 -- 支持同时匹配 option.value 与 option.label
export const selectFilter = (input, option) => {
  if (!input) return true;

  const keyword = input.trim().toLowerCase();
  const valueText = (option?.value ?? '').toString().toLowerCase();
  const labelText = (option?.label ?? '').toString().toLowerCase();

  return valueText.includes(keyword) || labelText.includes(keyword);
};

function modelEnabledInGroup(enableGroups, modelGroup) {
  if (!Array.isArray(enableGroups) || !modelGroup) return false;
  // enable_groups 里的 all 表示这个模型对每个分组都启用。
  return enableGroups.includes(modelGroup) || enableGroups.includes('all');
}

// 套餐能不能出现在这张卡片上，只看分组和适用模型这两种配置：
// 不限分组、不选模型：任何分组视图都适用。
// 不限分组、选了模型：只看模型名，左侧选哪个分组都适用。
// 限制分组、不选模型：这个分组里启用的模型都适用；左侧选了别的分组则不适用。
// 限制分组、选了模型：模型名必须在名单里，且左侧没有选成别的分组。
// 同时命中多个套餐时，卡片只取其中折扣最低的一个。
function subscriptionOfferApplies(offer, modelName, selectedGroup, enableGroups) {
  if (!offer) return false;
  const limits = Array.isArray(offer.model_limits) ? offer.model_limits : [];
  const named = limits.length > 0;
  if (named && !limits.includes(modelName)) return false;

  const modelGroup = String(offer.model_group || '').trim();
  if (!modelGroup) return true;

  const viewingAll = !selectedGroup || selectedGroup === 'all';
  if (!viewingAll && selectedGroup !== modelGroup) return false;
  if (named) return true;
  return modelEnabledInGroup(enableGroups, modelGroup);
}

function formatSubscriptionTokenPrice(
  priceUSD,
  { tokenUnit, displayPrice, currency },
) {
  const unitDivisor = tokenUnit === 'K' ? 1000 : 1;
  const unitLabel = tokenUnit === 'K' ? 'K' : 'M';
  let symbol = '$';
  if (currency === 'CNY') {
    symbol = '¥';
  } else if (currency === 'CUSTOM') {
    try {
      const statusStr = localStorage.getItem('status');
      symbol = statusStr
        ? JSON.parse(statusStr)?.custom_currency_symbol || '¤'
        : '¤';
    } catch (e) {
      symbol = '¤';
    }
  }
  const rawDisplayPrice = displayPrice(priceUSD);
  const numericPrice =
    parseFloat(String(rawDisplayPrice).replace(/[^0-9.]/g, '')) / unitDivisor;
  return {
    text: `${symbol}${numericPrice.toFixed(4)}`,
    unitLabel,
  };
}

// 月卡胶囊上的折扣：系数 = 套餐售价 / 有效期可消耗额度美元面值（后端 SubscriptionPlanPriceFactor 算好）。
// 折数 = 系数 × 10：0.8 -> 8折，0.3332 -> 3.3折。不限量没有单价，显示「不限量」。
// 免费套餐显示「免费」；系数 >= 1（没有折扣）显示「无折扣」。
export function formatSubscriptionDiscount(line, t) {
  if (!line) return '';
  if (line.unlimited) return t('不限量');
  const factor = Number(line.factor);
  if (!Number.isFinite(factor)) return '';
  if (factor <= 0) return t('免费');
  if (factor >= 1) return t('无折扣');
  const discount = Number((factor * 10).toFixed(1));
  if (!Number.isFinite(discount) || discount >= 10) return t('无折扣');
  return t('{{discount}}折', { discount: String(discount) });
}

// 把后端算好的套餐系数套到「这一行已经算完的展示价」上。
// 系数公式在 model/subscription_price.go 的 SubscriptionPlanPriceFactor，前端不重算窗口。
// 月卡价 = 展示价 × factor。分组倍率、分站加价都在 priced 里，这里只乘系数。
function buildSubscriptionPriceLine(offer, priced, groupLabel, formatCtx) {
  const unlimited = Boolean(offer.unlimited);
  const factor = Number(offer.factor);
  const line = {
    id: offer.id,
    title: offer.title || '',
    subtitle: offer.subtitle || '',
    chipBgColor: offer.chip_bg_color || '',
    chipTextColor: offer.chip_text_color || '',
    // 保留后端单独裁剪的公开套餐说明，供详情侧栏展示售价、有效期和额度窗口。
    plan: offer.plan || {},
    unlimited,
    modelGroup: String(offer.model_group || '').trim(),
    groupLabel: groupLabel || '',
    factor: Number.isFinite(factor) ? factor : null,
    kind: '',
  };
  if (unlimited) return line;
  if (!Number.isFinite(factor) || factor < 0 || !priced) return null;
  if (priced.isDynamicPricing) {
    // 阶梯没有单一输入价。把表达式和这一行的分组倍率交出去，
    // 详情里的分档价格表再乘 factor（见 ModelPricingTable）。
    line.kind = 'dynamic';
    line.billingExpr = priced.billingExpr;
    line.usedGroupRatio = priced.usedGroupRatio;
    return line;
  }
  if (priced.isPerSecond) {
    const resolutionPrices = (priced.resolutionPrices || [])
      .filter((item) => Number.isFinite(Number(item.rawPrice)))
      .map((item) => ({
        resolution: item.resolution,
        price: formatCtx.displayPrice(Number(item.rawPrice) * factor),
      }));
    if (resolutionPrices.length === 0) return null;
    line.kind = 'second';
    line.resolutionPrices = resolutionPrices;
    return line;
  }
  if (priced.isPerToken && Number.isFinite(priced.inputPriceUSD)) {
    const input = formatSubscriptionTokenPrice(
      priced.inputPriceUSD * factor,
      formatCtx,
    );
    line.kind = 'token';
    line.inputPrice = input.text;
    line.unitLabel = input.unitLabel;
    if (Number.isFinite(priced.completionPriceUSD)) {
      line.completionPrice = formatSubscriptionTokenPrice(
        priced.completionPriceUSD * factor,
        formatCtx,
      ).text;
    }
    return line;
  }
  if (Number.isFinite(priced.callPriceUSD)) {
    line.kind = 'call';
    line.callPrice = formatCtx.displayPrice(priced.callPriceUSD * factor);
    return line;
  }
  return null;
}

// -------------------------------
// 模型定价计算工具函数
export const calculateModelPrice = ({
  record,
  selectedGroup,
  groupRatio,
  tokenUnit,
  displayPrice,
  currency,
  quotaDisplayType = 'USD',
  precision = 4,
  subscriptionOffers = [],
}) => {
  const sourceRecord = record;
  // 1. 选择实际使用的分组
  let usedGroup = selectedGroup;
  let usedGroupRatio = groupRatio[selectedGroup];

  if (selectedGroup === 'all' || usedGroupRatio === undefined) {
    // 分站的模型价格也可能按分组不同，选择最终输入价最低的分组。
    let minRatio = Number.POSITIVE_INFINITY;
    if (
      Array.isArray(record.enable_groups) &&
      record.enable_groups.length > 0
    ) {
      const candidates =
        record.group_prices && record.enable_groups.includes('all')
          ? Object.keys(groupRatio)
          : record.enable_groups;
      candidates.forEach((g) => {
        const r = groupRatio[g];
        const pricing = record.group_prices?.[g] || record;
        const unitPrice =
          record.quota_type === 1
            ? Number(pricing.model_price)
            : Number(pricing.model_ratio);
        const comparableRatio = r * (unitPrice > 0 ? unitPrice : 1);
        if (r !== undefined && comparableRatio < minRatio) {
          minRatio = comparableRatio;
          usedGroup = g;
          usedGroupRatio = r;
        }
      });
    }

    // 如果找不到合适分组倍率，回退为 1
    if (usedGroupRatio === undefined) {
      usedGroupRatio = 1;
    }
  }

  if (record.group_prices?.[usedGroup]) {
    record = { ...record, ...record.group_prices[usedGroup] };
  }

  const finalize = (result) => {
    if (!Array.isArray(subscriptionOffers) || subscriptionOffers.length === 0) {
      return result;
    }
    const lines = [];
    for (const offer of subscriptionOffers) {
      if (
        !subscriptionOfferApplies(
          offer,
          sourceRecord?.model_name,
          selectedGroup,
          sourceRecord?.enable_groups,
        )
      ) {
        continue;
      }
      let priced = result;
      let groupLabel = '';
      const upgrade = String(offer.upgrade_group || '').trim();
      if (upgrade) {
        const mapped = groupRatio?.[upgrade];
        const fallback = offer.upgrade_group_ratio;
        const resolved =
          mapped !== undefined && mapped !== null
            ? Number(mapped)
            : fallback !== undefined && fallback !== null
              ? Number(fallback)
              : null;
        if (resolved !== null && Number.isFinite(resolved)) {
          groupLabel = upgrade;
          if (upgrade !== result.usedGroup) {
            priced = calculateModelPrice({
              record: sourceRecord,
              selectedGroup: upgrade,
              groupRatio: { ...(groupRatio || {}), [upgrade]: resolved },
              tokenUnit,
              displayPrice,
              currency,
              quotaDisplayType,
              precision,
              subscriptionOffers: [],
            });
          }
        }
      }
      const line = buildSubscriptionPriceLine(offer, priced, groupLabel, {
        tokenUnit,
        displayPrice,
        currency,
      });
      if (line) lines.push(line);
    }
    if (lines.length === 0) return result;
    return { ...result, subscriptionPrices: lines };
  };

  // 2. 动态计费（tiered_expr）
  if (record.billing_mode === 'tiered_expr' && record.billing_expr) {
    return finalize({
      isDynamicPricing: true,
      billingExpr: record.billing_expr,
      usedGroup,
      usedGroupRatio,
    });
  }

  if (record.billing_mode === 'per_second' && record.resolution_prices) {
    const resolutionPrices = Object.entries(record.resolution_prices)
      .map(([resolution, price]) => ({
        resolution,
        price: displayPrice(Number(price) * usedGroupRatio),
        rawPrice: Number(price) * usedGroupRatio,
      }))
      .sort((a, b) => a.rawPrice - b.rawPrice);
    return finalize({
      isPerSecond: true,
      resolutionPrices,
      defaultResolution: record.default_resolution,
      price: resolutionPrices[0]?.price || '-',
      isPerToken: false,
      isTokensDisplay: false,
      usedGroup,
      usedGroupRatio,
    });
  }

  // 3. 根据计费类型计算价格
  if (record.quota_type === 0) {
    // 按量计费
    const isTokensDisplay = quotaDisplayType === 'TOKENS';
    const inputRatioPriceUSD = record.model_ratio * 2 * usedGroupRatio;
    const completionRatioNumber = Number(record.completion_ratio);
    const completionPriceUSD = Number.isFinite(completionRatioNumber)
      ? inputRatioPriceUSD * completionRatioNumber
      : null;
    const unitDivisor = tokenUnit === 'K' ? 1000 : 1;
    const unitLabel = tokenUnit === 'K' ? 'K' : 'M';
    const hasRatioValue = (value) =>
      value !== undefined &&
      value !== null &&
      value !== '' &&
      Number.isFinite(Number(value));

    const formatRatio = (value) =>
      hasRatioValue(value) ? Number(Number(value).toFixed(6)) : null;

    if (isTokensDisplay) {
      return finalize({
        inputRatio: formatRatio(record.model_ratio),
        completionRatio: formatRatio(record.completion_ratio),
        cacheRatio: formatRatio(record.cache_ratio),
        createCacheRatio: formatRatio(record.create_cache_ratio),
        imageRatio: formatRatio(record.image_ratio),
        audioInputRatio: formatRatio(record.audio_ratio),
        audioOutputRatio: formatRatio(record.audio_completion_ratio),
        inputPriceUSD: inputRatioPriceUSD,
        completionPriceUSD,
        isPerToken: true,
        isTokensDisplay: true,
        usedGroup,
        usedGroupRatio,
      });
    }

    let symbol = '$';
    if (currency === 'CNY') {
      symbol = '¥';
    } else if (currency === 'CUSTOM') {
      try {
        const statusStr = localStorage.getItem('status');
        if (statusStr) {
          const s = JSON.parse(statusStr);
          symbol = s?.custom_currency_symbol || '¤';
        } else {
          symbol = '¤';
        }
      } catch (e) {
        symbol = '¤';
      }
    }

    const formatTokenPrice = (priceUSD) => {
      const rawDisplayPrice = displayPrice(priceUSD);
      const numericPrice =
        parseFloat(rawDisplayPrice.replace(/[^0-9.]/g, '')) / unitDivisor;
      return `${symbol}${numericPrice.toFixed(precision)}`;
    };

    const inputPrice = formatTokenPrice(inputRatioPriceUSD);
    const audioInputPrice = hasRatioValue(record.audio_ratio)
      ? formatTokenPrice(inputRatioPriceUSD * Number(record.audio_ratio))
      : null;

    return finalize({
      inputPrice,
      completionPrice: formatTokenPrice(
        inputRatioPriceUSD * Number(record.completion_ratio),
      ),
      cachePrice: hasRatioValue(record.cache_ratio)
        ? formatTokenPrice(inputRatioPriceUSD * Number(record.cache_ratio))
        : null,
      createCachePrice: hasRatioValue(record.create_cache_ratio)
        ? formatTokenPrice(
            inputRatioPriceUSD * Number(record.create_cache_ratio),
          )
        : null,
      imagePrice: hasRatioValue(record.image_ratio)
        ? formatTokenPrice(inputRatioPriceUSD * Number(record.image_ratio))
        : null,
      audioInputPrice,
      audioOutputPrice:
        audioInputPrice && hasRatioValue(record.audio_completion_ratio)
          ? formatTokenPrice(
              inputRatioPriceUSD *
                Number(record.audio_ratio) *
                Number(record.audio_completion_ratio),
            )
          : null,
      unitLabel,
      inputPriceUSD: inputRatioPriceUSD,
      completionPriceUSD,
      isPerToken: true,
      isTokensDisplay: false,
      usedGroup,
      usedGroupRatio,
    });
  }

  if (record.quota_type === 1) {
    // 按次计费
    const priceUSD = parseFloat(record.model_price) * usedGroupRatio;
    const displayVal = displayPrice(priceUSD);

    return finalize({
      price: displayVal,
      callPriceUSD: priceUSD,
      isPerToken: false,
      isTokensDisplay: false,
      usedGroup,
      usedGroupRatio,
    });
  }

  // 未知计费类型，返回占位信息
  return finalize({
    price: '-',
    isPerToken: false,
    isTokensDisplay: false,
    usedGroup,
    usedGroupRatio,
  });
};

export const getModelPriceItems = (priceData, t, quotaDisplayType = 'USD') => {
  if (priceData.isDynamicPricing) {
    return [
      {
        key: 'dynamic',
        label: t('动态计费'),
        value: '',
        suffix: '',
        isDynamic: true,
      },
    ];
  }

  if (priceData.isPerSecond) {
    return priceData.resolutionPrices.map((item) => ({
      key: `resolution-${item.resolution}`,
      label: item.resolution,
      value: item.price,
      suffix: ` / ${t('秒')}`,
    }));
  }

  if (priceData.isPerToken) {
    if (quotaDisplayType === 'TOKENS' || priceData.isTokensDisplay) {
      return [
        {
          key: 'input-ratio',
          label: t('输入倍率'),
          value: priceData.inputRatio,
          suffix: 'x',
        },
        {
          key: 'completion-ratio',
          label: t('补全倍率'),
          value: priceData.completionRatio,
          suffix: 'x',
        },
        {
          key: 'cache-ratio',
          label: t('缓存读取倍率'),
          value: priceData.cacheRatio,
          suffix: 'x',
        },
        {
          key: 'create-cache-ratio',
          label: t('缓存创建倍率'),
          value: priceData.createCacheRatio,
          suffix: 'x',
        },
        {
          key: 'image-ratio',
          label: t('图片输入倍率'),
          value: priceData.imageRatio,
          suffix: 'x',
        },
        {
          key: 'audio-input-ratio',
          label: t('音频输入倍率'),
          value: priceData.audioInputRatio,
          suffix: 'x',
        },
        {
          key: 'audio-output-ratio',
          label: t('音频补全倍率'),
          value: priceData.audioOutputRatio,
          suffix: 'x',
        },
      ].filter(
        (item) =>
          item.value !== null && item.value !== undefined && item.value !== '',
      );
    }

    const unitSuffix = ` / 1${priceData.unitLabel} Tokens`;
    return [
      {
        key: 'input',
        label: t('输入价格'),
        value: priceData.inputPrice,
        suffix: unitSuffix,
      },
      {
        key: 'completion',
        label: t('补全价格'),
        value: priceData.completionPrice,
        suffix: unitSuffix,
      },
      {
        key: 'cache',
        label: t('缓存读取价格'),
        value: priceData.cachePrice,
        suffix: unitSuffix,
      },
      {
        key: 'create-cache',
        label: t('缓存创建价格'),
        value: priceData.createCachePrice,
        suffix: unitSuffix,
      },
      {
        key: 'image',
        label: t('图片输入价格'),
        value: priceData.imagePrice,
        suffix: unitSuffix,
      },
      {
        key: 'audio-input',
        label: t('音频输入价格'),
        value: priceData.audioInputPrice,
        suffix: unitSuffix,
      },
      {
        key: 'audio-output',
        label: t('音频补全价格'),
        value: priceData.audioOutputPrice,
        suffix: unitSuffix,
      },
    ].filter(
      (item) =>
        item.value !== null && item.value !== undefined && item.value !== '',
    );
  }

  return [
    {
      key: 'fixed',
      label: t('模型价格'),
      value: priceData.price,
      suffix: ` / ${t('次')}`,
    },
  ].filter(
    (item) =>
      item.value !== null && item.value !== undefined && item.value !== '',
  );
};

// 动态计费摘要（用于模型广场卡片 / 表格统一展示）
export const formatDynamicPriceSummary = (billingExpr, t, groupRatio = 1) => {
  if (!billingExpr) {
    return (
      <span style={{ color: 'var(--semi-color-text-1)' }}>{t('动态计费')}</span>
    );
  }

  const quotaDisplayType = localStorage.getItem('quota_display_type') || 'USD';
  let symbol = '$';
  let rate = 1;
  try {
    const s = JSON.parse(localStorage.getItem('status') || '{}');
    if (quotaDisplayType === 'CNY') {
      symbol = '¥';
      rate = s?.usd_exchange_rate || 7;
    } else if (quotaDisplayType === 'CUSTOM') {
      symbol = s?.custom_currency_symbol || '¤';
      rate = s?.custom_currency_exchange_rate || 1;
    }
  } catch (e) {}

  const gr = groupRatio || 1;
  const exprBody = billingExpr.replace(/^v\d+:/, '');
  const tierMatches = exprBody.match(/tier\(/g) || [];
  const tierCount = tierMatches.length;

  const varCoeffs = {};
  const varRe = new RegExp(BILLING_VAR_REGEX.source, 'g');
  let vm;
  while ((vm = varRe.exec(exprBody)) !== null) {
    if (!(vm[1] in varCoeffs)) varCoeffs[vm[1]] = Number(vm[2]);
  }
  const hasCoeffs = Object.keys(varCoeffs).length > 0;

  const hasTimeCondition = /\b(?:hour|minute|weekday|month|day)\(/.test(
    exprBody,
  );
  const hasRequestCondition = /\b(?:param|header)\(/.test(exprBody);

  const tags = [];
  if (tierCount > 1) tags.push(`${tierCount}${t('档')}`);
  if (hasTimeCondition) tags.push(t('含时间条件'));
  if (hasRequestCondition) tags.push(t('含请求条件'));

  const unitSuffix = ' / 1M Tokens';
  // block 级独占一行：避免行内 span 在 max-content 计算时排成一行，把表格价格列撑得过宽
  const lineStyle = { color: 'var(--semi-color-text-1)', display: 'block' };

  return (
    <>
      {hasCoeffs &&
        BILLING_PRICING_VARS.map((v) =>
          v.key in varCoeffs ? (
            <span key={v.key} style={lineStyle}>
              {`${t(v.label)} ${symbol}${(varCoeffs[v.key] * gr * rate).toFixed(
                4,
              )}${unitSuffix}`}
            </span>
          ) : null,
        )}
      {(tierCount > 1 || hasTimeCondition || hasRequestCondition) && (
        <span style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
          <span
            style={{
              display: 'inline-block',
              padding: '1px 6px',
              borderRadius: 4,
              fontSize: 11,
              background: 'var(--semi-color-warning-light-default)',
              color: 'var(--semi-color-warning)',
            }}
          >
            {t('动态计费')}
          </span>
          {tags.map((tag) => (
            <span
              key={tag}
              style={{
                display: 'inline-block',
                padding: '1px 6px',
                borderRadius: 4,
                fontSize: 11,
                background: 'var(--semi-color-fill-1)',
                color: 'var(--semi-color-text-2)',
              }}
            >
              {tag}
            </span>
          ))}
        </span>
      )}
      {!hasCoeffs && tags.length === 0 && (
        <span style={lineStyle}>{t('动态计费')}</span>
      )}
    </>
  );
};

// 动态计费紧凑摘要（用于模型广场卡片，明细留到详情弹窗展示）
export const formatDynamicPriceCompactSummary = (billingExpr, t) => {
  const exprBody = (billingExpr || '').replace(/^v\d+:/, '');
  const tierMatches = exprBody.match(/tier\(/g) || [];
  const tierCount = tierMatches.length;
  const hasTimeCondition = /\b(?:hour|minute|weekday|month|day)\(/.test(
    exprBody,
  );
  const hasRequestCondition = /\b(?:param|header)\(/.test(exprBody);

  const tags = [];
  if (tierCount > 1) tags.push(`${tierCount}${t('档')}`);
  if (hasTimeCondition) tags.push(t('含时间条件'));
  if (hasRequestCondition) tags.push(t('含请求条件'));

  const tagStyle = {
    display: 'inline-block',
    padding: '1px 6px',
    borderRadius: 4,
    fontSize: 11,
  };

  return (
    <span style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
      <span
        style={{
          ...tagStyle,
          background: 'var(--semi-color-warning-light-default)',
          color: 'var(--semi-color-warning)',
        }}
      >
        {t('动态计费')}
      </span>
      {tags.map((tag) => (
        <span
          key={tag}
          style={{
            ...tagStyle,
            background: 'var(--semi-color-fill-1)',
            color: 'var(--semi-color-text-1)',
          }}
        >
          {tag}
        </span>
      ))}
    </span>
  );
};

// 格式化价格信息（用于卡片视图）
export const formatPriceInfo = (priceData, t, quotaDisplayType = 'USD') => {
  const items = getModelPriceItems(priceData, t, quotaDisplayType);
  return (
    <>
      {items.map((item) => (
        <span key={item.key} style={{ color: 'var(--semi-color-text-1)' }}>
          {item.label} {item.value}
          {item.suffix}
        </span>
      ))}
    </>
  );
};

// -------------------------------
// CardPro 分页配置函数
// 用于创建 CardPro 的 paginationArea 配置
export const createCardProPagination = ({
  currentPage,
  pageSize,
  total,
  onPageChange,
  isMobile = false,
  t = (key) => key,
}) => {
  if (!total || total <= 0) return null;

  const start = (currentPage - 1) * pageSize + 1;
  const end = Math.min(currentPage * pageSize, total);

  return (
    <>
      {/* 右侧分页控件 */}
      <Pagination
        total={total}
        currentPage={currentPage}
        pageSize={pageSize}
        onPageChange={onPageChange}
        size={isMobile ? 'small' : 'default'}
        showQuickJumper={isMobile}
      />
    </>
  );
};

// 模型定价筛选条件默认值
const DEFAULT_PRICING_FILTERS = {
  search: '',
  showWithRecharge: false,
  currency: 'USD',
  showRatio: false,
  viewMode: 'card',
  tokenUnit: 'M',
  filterGroup: 'all',
  filterQuotaType: 'all',
  filterEndpointType: 'all',
  filterVendor: 'all',
  filterTag: 'all',
  currentPage: 1,
};

// 重置模型定价筛选条件
export const resetPricingFilters = ({
  handleChange,
  setShowWithRecharge,
  setCurrency,
  setShowRatio,
  setViewMode,
  setFilterGroup,
  setFilterQuotaType,
  setFilterEndpointType,
  setFilterVendor,
  setFilterTag,
  setCurrentPage,
  setTokenUnit,
}) => {
  handleChange?.(DEFAULT_PRICING_FILTERS.search);
  setShowWithRecharge?.(DEFAULT_PRICING_FILTERS.showWithRecharge);
  setCurrency?.(DEFAULT_PRICING_FILTERS.currency);
  setShowRatio?.(DEFAULT_PRICING_FILTERS.showRatio);
  setViewMode?.(DEFAULT_PRICING_FILTERS.viewMode);
  setTokenUnit?.(DEFAULT_PRICING_FILTERS.tokenUnit);
  setFilterGroup?.(DEFAULT_PRICING_FILTERS.filterGroup);
  setFilterQuotaType?.(DEFAULT_PRICING_FILTERS.filterQuotaType);
  setFilterEndpointType?.(DEFAULT_PRICING_FILTERS.filterEndpointType);
  setFilterVendor?.(DEFAULT_PRICING_FILTERS.filterVendor);
  setFilterTag?.(DEFAULT_PRICING_FILTERS.filterTag);
  setCurrentPage?.(DEFAULT_PRICING_FILTERS.currentPage);
};
