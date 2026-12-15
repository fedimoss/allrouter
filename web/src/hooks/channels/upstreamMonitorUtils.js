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

export const MATRIX_PATH =
  '/api/v1/channel-monitor-v2/matrix?range=90m&group_by=platform_group&timezone=Asia%2FShanghai';

// Preserve a custom monitoring origin when replacing a schedule URL.
export const matrixEndpoint = (endpoint) => {
  if (!endpoint?.trim() || endpoint.trim().startsWith('/')) return MATRIX_PATH;
  try {
    const url = new URL(endpoint);
    return ['http:', 'https:'].includes(url.protocol)
      ? url.origin + MATRIX_PATH
      : null;
  } catch {
    return null;
  }
};

// A published zero count can be redacted. Only an explicit false means idle.
export const observedMetrics = (metrics) =>
  metrics?.has_requests === false ? {} : metrics || {};

const timestamp = (value) => {
  if (typeof value !== 'string' || !value) return null;
  const result = Date.parse(value);
  return Number.isFinite(result) ? result : null;
};

// Fetch time only describes this gateway's GET. Use the published coverage or
// latest metric bucket to assess the age of upstream observations. Only add a
// bucket's duration when the upstream explicitly publishes that duration.
export const getUpstreamMonitorFreshness = (snapshot, now = Date.now()) => {
  if (!snapshot || snapshot.kind !== 'metrics')
    return { dataThrough: null, stale: false };
  const interval = snapshot.coverage?.bucket_seconds;
  const bucketSeconds =
    Number.isFinite(interval) && interval > 0 ? interval : 0;
  let dataThrough = timestamp(snapshot.coverage?.data_through);
  if (dataThrough == null) {
    // The full performance endpoint returns `items`, while the model-square
    // upstream endpoint returns one flattened source with `buckets` at the
    // top level. Treat both shapes identically so a recent fetch never hides
    // stale upstream observations.
    const items = Array.isArray(snapshot.items)
      ? snapshot.items
      : [{ buckets: snapshot.buckets }];
    for (const item of items) {
      for (const bucket of item?.buckets || []) {
        const start = timestamp(bucket.time);
        if (start != null) {
          dataThrough = Math.max(
            dataThrough ?? -Infinity,
            start + bucketSeconds * 1000,
          );
        }
      }
    }
  }
  const tolerance = Math.max(15 * 60, 3 * bucketSeconds) * 1000;
  return {
    dataThrough,
    stale: dataThrough != null && now - dataThrough > tolerance,
  };
};
