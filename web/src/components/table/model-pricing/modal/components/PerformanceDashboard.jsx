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

import React, { useMemo } from 'react';
import { Tooltip } from '@douyinfe/semi-ui';
import { VChart } from '@visactor/react-vchart';
import { AlertTriangle, HeartPulse, Timer, Zap } from 'lucide-react';
import {
  alignGroupSeries,
  degradedPerformanceBuckets,
  formatPerformanceLatency,
  formatPerformanceRate,
  formatTps,
  highestTpsGroup,
  performanceChartSeries,
  performanceMetricColumns,
  performanceThroughput,
  performanceValue,
  unhealthyUpstreamBuckets,
  windowSuccessRate,
} from './modelPerformanceUtils';

const SectionTitle = ({ icon: Icon, title, description, accent }) => (
  <div className='flex flex-wrap items-center justify-between gap-2 mb-2'>
    <div className='flex items-center gap-2 min-w-0'>
      <Icon size={14} className='shrink-0 text-[var(--semi-color-text-2)]' />
      <div>
        <h3 className='font-semibold text-sm'>{title}</h3>
        <div className='text-xs text-[var(--semi-color-text-2)]'>
          {description}
        </div>
      </div>
    </div>
    {accent}
  </div>
);

const rateColor = (rate) => {
  if (performanceValue(rate) === null || rate > 100)
    return 'var(--semi-color-text-2)';
  return rate >= 90 ? '#0ab981' : rate >= 70 ? '#ed8a19' : '#e95252';
};

const MetricCard = ({ icon: Icon, label, value, color, hint }) => (
  <div className='min-w-0 rounded-2xl border border-[var(--semi-color-border)] p-2 sm:p-3'>
    <div className='flex items-center gap-1.5 text-xs text-[var(--semi-color-text-1)]'>
      <Icon size={13} className='hidden sm:block' />
      {label}
    </div>
    <div
      className='mt-1.5 font-mono text-sm sm:text-lg font-bold tabular-nums'
      style={{ color }}
    >
      {value}
    </div>
    {hint && (
      <div className='hidden sm:block mt-1 text-xs text-[var(--semi-color-text-2)]'>
        {hint}
      </div>
    )}
  </div>
);

const RateHistory = ({ row }) => {
  const hasRate =
    performanceValue(row.success_rate) !== null && row.success_rate <= 100;
  return (
    <div className='flex items-center gap-2'>
      {hasRate && row.series?.length > 0 && (
        <div className='flex shrink-0 gap-px items-end w-20 sm:w-24 h-3'>
          {row.series.map(({ ts, success_rate: rate }) => (
            <Tooltip
              key={ts}
              content={`${new Date(ts * 1000).toLocaleString()} · ${formatPerformanceRate(rate)}`}
            >
              <span
                className='flex-1 min-w-0 rounded-sm'
                style={{
                  background: rateColor(rate),
                  height: 4 + 8 * Math.pow(rate / 100, 5),
                }}
              />
            </Tooltip>
          ))}
        </div>
      )}
      <span style={{ color: rateColor(row.success_rate) }}>
        {formatPerformanceRate(row.success_rate)}
      </span>
    </div>
  );
};

