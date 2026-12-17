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
import { Banner, Button, Select, Spin } from '@douyinfe/semi-ui';
import { RefreshCw } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { API } from '../../../../../helpers';
import ModelUpstreamMonitor from './ModelUpstreamMonitor';
import PerformanceDashboard from './PerformanceDashboard';

// Load each source independently. A slow or failed upstream must not block
// local charts, and a missing local statistics table must not hide Matrix.
const usePerformanceData = (path, field, model, group, version) => {
  const [result, setResult] = useState(null);
  useEffect(() => {
    const abort = new AbortController();
    setResult(null);
    API.get(path, {
      params: { model, group, ...(field === 'groups' ? { hours: 24 } : {}) },
      signal: abort.signal,
      disableDuplicate: true,
      skipErrorHandler: true,
    })
      .then(({ data }) => {
        if (abort.signal.aborted) return;
        if (!data?.success || !Array.isArray(data.data?.[field]))
          throw new Error('Invalid monitoring response');
        setResult({ data: data.data });
      })
      .catch(() => {
        if (!abort.signal.aborted) setResult({ error: true });
      });
    return () => abort.abort();
  }, [path, field, model, group, version]);
  return result;
};

const LocalPerformance = ({ data, t }) => {
  const [selected, setSelected] = useState('');
  const groups = data.groups;
  const active = groups.find((row) => row.group === selected);
  const rows = active ? [active] : groups;
  const summary =
    active || data.summary || (groups.length === 1 ? groups[0] : null);
  return (
    <PerformanceDashboard
      groups={rows}
      summary={summary}
      bucketSeconds={data.bucket_seconds}
      t={t}
      selector={
        groups.length > 1 && (
          <Select
            size='small'
            value={selected}
            aria-label={t('Performance group')}
            style={{ maxWidth: '100%' }}
            onChange={setSelected}
            optionList={[
              { value: '', label: t('All visible groups') },
              ...groups.map(({ group }) => ({ value: group, label: group })),
            ]}
          />
        )
      }
    />
  );
};

const ModelPerformance = ({ modelName, group = 'all' }) => {
  const { t } = useTranslation('upstreamMonitor');
  const [version, setVersion] = useState(0);
  const [source, setSource] = useState('local');
  const local = usePerformanceData(
    '/api/perf-metrics',
    'groups',
    modelName,
    group,
    version,
  );
  const upstream = usePerformanceData(
    '/api/upstream-monitor',
    'sources',
    modelName,
    group,
    version,
  );
  const monitor = upstream?.data;
  const localError = Boolean(local?.error);
  const upstreamError = Boolean(upstream?.error || monitor?.failed_sources > 0);
  const hasLoadError = localError || upstreamError;
  const hasLocal = !hasLoadError && local?.data?.groups.length > 0;
  const hasUpstream = !hasLoadError && monitor?.sources.length > 0;
  const loading = !local || !upstream;
  const showUpstream = hasUpstream && (!hasLocal || source === 'upstream');

  return (
    <section data-testid='model-performance' className='space-y-3'>
      <div className='flex items-center justify-between gap-2'>
        {hasLocal && hasUpstream ? (
          <div className='flex flex-wrap gap-1'>
            {['local', 'upstream'].map((key) => (
              <Button
                key={key}
                size='small'
                aria-pressed={showUpstream === (key === 'upstream')}
                theme={
                  showUpstream === (key === 'upstream') ? 'light' : 'borderless'
                }
                type={
                  showUpstream === (key === 'upstream') ? 'primary' : 'tertiary'
                }
                onClick={() => setSource(key)}
              >
                {key === 'upstream'
                  ? t('Upstream monitoring')
                  : t('Local requests')}
              </Button>
            ))}
          </div>
        ) : (
          <span className='text-xs text-[var(--semi-color-text-2)]'>
            {hasUpstream || (!hasLocal && monitor?.configured_sources > 0)
              ? t('Upstream monitoring')
              : hasLocal
                ? t('Local requests')
                : ''}
          </span>
        )}
        <Button
          size='small'
          theme='borderless'
          type='tertiary'
          icon={<RefreshCw size={14} />}
          loading={loading}
          aria-label={t('Refresh performance')}
          title={t('Refresh performance')}
          onClick={() => setVersion((value) => value + 1)}
        />
      </div>
      {local?.error && (
        <Banner
          type='warning'
          closeIcon={null}
          description={t('Unable to load model performance')}
        />
      )}
      {upstreamError && (
        <Banner
          type='warning'
          closeIcon={null}
          description={t('Unable to load upstream monitoring')}
        />
      )}
      {!hasLoadError && !hasUpstream && monitor?.configured_sources > 0 && (
        <div className='text-sm text-[var(--semi-color-text-2)]'>
          {t('No matching upstream monitoring data')}
        </div>
      )}
      {hasLoadError ? null : showUpstream ? (
        <ModelUpstreamMonitor sources={monitor.sources} />
      ) : hasLocal ? (
        <LocalPerformance data={local.data} t={t} />
      ) : loading ? (
        <div className='py-10 text-center'>
          <Spin />
        </div>
      ) : !monitor?.configured_sources ? (
        <div className='rounded-2xl border border-[var(--semi-color-border)] p-6 text-center text-sm text-[var(--semi-color-text-2)]'>
          {t('No local request samples for this model in the last 24 hours.')}
        </div>
      ) : null}
    </section>
  );
};

export default ModelPerformance;
