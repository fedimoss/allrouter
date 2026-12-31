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

export const COOPERATION_APPLICATION_PATH = '/cooperationApplication';

// Code Plan 月卡介绍页路由。
export const CODE_PLAN_PATH = '/code-plan';

// Code Plan 完整规则页路由，通过 hash 定位具体章节。
export const CODE_PLAN_RULES_PATH = '/code-plan/rules';

export const CODE_PLAN_HOSTNAME = 'tokeasy.ai';

// 首页"订阅套餐"入口必须同时满足:站点配置了已启用的套餐,且访问域名精确匹配 tokeasy.ai。
// 入口直接指向 Code Plan 介绍页,无论是否登录;任一条件不满足都不渲染该入口。
// 测试阶段暂不限制域名；上线时同时取消下面两处注释即可恢复双条件。
export function hasSubscriptionPlanNav(
  status,
  // hostname = window.location.hostname,
) {
  return (
    // hostname === CODE_PLAN_HOSTNAME &&
    Boolean(status?.subscription_plan_enabled)
  );
}