const PerformanceTable = ({ groups, selected, upstream, t }) => {
  const { hasTps, hasCacheRate } = performanceMetricColumns(groups);
  const columns = [
    {
      title: t('Group'),
      render: (row) => (
        <span className='text-[var(--semi-color-primary)] font-medium break-all'>
          {row.group}
        </span>
      ),
    },
    ...(hasTps
      ? [
          {
            title: 'TPS',
            render: (row) => formatTps(row),
          },
        ]
      : []),
    ...(hasCacheRate
      ? [
          {
            title: t('Cache rate'),
            render: (row) => formatPerformanceRate(row?.cache_rate),
          },
        ]
      : []),
    {
      title: t('Average TTFT'),
      render: (row) =>
        formatPerformanceLatency(row.avg_ttft_ms, row.has_ttft !== false),
    },
    {
      title: t('Average latency'),
      render: (row) => formatPerformanceLatency(row.avg_latency_ms),
    },
    ...(upstream
      ? [
          {
            title: t('Error rate'),
            render: (row) => formatPerformanceRate(row.error_rate),
          },
        ]
      : []),
    { title: t('Success rate'), render: (row) => <RateHistory row={row} /> },
  ];
  return (
    <div className='rounded-2xl border border-[var(--semi-color-border)] overflow-auto max-h-80'>
      <table className='w-full text-sm text-right tabular-nums'>
        <thead className='hidden md:table-header-group sticky top-0 bg-[var(--semi-color-bg-1)] text-[var(--semi-color-text-1)]'>
          <tr>
            {columns.map(({ title }) => (
              <th
                key={title}
                className='px-3 py-2 first:text-left last:text-left font-medium'
              >
                {title}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className='block md:table-row-group'>
          {groups.map((row, index) => (
            <tr
              key={upstream ? index : row.group}
              className={`block md:table-row p-3 border-t first:border-t-0 md:first:border-t border-[var(--semi-color-border)] ${groups.length > 1 && row === selected ? 'bg-[var(--semi-color-primary-light-default)]' : ''}`}
            >
              {columns.map(({ title, render }) => (
                <td
                  key={title}
                  className='flex justify-between items-center gap-2 md:table-cell py-1 md:px-3 md:py-4 first:text-left last:text-left'
                >
                  <span className='md:hidden shrink-0 text-[var(--semi-color-text-2)]'>
                    {title}
                  </span>
                  {render(row)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
};

const TrendChart = ({ groups, field, bucketSeconds, t }) => {
  const spec = useMemo(() => {
    const values = performanceChartSeries(groups, field, bucketSeconds);
    if (!values.length) return null;
    let first = values[0].ts;
    let last = first;
    let minimum = 100;
    for (const point of values) {
      first = Math.min(first, point.ts);
      last = Math.max(last, point.ts);
      if (point.value !== null) minimum = Math.min(minimum, point.value);
    }
    const step =
      bucketSeconds || (last - first) / Math.max(1, values.length - 1) || 1;
    const isRate = field === 'success_rate';
    const color = isRate ? '#05bd86' : '#2865ff';
    const tooltip = {
      title: { value: (datum) => new Date(datum.ts * 1000).toLocaleString() },
      content: [
        {
          key: (datum) => datum.group,
          value: (datum) =>
            isRate
              ? formatPerformanceRate(datum.value)
              : formatPerformanceLatency(datum.value),
        },
      ],
    };
    return {
      type: 'line',
      invalidType: 'break',
      height: 236,
      animation: false,
      background: 'transparent',
      padding: { left: 6, right: 24, top: 14, bottom: 6 },
      data: [{ id: 'performance', values }],
      xField: 'ts',
      yField: 'value',
      seriesField: 'group',
      color: [
        color,
        isRate ? '#2865ff' : '#05bd86',
        '#b65cdb',
        '#e78322',
        '#19a7b8',
      ],
      point: {
        visible: true,
        style: {
          size: 5,
          stroke: '#fff',
          lineWidth: 1,
          ...(isRate && groups.length === 1
            ? { fill: (datum) => rateColor(datum.value) }
            : {}),
        },
      },
      line: { style: { lineWidth: 2 } },
      legends: { visible: groups.length > 1, orient: 'bottom' },
      axes: [
        {
          orient: 'bottom',
          type: 'linear',
          nice: false,
          zero: false,
          min: first === last ? first - step : first,
          max: first === last ? last + step : last,
          tick: {
            visible: false,
            forceTickCount:
              first === last
                ? 3
                : Math.max(
                    2,
                    Math.min(25, Math.round((last - first) / step) + 1),
                  ),
          },
          label: {
            formatMethod: (value) =>
              new Date(Number(value) * 1000).toLocaleTimeString([], {
                hour: '2-digit',
                minute: '2-digit',
                hour12: false,
              }),
            style: { fill: '#87909e', fontSize: 10 },
          },
          grid: { visible: false },
        },
        {
          orient: 'left',
          type: 'linear',
          ...(isRate
            ? {
                zero: false,
                nice: false,
                min: Math.min(95, Math.floor(minimum / 5) * 5),
                max: 100,
              }
            : { min: 0 }),
          tick: { visible: false, tickCount: 5 },
          label: {
            formatMethod: (value) => (isRate ? value + '%' : value + ' ms'),
            style: { fill: '#87909e', fontSize: 10 },
          },
          domainLine: { visible: false },
          grid: {
            style: { stroke: 'rgba(134,144,158,0.28)', lineDash: [3, 3] },
          },
        },
      ],
      tooltip: { mark: tooltip, dimension: tooltip },
    };
  }, [groups, field, bucketSeconds]);
  if (!spec)
    return (
      <div className='py-6 text-center text-sm text-[var(--semi-color-text-2)]'>
        {t('No samples for this metric.')}
      </div>
    );
  return (
    <div data-testid={field} style={{ height: 236 }}>
      <VChart spec={spec} />
    </div>
  );
};

const PerformanceDashboard = ({
  groups,
  summary,
  upstream = false,
  minutes,
  bucketSeconds,
  selector,
  details,
  t,
}) => {
  // Each upstream row represents a separate monitor window. Never combine
  // rates or latencies from different matrices without sample weights.
  const chartGroups = upstream ? [summary] : groups;
  const degraded = upstream
    ? unhealthyUpstreamBuckets(summary)
    : degradedPerformanceBuckets(chartGroups);
  const windowLabel = minutes ? t('{{minutes}} min', { minutes }) : '';
  const tableGroups = alignGroupSeries(groups);
  const summaryRate = upstream
    ? windowSuccessRate(summary)
    : summary?.success_rate;
  const throughput = performanceThroughput(
    upstream ? summary : highestTpsGroup(groups),
  );
  const degradedText = upstream
    ? t('Upstream warnings or critical periods: {{count}}', { count: degraded })
    : t('Degraded group time buckets: {{count}}', { count: degraded });
  return (
    <div className='space-y-5'>
      {selector && (
        <div className='flex flex-wrap items-center justify-end gap-2 text-xs text-[var(--semi-color-text-2)]'>
          <span className='shrink-0'>{t('Performance group')}</span>
          {selector}
        </div>
      )}
      <div className='grid grid-cols-3 gap-2' data-testid='performance-summary'>
        <MetricCard
          icon={Zap}
          label={throughput.metric === 'tps' ? 'TPS' : t('Cache rate')}
          value={throughput.value}
          hint={
            throughput.metric === 'tps'
              ? t('Output tokens per second')
              : windowLabel
          }
        />
        <MetricCard
          icon={Timer}
          label={t('Average latency')}
          value={formatPerformanceLatency(summary?.avg_latency_ms)}
        />
        <MetricCard
          icon={HeartPulse}
          label={t('Success rate')}
          value={formatPerformanceRate(summaryRate)}
          color={rateColor(summaryRate)}
          hint={degraded > 0 ? degradedText : null}
        />
      </div>
      <div>
        <SectionTitle
          icon={HeartPulse}
          title={
            upstream
              ? t('Upstream group performance')
              : t('Per-group performance')
          }
          description={
            upstream
              ? t('Upstream group metrics may cover multiple models.')
              : t('Average latency, TTFT, TPS, and success rate')
          }
        />
        <PerformanceTable
          groups={tableGroups}
          selected={tableGroups[groups.indexOf(summary)] || summary}
          upstream={upstream}
          t={t}
        />
        {details && <div className='mt-3'>{details}</div>}
      </div>
      <div>
        <SectionTitle
          icon={Timer}
          title={
            upstream
              ? [t('Latency trend'), windowLabel].filter(Boolean).join(' · ')
              : t('Latency trend (last 24h)')
          }
          description={t('Average TTFT')}
        />
        <TrendChart
          groups={chartGroups}
          field='avg_ttft_ms'
          bucketSeconds={bucketSeconds}
          t={t}
        />
      </div>
      <div>
        <SectionTitle
          icon={HeartPulse}
          title={
            upstream
              ? [t('Availability'), windowLabel].filter(Boolean).join(' · ')
              : t('Availability (last 24h)')
          }
          description={
            upstream
              ? t(
                  'Request success rate; missing time buckets have no observations.',
                )
              : t(
                  'Based on requests through this site. Business rejections and client cancellations are excluded; the current time bucket is included.',
                )
          }
          accent={
            degraded > 0 && (
              <span className='flex items-center gap-1 text-xs text-[var(--semi-color-warning)]'>
                <AlertTriangle size={13} />
                {degradedText}
              </span>
            )
          }
        />
        <TrendChart
          groups={chartGroups}
          field='success_rate'
          bucketSeconds={bucketSeconds}
          t={t}
        />
      </div>
    </div>
  );
};

export default PerformanceDashboard;
