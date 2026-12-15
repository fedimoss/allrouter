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

import React, { useId, useState } from 'react';
import { SideSheet, Typography, Divider } from '@douyinfe/semi-ui';
import { CodeXml, HeartPulse, Info } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import ModelHeader from './components/ModelHeader';
import ModelBasicInfo from './components/ModelBasicInfo';
import ModelEndpoints from './components/ModelEndpoints';
import ModelPricingTable from './components/ModelPricingTable';
import DynamicPricingBreakdown from './components/DynamicPricingBreakdown';
import ModelPerformance from './components/ModelPerformance';

const ModelDetails = ({
  modelData,
  selectedGroup = 'all',
  filterGroup = selectedGroup,
  endpointMap,
  vendorsMap,
  t,
  ...pricing
}) => {
  const { t: monitorT } = useTranslation('upstreamMonitor');
  const id = useId();
  const [tab, setTab] = useState('overview');
  const tabs = [
    { key: 'overview', label: t('概览'), icon: Info },
    { key: 'performance', label: monitorT('Performance'), icon: HeartPulse },
    { key: 'api', label: 'API', icon: CodeXml },
  ];
  const handleKeys = (event, index) => {
    const next = {
      ArrowRight: (index + 1) % tabs.length,
      ArrowLeft: (index + tabs.length - 1) % tabs.length,
      Home: 0,
      End: tabs.length - 1,
    }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    event.currentTarget.parentElement.children[next].focus();
    setTab(tabs[next].key);
  };

  return (
    <>
      <div
        role='tablist'
        aria-label={modelData.model_name}
        className='grid grid-cols-3 rounded-2xl bg-[var(--semi-color-fill-0)] p-1 mb-4'
      >
        {tabs.map(({ key, label, icon: Icon }, index) => (
          <button
            type='button'
            role='tab'
            id={id + key}
            aria-selected={tab === key}
            aria-controls={id + '-panel'}
            key={key}
            tabIndex={tab === key ? 0 : -1}
            onClick={() => setTab(key)}
            onKeyDown={(event) => handleKeys(event, index)}
            className={`flex items-center justify-center gap-1.5 rounded-xl py-2 text-sm cursor-pointer transition-colors ${
              tab === key
                ? 'bg-[var(--semi-color-bg-1)] text-[var(--semi-color-text-0)] font-semibold shadow-sm'
                : 'text-[var(--semi-color-text-2)] hover:text-[var(--semi-color-text-0)]'
            }`}
          >
            <Icon size={14} aria-hidden />
            {label}
          </button>
        ))}
      </div>
      <div
        role='tabpanel'
        id={id + '-panel'}
        aria-labelledby={id + tab}
        tabIndex={0}
      >
        {tab === 'overview' && (
          <>
            <ModelBasicInfo
              modelData={modelData}
              vendorsMap={vendorsMap}
              t={t}
            />
            {modelData.billing_mode === 'tiered_expr' &&
              modelData.billing_expr &&
              !modelData.group_prices && (
                <>
                  <Divider margin={12} />
                  <DynamicPricingBreakdown
                    billingExpr={modelData.billing_expr}
                    providerPricingType={modelData.provider_pricing_type}
                    providerDeltaModelRatio={
                      modelData.provider_delta_model_ratio
                    }
                    t={t}
                  />
                </>
              )}
            <Divider margin={12} />
            <ModelPricingTable
              modelData={modelData}
              {...pricing}
              selectedGroup={selectedGroup}
              t={t}
            />
          </>
        )}
        {tab === 'performance' && (
          <ModelPerformance
            key={filterGroup}
            modelName={modelData.model_name}
            group={filterGroup}
          />
        )}
        {tab === 'api' && (
          <ModelEndpoints
            modelData={modelData}
            endpointMap={endpointMap}
            t={t}
          />
        )}
      </div>
    </>
  );
};

const ModelDetailSideSheet = ({ visible, onClose, modelData, t, ...props }) => (
  <SideSheet
    placement='right'
    title={<ModelHeader modelData={modelData} t={t} />}
    headerStyle={{ padding: '24px 16px', alignItems: 'flex-start' }}
    bodyStyle={{ padding: '0 16px 24px' }}
    visible={visible}
    width='min(1000px, 100vw)'
    onCancel={onClose}
  >
    {visible &&
      (modelData ? (
        <ModelDetails
          key={modelData.model_name}
          modelData={modelData}
          t={t}
          {...props}
        />
      ) : (
        <div className='text-center py-10'>
          <Typography.Text type='secondary'>{t('加载中...')}</Typography.Text>
        </div>
      ))}
  </SideSheet>
);

export default ModelDetailSideSheet;
