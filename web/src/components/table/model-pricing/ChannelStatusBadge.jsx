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
import { useTranslation } from 'react-i18next';

const STATUS_META = {
  available: { color: 'green', label: 'Available' },
  partial: { color: 'orange', label: 'Partially available' },
  unavailable: { color: 'red', label: 'Unavailable' },
};

const ChannelStatusBadge = ({ statuses, selectedGroup = 'all' }) => {
  const { t } = useTranslation('upstreamMonitor');
  const status =
    selectedGroup === 'all' ? statuses?.all : statuses?.[selectedGroup];
  const meta = STATUS_META[status?.status] || {
    color: 'grey',
    label: 'Unknown',
  };
  const tooltip = status
    ? `${t('Available channels: {{available}} / {{total}}', {
        available: status.available_channels,
        total: status.total_channels,
      })}. ${t(
        'Based on your model channel routing status; this is not a live probe.',
      )}`
    : t('No channel status is available for this model and group.');

  return (
    <Tooltip content={tooltip}>
      <Tag color={meta.color} size='small' className='whitespace-nowrap'>
        {t(meta.label)}
      </Tag>
    </Tooltip>
  );
};

export default ChannelStatusBadge;
