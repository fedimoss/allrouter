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

import React, { useEffect, useState } from 'react';
import { Select, Table, Typography } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { getUpstreamMonitorFreshness } from '../../../../../hooks/channels/upstreamMonitorUtils';
import MonitorHistory, {
  dateTime,
  ServingState,
  statusTag,
} from '../../../channels/UpstreamMonitorHistory';
import {
  upstreamPerformance,
  upstreamWindowMinutes,
} from './modelPerformanceUtils';
import PerformanceDashboard from './PerformanceDashboard';

const Schedules = ({ schedules, t }) => {
  const groupColumn = {
    title: t('Group'),
    dataIndex: 'groups',
    render: (groups) => groups?.join(', ') || '—',
  };
  const healthColumn = {
    title: t('Health'),
    dataIndex: 'status',
    render: (value) => statusTag(value, t),
  };
  const scheduleColumns = [
    groupColumn,
    healthColumn,
    {
      title: t('Probe enabled'),
      render: (_, source) => {
        const enabled = source.schedule?.enabled;
        return enabled == null ? '—' : t(enabled ? 'Enabled' : 'Disabled');
      },
    },
    {
      title: t('Probe interval (minutes)'),
      render: (_, source) => source.schedule?.interval_minutes ?? '—',
    },
    {
      title: t('Next probe'),
      render: (_, source) =>
        source.schedule?.enabled === false
          ? '—'
          : dateTime(source.schedule?.next_run_at),
    },
  ];

  return (
    <>
      <Typography.Text type='secondary'>
        {t('A probe schedule does not indicate current health.')}
      </Typography.Text>
      <Table
        columns={scheduleColumns}
        dataSource={schedules.map((source, index) => ({
          ...source,
          key: index,
        }))}
        rowKey='key'
        size='small'
        pagination={false}
        scroll={{ x: 610 }}
      />
    </>
  );
};

const UpstreamDetails = ({ source, t }) => {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 30000);
    return () => clearInterval(timer);
  }, []);
  const { dataThrough, stale } = getUpstreamMonitorFreshness(source, now);
  return (
    <div className='space-y-1.5 text-xs text-[var(--semi-color-text-2)]'>
      <div className='flex flex-wrap items-center gap-x-3 gap-y-1'>
        <span>
          {t('Reported health for the selected time window')}{' '}
          {statusTag(source.status, t)}
        </span>
        {source.score != null && (
          <span>
            {t('Score')} {source.score.toFixed(1)}
          </span>
        )}
        <ServingState serving={source.serving} t={t} />
      </div>
      <div>
        {dataThrough == null
          ? t(
              'Upstream data time is unavailable. Fetch time does not indicate when the upstream was measured.',
            )
          : `${t('Upstream data through')} ${dateTime(dataThrough)}`}
        {source.coverage?.bucket_seconds > 0 && (
          <span>
            {' '}
            ·{' '}
            {source.coverage.bucket_seconds % 60 === 0
              ? t('One point every {{minutes}} min', {
                  minutes: source.coverage.bucket_seconds / 60,
                })
              : t('Bucket size: {{seconds}} s', {
                  seconds: source.coverage.bucket_seconds,
                })}
          </span>
        )}
      </div>
      {stale && (
        <div className='text-[var(--semi-color-warning)]'>
          {t(
            'Upstream data is delayed. These results do not describe current availability.',
          )}
        </div>
      )}
      {source.coverage?.coverage_complete === false && (
        <div className='text-[var(--semi-color-warning)]'>
          {t('Upstream time coverage is incomplete.')}
        </div>
      )}
    </div>
  );
};

const ModelUpstreamMonitor = ({ sources }) => {
  const { t } = useTranslation('upstreamMonitor');
  const [selected, setSelected] = useState(0);
  const metrics = sources.filter((s) => s.kind === 'metrics');
  const schedules = sources.filter((s) => s.kind === 'schedule');
  const selectedIndex = metrics[selected] ? selected : 0;
  const source = metrics[selectedIndex];
  const rows = metrics.map(upstreamPerformance);
  const active = rows[selectedIndex];

  return (
    <section className='space-y-3' data-testid='model-performance-data'>
      {source && (
        <>
          <PerformanceDashboard
            groups={rows}
            summary={active}
            upstream
            minutes={upstreamWindowMinutes(source.coverage)}
            bucketSeconds={source.coverage?.bucket_seconds || null}
            t={t}
            selector={
              metrics.length > 1 && (
                <Select
                  aria-label={t('Performance group')}
                  size='small'
                  value={selectedIndex}
                  onChange={setSelected}
                  style={{ maxWidth: '100%' }}
                  optionList={rows.map((row, i) => ({
                    value: i,
                    label: row.group,
                  }))}
                />
              )
            }
            details={<UpstreamDetails source={source} t={t} />}
          />
          <details className='text-sm'>
            <summary className='cursor-pointer mb-2'>
              {t('Upstream health history')}
            </summary>
            <MonitorHistory item={source} t={t} />
          </details>
        </>
      )}
      {schedules.length > 0 && <Schedules schedules={schedules} t={t} />}
    </section>
  );
};

export default ModelUpstreamMonitor;
