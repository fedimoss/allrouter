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
import { Banner, Button, Spin } from '@douyinfe/semi-ui';
import { RefreshCw } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { API } from '../../../../../helpers';
import ModelUpstreamMonitor from './ModelUpstreamMonitor';

// The server selects one dataset for each visible group. Aborted requests and
// results belonging to an earlier model, group or refresh are never displayed.
const usePerformanceData = (model, group, version) => {
  const [result, setResult] = useState(null);
  const requestKey = JSON.stringify([model, group, version]);
  useEffect(() => {
    const abort = new AbortController();
    setResult(null);
    API.get('/api/model-performance', {
      // Older samples fill only the compact bars, not the current averages.
      params: { model, group, hours: 24, history_hours: 24 * 30 },
      signal: abort.signal,
      disableDuplicate: true,
      skipErrorHandler: true,
    })
      .then(({ data }) => {
        if (abort.signal.aborted) return;
        if (!data?.success || !Array.isArray(data.data?.groups))
          throw new Error('Invalid performance response');
        setResult({ key: requestKey, data: data.data });
      })
      .catch(() => {
        if (!abort.signal.aborted) setResult({ key: requestKey, error: true });
      });
    return () => abort.abort();
  }, [model, group, version, requestKey]);
  return result?.key === requestKey ? result : null;
};

export const ModelPerformanceContent = ({ result, t }) => {
  if (!result)
    return (
      <div className='py-10 text-center'>
        <Spin />
      </div>
    );
  if (result.error)
    return (
      <Banner
        type='warning'
        closeIcon={null}
        description={t('Unable to load model performance')}
      />
    );
  if (result.data.groups.length > 0)
    return <ModelUpstreamMonitor sources={result.data.groups} />;
  return (
    <div className='rounded-2xl border border-[var(--semi-color-border)] p-6 text-center text-sm text-[var(--semi-color-text-2)]'>
      {t('Performance data is not yet available for this model.')}
    </div>
  );
};

const ModelPerformance = ({ modelName, group = 'all' }) => {
  const { t } = useTranslation('upstreamMonitor');
  const [version, setVersion] = useState(0);
  const result = usePerformanceData(modelName, group, version);

  return (
    <section data-testid='model-performance' className='space-y-3'>
      <div className='flex items-center justify-end gap-2'>
        <Button
          size='small'
          theme='borderless'
          type='tertiary'
          icon={<RefreshCw size={14} />}
          loading={!result}
          aria-label={t('Refresh performance')}
          title={t('Refresh performance')}
          onClick={() => setVersion((value) => value + 1)}
        />
      </div>
      <ModelPerformanceContent result={result} t={t} />
    </section>
  );
};

export default ModelPerformance;
