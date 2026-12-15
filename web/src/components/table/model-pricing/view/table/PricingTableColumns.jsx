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
import { Tag, Space, Tooltip } from '@douyinfe/semi-ui';
import { IconHelpCircle } from '@douyinfe/semi-icons';
import {
  renderModelTag,
  stringToColor,
  calculateModelPrice,
  formatDynamicPriceSummary,
  getModelPriceItems,
  getLobeHubIcon,
} from '../../../../../helpers';
import { renderLimitedItems, renderDescription } from '../../../../common/ui/RenderUtils';
import ChannelStatusBadge from '../../ChannelStatusBadge';
import UpstreamMonitorStatusBadge from '../../UpstreamMonitorStatusBadge';
import SubscriptionPriceLines from '../SubscriptionPriceLines';

function renderQuotaType(type, t, record = {}) {
  if (record.billing_mode === 'tiered_expr') {
    return <Tag color='amber' shape='circle'>{t('动态计费')}</Tag>;
  }
  if (record.billing_mode === 'per_second') {
    return <Tag color='cyan' shape='circle'>{t('按秒计费')}</Tag>;
  }

  switch (type) {
    case 1:
      return <Tag color='teal' shape='circle'>{t('按次计费')}</Tag>;
    case 0:
      return <Tag color='violet' shape='circle'>{t('按量计费')}</Tag>;
    default:
      return t('未知');
  }
}

const renderVendor = (vendorName, vendorIcon) => {
  if (!vendorName) return '-';
  return (
    <Tag color='white' shape='circle' prefixIcon={getLobeHubIcon(vendorIcon || 'Layers', 14)}>
      {vendorName}
    </Tag>
  );
};

const renderTags = (text) => {
  if (!text) return '-';
  const tags = text.split(',').filter((tag) => tag.trim());
  return renderLimitedItems({
    items: tags,
    renderItem: (tag, idx) => (
      <Tag key={idx} color={stringToColor(tag.trim())} shape='circle' size='small'>
        {tag.trim()}
      </Tag>
    ),
    maxDisplay: 3,
  });
};

function renderSupportedEndpoints(endpoints) {
  if (!endpoints || endpoints.length === 0) return null;
  return (
    <Space wrap>
      {endpoints.map((endpoint) => (
        <Tag key={endpoint} color={stringToColor(endpoint)} shape='circle'>
          {endpoint}
        </Tag>
      ))}
    </Space>
  );
}

export const getPricingTableColumns = ({
  t,
  selectedGroup,
  groupRatio,
  copyText,
  setModalImageUrl,
  setIsModalOpenurl,
  currency,
  siteDisplayType,
  tokenUnit,
  displayPrice,
  showRatio,
  selectedGroupStatus = 'all',
  subscriptionOffers = [],
}) => {
  const priceDataCache = new WeakMap();

  const getPriceData = (record) => {
    let cache = priceDataCache.get(record);
    if (!cache) {
      cache = calculateModelPrice({
        record,
        selectedGroup,
        groupRatio,
        tokenUnit,
        displayPrice,
        currency,
        quotaDisplayType: siteDisplayType,
        subscriptionOffers,
      });
      priceDataCache.set(record, cache);
    }
    return cache;
  };

  const columns = [
    {
      title: t('模型名称'),
      dataIndex: 'model_name',
      render: (text, record) => (
        <div className='flex items-center gap-2 flex-wrap'>
          {renderModelTag(text, { onClick: () => copyText(text) })}
          <ChannelStatusBadge statuses={record.channel_statuses} selectedGroup={selectedGroupStatus} />
          <UpstreamMonitorStatusBadge
            statuses={record.upstream_monitor_statuses}
            selectedGroup={selectedGroupStatus}
          />
        </div>
      ),
      onFilter: (value, record) => record.model_name.toLowerCase().includes(value.toLowerCase()),
    },
    {
      title: t('供应商'),
      dataIndex: 'vendor_name',
      render: (text, record) => renderVendor(text, record.vendor_icon),
    },
    {
      title: t('描述'),
      dataIndex: 'description',
      render: (text) => renderDescription(text, 200),
    },
    {
      title: t('标签'),
      dataIndex: 'tags',
      render: renderTags,
    },
    {
      title: t('计费类型'),
      dataIndex: 'quota_type',
      render: (text, record) => renderQuotaType(parseInt(text, 10), t, record),
      sorter: (a, b) => a.quota_type - b.quota_type,
    },
    {
      title: t('可用端点类型'),
      dataIndex: 'supported_endpoint_types',
      render: (text) => renderSupportedEndpoints(text),
    },
  ];

  if (showRatio) {
    columns.push({
      title: () => (
        <div className='flex items-center space-x-1'>
          <span>{t('倍率')}</span>
          <Tooltip content={t('倍率是为了方便换算不同价格的模型')}>
            <IconHelpCircle
              className='text-blue-500 cursor-pointer'
              onClick={() => {
                setModalImageUrl('/ratio.png');
                setIsModalOpenurl(true);
              }}
            />
          </Tooltip>
        </div>
      ),
      dataIndex: 'model_ratio',
      render: (text, record) => {
        const completionRatio = parseFloat(record.completion_ratio.toFixed(3));
        const priceData = getPriceData(record);
        return (
          <div className='space-y-1'>
            <div className='text-gray-700'>{t('模型倍率')}：{priceData.isDynamicPricing ? t('动态计费') : (record.quota_type === 0 ? text : t('无'))}</div>
            <div className='text-gray-700'>{t('补全倍率')}：{priceData.isDynamicPricing ? t('动态计费') : (record.quota_type === 0 ? completionRatio : t('无'))}</div>
            <div className='text-gray-700'>{t('分组倍率')}：{priceData?.usedGroupRatio ?? '-'}</div>
          </div>
        );
      },
    });
  }

  columns.push({
    title: siteDisplayType === 'TOKENS' ? t('计费摘要') : t('模型价格'),
    dataIndex: 'model_price',
    render: (text, record) => {
      const priceData = getPriceData(record);
      if (priceData.isDynamicPricing) {
        return (
          <div className='space-y-1'>
            {formatDynamicPriceSummary(priceData.billingExpr, t, priceData.usedGroupRatio)}
            <SubscriptionPriceLines lines={priceData.subscriptionPrices} t={t} />
          </div>
        );
      }

      const priceItems = getModelPriceItems(priceData, t, siteDisplayType);
      return (
        <div className='space-y-1'>
          {priceItems.map((item) => (
            <div key={item.key} className='text-gray-700'>
              {item.label} {item.value}{item.suffix}
            </div>
          ))}
          <SubscriptionPriceLines lines={priceData.subscriptionPrices} t={t} />
        </div>
      );
    },
  });

  return columns;
};
