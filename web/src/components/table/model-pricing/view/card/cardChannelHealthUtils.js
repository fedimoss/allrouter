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

export const DEFAULT_HEALTH_GROUP = 'default';
export const MAX_CARD_HEALTH_BARS = 24;

const finiteNonNegative = (value) =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0
    ? value
    : null;

const fractionToPercent = (value) => {
  const num = finiteNonNegative(value);
  if (num === null || num > 1) return null;
  return num * 100;
};

const percentValue = (value) => {
  const num = finiteNonNegative(value);
  if (num === null || num > 100) return null;
  return num;
};

const deriveStatusFromRate = (rate) => {
  const pct = percentValue(rate);
  if (pct === null) return 'unknown';
  if (pct >= 90) return 'healthy';
  if (pct >= 70) return 'warning';
  return 'critical';
};

export const formatCardRate = (rate) => {
  const pct = percentValue(rate);
  return pct !== null ? `${pct.toFixed(2)}%` : '—';
};

export const formatCardLatency = (ms) => {
  const num = finiteNonNegative(ms);
  if (num === null) return null;
  return num >= 1000 ? `${(num / 1000).toFixed(2)}s` : `${Math.round(num)}ms`;
};

export const formatCardTps = (tps) => {
  const num = finiteNonNegative(tps);
  if (num === null) return null;
  return `${num.toFixed(1)}t/s`;
};

export const formatCardThroughput = (tps, cacheRate, cacheLabel) => {
  const tpsText = formatCardTps(tps);
  if (tpsText !== null) return tpsText;
  const rate = percentValue(cacheRate);
  return rate !== null ? `${cacheLabel} ${formatCardRate(rate)}` : null;
};

export const healthBarTone = (bucket) => {
  if (!bucket) return 'idle';
  const pct = percentValue(bucket.successRate);
  if (pct !== null) {
    return deriveStatusFromRate(pct);
  }
  switch (bucket.status) {
    case 'healthy':
    case 'warning':
    case 'critical':
      return bucket.status;
    default:
      return 'idle';
  }
};

export const healthRateTone = (status, rate) => {
  const pct = percentValue(rate);
  if (pct !== null) {
    return deriveStatusFromRate(pct);
  }
  switch (status) {
    case 'healthy':
    case 'warning':
    case 'critical':
      return status;
    default:
      return 'unknown';
  }
};

const normalizePerformanceHealth = (entry) => {
  if (!entry || typeof entry !== 'object') return null;
  const successRate = fractionToPercent(entry.success_rate);
  const avgLatency = finiteNonNegative(entry.avg_latency_ms);
  const avgTtft = finiteNonNegative(entry.avg_ttft_ms);
  const latencyMs = avgLatency ?? avgTtft;
  const tps = finiteNonNegative(entry.avg_tps);
  const cacheRate = fractionToPercent(entry.cache_rate);
  const rawBuckets = Array.isArray(entry.buckets)
    ? entry.buckets.slice(-MAX_CARD_HEALTH_BARS)
    : [];
  const buckets = rawBuckets.map((bucket) => {
    const parsedTs =
      typeof bucket?.time === 'string' ? Date.parse(bucket.time) : NaN;
    return {
      ts: Number.isFinite(parsedTs) ? parsedTs : null,
      status: bucket?.status || 'unknown',
      successRate: fractionToPercent(bucket?.success_rate),
    };
  });
  if (
    successRate === null &&
    latencyMs === null &&
    tps === null &&
    cacheRate === null &&
    buckets.length === 0
  ) {
    return null;
  }
  return {
    group:
      typeof entry.group === 'string' && entry.group.trim()
        ? entry.group.trim()
        : DEFAULT_HEALTH_GROUP,
    status:
      successRate !== null
        ? deriveStatusFromRate(successRate)
        : entry.status || 'unknown',
    successRate,
    latencyMs,
    ttftMs: avgTtft,
    tps,
    cacheRate,
    buckets,
  };
};

// Cards render only the default group measurements selected by the backend.
export const resolveDefaultGroupHealth = (model) =>
  normalizePerformanceHealth(model?.performance_default);
