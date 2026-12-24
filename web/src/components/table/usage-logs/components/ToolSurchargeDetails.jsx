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
import { useTranslation } from 'react-i18next';
import { getQuotaPerUnit, renderQuota } from '../../../../helpers';
import { toolSurchargeSummary } from './toolSurchargeUtils';

export default function ToolSurchargeDetails({ other }) {
  const { t } = useTranslation();
  const { items, ratio, total } = toolSurchargeSummary(
    other?.tool_surcharges,
    other?.group_ratio,
    other?.user_group_ratio,
  );
  if (!items.length) return null;
  const formatAmount = (amount) => renderQuota(amount * getQuotaPerUnit(), 6);
  return (
    <div
      style={{ marginTop: 8, whiteSpace: 'normal', overflowWrap: 'anywhere' }}
    >
      <strong>{t('Tool fees (included in total)')}</strong>
      {items.map((item) => (
        <div key={item.name}>
          {item.name}: {item.count} / 1000 × {'$'}
          {item.price} × {ratio} = {formatAmount(item.amount)}
        </div>
      ))}
      <div>
        {t('Tool fee subtotal')}: {formatAmount(total)}
      </div>
    </div>
  );
}
