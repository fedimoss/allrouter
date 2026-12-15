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
  healthy: { color: 'green', label: 'Upstream healthy' },
  warning: { color: 'orange', label: 'Upstream warning' },
  critical: { color: 'red', label: 'Upstream critical' },
  unknown: { color: 'grey', label: 'Upstream unknown' },
};

const UpstreamMonitorStatusBadge = ({ statuses, selectedGroup = 'all' }) => {
  const { t } = useTranslation('upstreamMonitor');
  const status = statuses?.[selectedGroup];
  if (!status?.configured_sources) return null;

  const scheduleOnly = status.scheduled_sources > 0 && !status.observed_sources;
  const meta = STATUS_META[status.status] || STATUS_META.unknown;
  const tooltip = [
    t(
      'Published by the configured upstream monitor and independent from local channel routing and passive performance data.',
    ),
    t(
      'Configured: {{configured}}, observed: {{observed}}, failed: {{failed}}.',
      {
        configured: status.configured_sources,
        observed: status.observed_sources ?? 0,
        failed: status.failed_sources ?? 0,
      },
    ),
    scheduleOnly && t('A probe schedule does not indicate current health.'),
  ]
    .filter(Boolean)
    .join(' ');

  return (
    <Tooltip content={tooltip}>
      <Tag color={meta.color} size='small' className='whitespace-nowrap'>
        {scheduleOnly ? t('Upstream schedule') : t(meta.label)}
      </Tag>
    </Tooltip>
  );
};

export default UpstreamMonitorStatusBadge;
