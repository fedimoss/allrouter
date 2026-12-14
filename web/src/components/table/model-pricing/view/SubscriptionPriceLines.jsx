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

import React from 'react';
import { Tag, Tooltip } from '@douyinfe/semi-ui';
import { IconHelpCircle } from '@douyinfe/semi-icons';
import { getCurrencyConfig, parseTiersFromExpr } from '../../../../helpers';
import { BILLING_PRICING_VARS } from '../../../../constants';

const formatFactor = (factor) => {
  if (!Number.isFinite(factor)) return '-';
  const digits = Math.abs(factor) >= 1 ? 2 : 4;
  return factor.toFixed(digits).replace(/\.?0+$/, '');
};

export function renderDynamicSubscriptionPrices(line, t) {
  const tiers = parseTiersFromExpr(line?.billingExpr || '');
  const ratio = Number(line?.usedGroupRatio);
  const factor = Number(line?.factor);
  const multiplier =
    (Number.isFinite(ratio) ? ratio : 1) *
    (Number.isFinite(factor) ? factor : 1);
  const fields = BILLING_PRICING_VARS.filter((item) =>
    tiers.some((tier) => Number(tier[item.field]) > 0),
  );
  if (tiers.length === 0 || fields.length === 0) {
    return t('约 ×{{factor}}', { factor: formatFactor(line?.factor) });
  }
  const { symbol, rate } = getCurrencyConfig();
  return (
    <div className='space-y-2'>
      {tiers.map((tier, index) => (
        <div key={`${tier.label || 'tier'}-${index}`}>
          <Tag color='blue' size='small' shape='circle'>
            {tier.label || t('默认')}
          </Tag>
          <div className='space-y-1 mt-1'>
            {fields.map((item) => {
              const amount = Number(tier[item.field]) * multiplier;
              if (!(amount > 0)) return null;
              return (
                <div key={item.field}>
                  <div className='font-semibold text-orange-600'>
                    {t(item.label)} {symbol}
                    {(amount * rate).toFixed(4)}
                  </div>
                  <div className='text-xs text-gray-500'> / 1M tokens</div>
                </div>
              );
            })}
          </div>
        </div>
      ))}
    </div>
  );
}

const renderLine = (line, t) => {
  if (line.unlimited) return t('不限量');
  if (line.kind === 'dynamic') {
    return null;
  }
  if (line.kind === 'call') {
    return `${line.callPrice} / ${t('次')}`;
  }
  if (line.kind === 'second') {
    return (line.resolutionPrices || [])
      .map((item) => `${item.resolution} ${item.price} / ${t('秒')}`)
      .join(' · ');
  }
  if (line.kind === 'token') {
    const unit = ` / 1${line.unitLabel || 'M'} Tokens`;
    const parts = [`${t('输入')} ${line.inputPrice}${unit}`];
    if (line.completionPrice) {
      parts.push(`${t('输出')} ${line.completionPrice}${unit}`);
    }
    return parts.join(' · ');
  }
  return '';
};

const SubscriptionPriceLines = ({ lines, t }) => {
  if (!Array.isArray(lines) || lines.length === 0) return null;
  return (
    <div className='mt-2 space-y-1 text-xs text-gray-500'>
      <div className='flex items-center gap-1'>
        <span>{t('订阅折算')}</span>
        <Tooltip
          content={t(
            '按套餐售价和有效期内可消耗额度估算，月按 30 天、年按 365 天。这不是另一套标价，也不改变实际扣费。',
          )}
        >
          <IconHelpCircle className='text-gray-400' size='small' />
        </Tooltip>
      </div>
      {lines.map((line) => {
        const summary = renderLine(line, t);
        const dynamicPrices =
          !line.unlimited && line.kind === 'dynamic'
            ? renderDynamicSubscriptionPrices(line, t)
            : null;
        return (
          <div key={line.id ?? line.title}>
            <div>
              <span>{line.title}</span>
              {line.groupLabel
                ? ` (${t('按 {{group}} 分组', { group: line.groupLabel })})`
                : ''}
              {summary ? ` ${summary}` : ''}
            </div>
            {dynamicPrices}
          </div>
        );
      })}
    </div>
  );
};

export default SubscriptionPriceLines;
