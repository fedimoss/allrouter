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
import { Typography, Toast } from '@douyinfe/semi-ui';
import { Box } from 'lucide-react';
import { getLobeHubIcon } from '../../../../../helpers';

const ModelHeader = ({ modelData, t }) => {
  if (!modelData) return null;
  const {
    model_name: name,
    icon,
    vendor_icon,
    vendor_name,
    billing_mode,
    quota_type,
  } = modelData;
  const billing =
    billing_mode === 'tiered_expr'
      ? t('动态计费')
      : billing_mode === 'per_second'
        ? t('按秒计费')
        : quota_type === 1
          ? t('按次计费')
          : quota_type === 0
            ? t('按量计费')
            : null;

  return (
    <div className='min-w-0'>
      <div className='flex items-center gap-2.5'>
        <span className='shrink-0'>
          {icon || vendor_icon ? (
            getLobeHubIcon(icon || vendor_icon, 21)
          ) : (
            <Box size={20} />
          )}
        </span>
        <Typography.Paragraph
          className='!mb-0 !text-xl !font-bold !font-mono !whitespace-normal break-all'
          copyable={{
            content: name || '',
            onCopy: () => Toast.success({ content: t('已复制模型名称') }),
          }}
        >
          {name || t('未知模型')}
        </Typography.Paragraph>
      </div>
      <div className='mt-1 flex items-center gap-2 text-xs font-normal text-[var(--semi-color-text-2)]'>
        {vendor_name}
        {vendor_name && billing && <span aria-hidden>·</span>}
        <span
          className={
            billing_mode === 'tiered_expr'
              ? 'text-[var(--semi-color-warning)]'
              : ''
          }
        >
          {billing}
        </span>
      </div>
    </div>
  );
};

export default ModelHeader;
