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

import React, { useEffect, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Empty,
  Modal,
  Spin,
  Table,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API } from '../../../helpers';
import {
  getUpstreamMonitorFreshness,
  monitorErrorMessage,
  observedMetrics,
} from '../../../hooks/channels/upstreamMonitorUtils';
import MonitorHistory, {
  dateTime,
  latency,
  percent,
  statusTag,
} from '../channels/UpstreamMonitorHistory';

const ChannelMonitorPreviewModal = ({ record, onCancel }) => {
  const { t } = useTranslation('upstreamMonitor');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [snapshot, setSnapshot] = useState(null);
  const request = useRef(null);
  const local = record?.mode === 'local';

  const loadPreview = async (model, group) => {
    request.current?.abort();
    const abort = new AbortController();
    request.current = abort;
    setLoading(true);
    setError('');
    setSnapshot(null);
    try {
      const { data } = await API.get('/api/channel-monitor/preview', {
        params: { model, group },
        signal: abort.signal,
        skipErrorHandler: true,
        disableDuplicate: true,
      });
      if (abort.signal.aborted) return;
      if (!data?.success || !Array.isArray(data.data?.items)) {
        throw new Error(data?.message || '无法加载监控预览');
      }
      setSnapshot(data.data);
    } catch (err) {
      if (abort.signal.aborted) return;
      setError(
        err.response?.data?.message || err.message || '无法加载监控预览',
      );
    } finally {
      if (!abort.signal.aborted) setLoading(false);
    }
  };

  useEffect(() => {
    if (record?.model && record?.group) {
      void loadPreview(record.model, record.group);
    } else {
      setSnapshot(null);
      setError('');
    }
    return () => request.current?.abort();
  }, [record]);

  const freshness = getUpstreamMonitorFreshness(snapshot);

  const columns = [
    {
      title: local ? t('Group') : '外部分组 / 渠道',
      dataIndex: 'name',
      render: (name, item) => (
        <div>
          <div className='font-medium'>{name || `#${item.group_id}`}</div>
          {Array.isArray(item.models) && item.models.length > 0 && (
            <Typography.Text type='secondary' size='small'>
              {item.models.join(', ')}
            </Typography.Text>
          )}
        </div>
      ),
    },
    {
      title: t('Health'),
      dataIndex: 'status',
      render: (val) => statusTag(val, t),
    },
    {
      title: t('Success rate'),
      render: (_, item) => percent(observedMetrics(item.metrics).success_rate),
    },
    {
      title: t('Cache rate'),
      render: (_, item) => percent(observedMetrics(item.metrics).cache_rate),
    },
    {
      title: t('Average TTFT'),
      render: (_, item) =>
        latency(
          observedMetrics(item.metrics).ttft?.avg_ms ??
            observedMetrics(item.metrics).ttft?.p50_ms,
        ),
    },
    {
      title: t('Average latency'),
      render: (_, item) =>
        latency(
          observedMetrics(item.metrics).duration?.avg_ms ??
            observedMetrics(item.metrics).duration?.p50_ms,
        ),
    },
    {
      title: 'TPS',
      render: (_, item) => {
        const tps = observedMetrics(item.metrics).tps;
        return typeof tps === 'number' && Number.isFinite(tps)
          ? `${tps.toFixed(1)} t/s`
          : '—';
      },
    },
  ];

  return (
    <Modal
      visible={Boolean(record)}
      title={
        record
          ? `监控数据预览 · ${record.model} / ${record.group}`
          : '监控数据预览'
      }
      onCancel={onCancel}
      width={900}
      style={{ maxWidth: '94vw' }}
      bodyStyle={{ maxHeight: '72vh', overflowY: 'auto' }}
      footer={
        <div className='flex items-center justify-between'>
          <div className='flex items-center gap-2 text-xs text-[var(--semi-color-text-2)]'>
            {snapshot && (
              <>
                <Tag size='small' color={snapshot.cached ? 'blue' : 'green'}>
                  {local
                    ? t('This instance')
                    : snapshot.cached
                      ? '命中缓存'
                      : '实时拉取'}
                </Tag>
                <span>
                  {local
                    ? t('Model performance API')
                    : `格式: ${snapshot.adapter}`}
                </span>
                {!local && snapshot.fetched_at > 0 && (
                  <span>抓取时间: {dateTime(snapshot.fetched_at * 1000)}</span>
                )}
                {freshness.dataThrough != null && (
                  <span>数据截止: {dateTime(freshness.dataThrough)}</span>
                )}
              </>
            )}
          </div>
          <div className='flex items-center gap-2'>
            <Button
              onClick={() => record && loadPreview(record.model, record.group)}
              loading={loading}
            >
              刷新
            </Button>
            <Button theme='solid' onClick={onCancel}>
              关闭
            </Button>
          </div>
        </div>
      }
    >
      <Spin spinning={loading}>
        {error ? (
          <Banner
            type='danger'
            closeIcon={null}
            description={
              local
                ? t('Unable to load model performance')
                : monitorErrorMessage(error, t)
            }
          />
        ) : !snapshot ? (
          <div className='py-12 text-center text-sm text-[var(--semi-color-text-2)]'>
            正在获取监控数据...
          </div>
        ) : !snapshot.items?.length ? (
          <Empty
            description={
              local
                ? t('No matching upstream monitoring data')
                : '未匹配到该模型分组对应的监控条目，请检查外部模型名、外部分组过滤或分组 ID'
            }
          />
        ) : (
          <Table
            columns={columns}
            dataSource={snapshot.items.map((item, idx) => ({
              ...item,
              _rowKey: `${item.group_id || 0}-${item.name || ''}-${idx}`,
            }))}
            rowKey='_rowKey'
            size='small'
            pagination={false}
            expandedRowRender={(item) => <MonitorHistory item={item} t={t} />}
          />
        )}
      </Spin>
    </Modal>
  );
};

export default ChannelMonitorPreviewModal;
