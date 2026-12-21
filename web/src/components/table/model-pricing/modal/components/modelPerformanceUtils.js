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

import { observedMetrics } from '../../../../../hooks/channels/upstreamMonitorUtils';

export const performanceValue = (value) =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0
    ? value
    : null;

export const formatPerformanceLatency = (value, available = true) => {
  const number = available ? performanceValue(value) : null;
  if (number === null) return '—';
  return number >= 1000
    ? `${(number / 1000).toFixed(2)} s`
    : `${Math.round(number)} ms`;
};

export const formatPerformanceRate = (value) => {
  const number = performanceValue(value);
  return number !== null && number <= 100 ? `${number.toFixed(2)}%` : '—';
};

export const formatTps = (row) =>
  row?.has_tps === false || performanceValue(row?.avg_tps) === null
    ? '—'
    : `${row.avg_tps.toFixed(1)} t/s`;

export const highestTpsGroup = (groups) =>
  (Array.isArray(groups) ? groups : []).reduce((best, row) => {
    if (formatTps(row) === '—') return best;
    return best === null || row.avg_tps > best.avg_tps ? row : best;
  }, null);

const hasMeasurement = (point, field) => {
  if (performanceValue(point?.ts) === null) return false;
  if (field === 'avg_ttft_ms' && point.has_ttft === false) return false;
  const value = performanceValue(point[field]);
  return value !== null && (field !== 'success_rate' || value <= 100);
};

// Align bar counts, not timestamps: groups can receive traffic at different
// times. A group without observations must not hide the other histories.
export const alignGroupSeries = (groups, limit = 48) => {
  if (!Array.isArray(groups)) return [];

  let count = limit;
  const histories = groups.map(({ series }) => {
    const points = new Map();
    for (const point of Array.isArray(series) ? series : []) {
      if (hasMeasurement(point, 'success_rate')) points.set(point.ts, point);
    }
    if (points.size > 0) count = Math.min(count, points.size);
    return [...points.values()].sort((a, b) => a.ts - b.ts);
  });

  return groups.map((group, index) => ({
    ...group,
    series: count > 0 ? histories[index].slice(-count) : [],
  }));
};

export const performanceThroughput = (row) => {
  const tps = formatTps(row);
  if (tps !== '—') return { metric: 'tps', value: tps };
  const cacheRate = formatPerformanceRate(row?.cache_rate);
  return {
    metric: cacheRate !== '—' ? 'cache_rate' : 'tps',
    value: cacheRate,
  };
};

const asPercentage = (rate) =>
  performanceValue(rate) !== null && rate <= 1 ? rate * 100 : null;

// Matrix rates are fractions. Local rates and chart axes use percentages.
const upstreamValues = (metrics) => {
  const sample = observedMetrics(metrics);
  const tps = performanceValue(sample.tps);
  return {
    avg_ttft_ms:
      performanceValue(sample.ttft?.avg_ms) ??
      performanceValue(sample.ttft?.p50_ms),
    avg_latency_ms:
      performanceValue(sample.duration?.avg_ms) ??
      performanceValue(sample.duration?.p50_ms),
    success_rate: asPercentage(sample.success_rate),
    cache_rate: asPercentage(sample.cache_rate),
    error_rate: asPercentage(sample.error_rate),
    avg_tps: tps,
    has_tps: tps !== null,
  };
};

export const upstreamPerformance = (source) => ({
  group: source.groups?.join(', ') || '—',
  ...upstreamValues(source.metrics),
  series: (source.buckets || []).map((bucket) => ({
    ts: Date.parse(bucket.time) / 1000,
    status: bucket.status,
    ...upstreamValues(bucket.metrics),
  })),
});

export const upstreamWindowMinutes = (coverage) => {
  const duration =
    Date.parse(coverage?.requested_end) - Date.parse(coverage?.requested_start);
  return Number.isFinite(duration) && duration >= 60000
    ? Math.round(duration / 60000)
    : null;
};

// Keep every group as its own series. An unweighted mean of percentages or
// latency summaries would misrepresent groups with very different traffic.
export const performanceSeries = (groups, field) =>
  groups
    .flatMap((group) =>
      (Array.isArray(group.series) ? group.series : [])
        .filter((point) => hasMeasurement(point, field))
        .map((point) => ({
          ts: point.ts,
          value: point[field],
          group: group.group,
        })),
    )
    .sort((a, b) => a.ts - b.ts || a.group.localeCompare(b.group));

export const degradedPerformanceBuckets = (groups) =>
  performanceSeries(groups, 'success_rate').filter((point) => point.value < 100)
    .length;

// Matrix reports its own thresholds. A sub-100% bucket can still be healthy.
export const unhealthyUpstreamBuckets = (row) =>
  row.series.filter((p) => p.status === 'warning' || p.status === 'critical')
    .length;

// An explicit null splits a line across unobserved buckets; the chart must not
// imply continuous availability when there was no traffic.
export const performanceChartSeries = (groups, field, bucketSeconds = 3600) => {
  return groups.flatMap((group) => {
    const points = performanceSeries([group], field);
    const interval = bucketSeconds > 0 ? bucketSeconds : Infinity;
    const times = !bucketSeconds
      ? new Map(group.series.map((point, index) => [point.ts, index]))
      : null;
    return points.flatMap((point, index) => {
      const previous = points[index - 1];
      const missing =
        previous &&
        (point.ts - previous.ts > interval ||
          (times && times.get(point.ts) - times.get(previous.ts) > 1));
      return missing
        ? [
            {
              ts:
                previous.ts + Math.min(interval, (point.ts - previous.ts) / 2),
              value: null,
              group: point.group,
            },
            point,
          ]
        : [point];
    });
  });
};
