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
import { Space, Tag, Tooltip, Typography } from '@douyinfe/semi-ui';
import {
  monitorHistoryBuckets,
  observedMetrics,
} from '../../../hooks/channels/upstreamMonitorUtils';

const STATUS = {
  healthy: {
    label: 'Healthy',
    color: 'green',
    fill: 'var(--semi-color-success)',
  },
  warning: {
    label: 'Warning',
    color: 'orange',
    fill: 'var(--semi-color-warning)',
  },
  critical: {
    label: 'Critical',
    color: 'red',
    fill: 'var(--semi-color-danger)',
  },
  unknown: {
    label: 'Unknown',
    color: 'grey',
    fill: 'var(--semi-color-fill-2)',
  },
};
export const percent = (value) =>
  value == null ? '—' : `${(value * 100).toFixed(1)}%`;
export const latency = (value) =>
  value == null ? '—' : `${(value / 1000).toFixed(2)} s`;
export const dateTime = (value) => {
  if (value == null || value === '') return '—';
  const date = new Date(value);
  return Number.isFinite(date.getTime()) ? date.toLocaleString() : '—';
};
const statusInfo = (status) => STATUS[status] || STATUS.unknown;
export const statusTag = (status, t) => {
  const info = statusInfo(status);
  return <Tag color={info.color}>{t(info.label)}</Tag>;
};

export const ServingState = ({ serving, t }) => {
  if (!serving) return null;
  const label =
    serving.state === 'available'
      ? t('Serving')
      : serving.state === 'unavailable'
        ? t('Not serving')
        : t('Unknown');
  return (
    <span>
      {t('Last service check')}: {label}
      {serving.checked_at && ' · ' + dateTime(serving.checked_at)}
    </span>
  );
};

const MonitorHistory = ({ item, t }) => {
  const buckets = monitorHistoryBuckets(item);
  return (
    <div className='space-y-3'>
      {!!buckets.length && (
        <div>
          <Typography.Text strong>
            {t('Upstream health history')}
          </Typography.Text>
          <div className='flex gap-1 mt-2' style={{ overflowX: 'auto' }}>
            {buckets.map((bucket, index) => (
              <Tooltip
                key={`${bucket.time}-${index}`}
                content={
                  <div>
                    <div>
                      {dateTime(bucket.time)} ·{' '}
                      {t(statusInfo(bucket.status).label)}
                    </div>
                    <div>
                      {t('Success rate')}:{' '}
                      {percent(observedMetrics(bucket.metrics).success_rate)}
                    </div>
                    <div>
                      {t('Error rate')}:{' '}
                      {percent(observedMetrics(bucket.metrics).error_rate)}
                    </div>
                    <div>
                      {t('Average latency')}:{' '}
                      {latency(bucket.metrics?.duration?.avg_ms)}
                    </div>
                    {bucket.metrics?.tps != null && (
                      <div>TPS: {bucket.metrics.tps.toFixed(1)}</div>
                    )}
                    {bucket.metrics?.cache_rate != null && (
                      <div>
                        {t('Cache rate')}: {percent(bucket.metrics.cache_rate)}
                      </div>
                    )}
                    <div>
                      {observedMetrics(bucket.metrics).ttft?.p50_ms != null
                        ? `TTFT P50: ${latency(observedMetrics(bucket.metrics).ttft?.p50_ms)}`
                        : `TTFT Avg: ${latency(observedMetrics(bucket.metrics).ttft?.avg_ms)}`}
                    </div>
                  </div>
                }
              >
                <span
                  tabIndex={0}
                  aria-label={`${dateTime(bucket.time)} ${t(statusInfo(bucket.status).label)}`}
                  style={{
                    background: statusInfo(bucket.status).fill,
                    height: 24,
                    minWidth: 10,
                    flex: 1,
                    borderRadius: 3,
                  }}
                />
              </Tooltip>
            ))}
          </div>
          <div className='flex justify-between mt-1 text-xs text-gray-500'>
            <span>{dateTime(buckets[0]?.time)}</span>
            <span>{dateTime(buckets[buckets.length - 1]?.time)}</span>
          </div>
        </div>
      )}
      {!!item.quality_buckets?.length && (
        <div>
          <Typography.Text strong>{t('Quality probe history')}</Typography.Text>
          <div className='flex gap-1 mt-2' style={{ overflowX: 'auto' }}>
            {item.quality_buckets.map((bucket, index) => (
              <Tooltip
                key={`${bucket.time}-${index}`}
                content={`${dateTime(bucket.time)} · ${t('Checked / degraded')}: ${bucket.checked} / ${bucket.degraded}`}
              >
                <span
                  style={{
                    background: statusInfo(
                      bucket.checked > 0
                        ? bucket.degraded > 0
                          ? 'critical'
                          : 'healthy'
                        : 'unknown',
                    ).fill,
                    height: 16,
                    minWidth: 10,
                    flex: 1,
                    borderRadius: 3,
                  }}
                />
              </Tooltip>
            ))}
          </div>
        </div>
      )}
      {item.models?.length > 0 && (
        <div className='break-words'>{item.models.join(', ')}</div>
      )}
      <Space wrap>
        <ServingState serving={item.serving} t={t} />
        {observedMetrics(item.metrics).raw_success_rate != null && (
          <span>
            {t('Raw success rate')}: {percent(item.metrics.raw_success_rate)}
          </span>
        )}
        <span>
          {t('Cache rate')}: {percent(observedMetrics(item.metrics).cache_rate)}
        </span>
        <span>
          TTFT P95: {latency(observedMetrics(item.metrics).ttft?.p95_ms)}
        </span>
        <span>
          {t('Average duration')}:{' '}
          {latency(observedMetrics(item.metrics).duration?.avg_ms)}
        </span>
        <span>
          {t('Requests reported by upstream')}:{' '}
          {item.metrics?.has_requests && item.metrics.request_count === 0
            ? '—'
            : (item.metrics?.request_count ?? '—')}
        </span>
      </Space>
    </div>
  );
};

export default MonitorHistory;
