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

// 规则卡片、弹窗与完整规则页共用同一份文案，key 同时作为规则页锚点。
export const RULES = [
  {
    key: 'upgrade',
    title: '套餐购买',
    summary: '不限次数、随时购买、档位自由组合',
    icon: 'upgrade',
    body: [
      'Code Plan 月卡不限制购买次数，可随时购买任意档位。',
      '每购买一次即为一份独立套餐，拥有各自的有效期与额度。不同档位可同时持有，例如一份轻享版加一份专业版。',
    ],
  },
  {
    key: 'renewal',
    title: '叠加与消耗顺序',
    summary: '多份并行生效，优先扣最早到期的那份',
    icon: 'stack',
    body: [
      '多份套餐并行生效，新购买的套餐不会覆盖或延长原有套餐。',
      '调用时优先消耗最早购买（最早到期）的那份套餐额度；该份额度用尽或到期后，自动切换到下一份。',
      '套餐不支持自动续费，到期后额度失效，需要继续使用请再次购买。',
    ],
  },
  {
    key: 'usage',
    title: '用量与额度',
    summary: '每周额度、参考用量与超额处理方式',
    icon: 'chart',
    body: [
      '套餐额度按周发放，当周未用完的额度不累计至下一周；月总额度为各周额度之和。',
      '不同模型按实际调用单价扣减额度；生图与视频模型不在月卡额度范围内；额度用尽后可再次购买同档月卡，或另购更高档位套餐。',
      '参考用量按整档额度用于单一模型、输入缓存命中率 96%、输出占比 5% 测算，实际以调用记录与账单为准。',
    ],
  },
  {
    key: 'keys',
    title: 'Key 与使用范围',
    summary: '支持工具、默认分组与 Key 使用规则',
    icon: 'key',
    body: [
      '订阅 Key 适用于 default 默认分组下的 GPT、Claude、DeepSeek、Gemini、GLM、Grok、Kimi、MiniMax、Qwen 等模型系列，可用于支持对应 API 协议的开发工具、AI 客户端和 CLI 工具。',
      '密钥仅限本人使用，不得转让、共享或拆分转售；密钥不得用于对外二次销售或打包为其他产品。',
    ],
    note: '套餐额度与标准 API 余额的关系、Key 数量及使用边界待确认。',
  },
];
