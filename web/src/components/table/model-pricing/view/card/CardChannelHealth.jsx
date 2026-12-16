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
import { Tooltip } from '@douyinfe/semi-ui';
import {
  formatCardLatency,
  formatCardRate,
  formatCardTps,
  healthBarTone,
  healthRateTone,
  resolveDefaultGroupHealth,
} from './cardChannelHealthUtils';

const formatBucketTime = (ts) => {
  if (typeof ts !== 'number' || !Number.isFinite(ts)) return '';
  try {
    return new Date(ts).toLocaleString(undefined, {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    });
  } catch {
    return '';
  }
};

const CardChannelHealth = ({ model, compact = false }) => {
  const health = resolveDefaultGroupHealth(model);
  if (!health) return null;

  const rateText = formatCardRate(health.successRate);
  const latencyText = formatCardLatency(health.latencyMs);
  const tpsText = formatCardTps(health.tps);
  const rateTone = healthRateTone(health.status, health.successRate);

  const summaryParts = [`${health.group}`, rateText];
  if (latencyText) summaryParts.push(latencyText);
  if (tpsText) summaryParts.push(tpsText);

  return (
    <div
      className={`pricing-card-health${compact ? ' is-compact' : ''}`}
      data-testid='pricing-card-channel-health'
    >
      <Tooltip content={summaryParts.join(' · ')} position='top'>
        <div className='pricing-card-health-metrics'>
          <span className={`pricing-card-health-rate is-${rateTone}`}>
            {rateText}
          </span>
          {(latencyText || tpsText) && (
            <span className='pricing-card-health-stats'>
              {latencyText && <span>{latencyText}</span>}
              {tpsText && <span>{tpsText}</span>}
            </span>
          )}
        </div>
      </Tooltip>
      {health.buckets.length > 0 && (
        <div className='pricing-card-health-bars'>
          {health.buckets.map((bucket, idx) => {
            const tone = healthBarTone(bucket);
            const timeLabel = formatBucketTime(bucket.ts);
            const bucketRate = formatCardRate(bucket.successRate);
            const tip = timeLabel ? `${timeLabel} · ${bucketRate}` : bucketRate;
            return (
              <Tooltip key={idx} content={tip} position='top'>
                <span className={`pricing-card-health-bar is-${tone}`} />
              </Tooltip>
            );
          })}
        </div>
      )}
    </div>
  );
};

export default CardChannelHealth;
