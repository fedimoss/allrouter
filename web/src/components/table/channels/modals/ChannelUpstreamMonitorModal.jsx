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
import { useTranslation } from 'react-i18next';
import {
  Banner,
  Button,
  Collapse,
  Empty,
  Input,
  Modal,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tag,
  TextArea,
  Tooltip,
  Typography,
} from '@douyinfe/semi-ui';
import { API, showSuccess } from '../../../../helpers';
import '../../../../i18n/upstream-monitor';
import { getUpstreamMonitorFreshness } from '../../../../hooks/channels/upstreamMonitorUtils';

const DEFAULT_CONFIG = {
  enabled: false,
  adapter: 'auto',
  endpoint: '',
  group_ids: [],
};
const STATUS = {
  healthy: {
    label: 'Healthy',
    color: 'green',
    fill: 'var(--semi-color-success)',
  },
  warning: {
    label: 'Warning',
    color: 'orange',
    fill: 'var(--semi-color-warning)',
  },
  critical: {
    label: 'Critical',
    color: 'red',
    fill: 'var(--semi-color-danger)',
  },
  unknown: {
    label: 'Unknown',
    color: 'grey',
    fill: 'var(--semi-color-fill-2)',
  },
};
const percent = (value) =>
  value == null ? '—' : `${(value * 100).toFixed(1)}%`;
const latency = (value) =>
  value == null ? '—' : `${(value / 1000).toFixed(2)} s`;
const dateTime = (value) => {
  if (value == null || value === '') return '—';
  const date = new Date(value);
  return Number.isFinite(date.getTime()) ? date.toLocaleString() : '—';
};
const statusInfo = (status) => STATUS[status] || STATUS.unknown;
const errorMessage = (error, t) => {
  const status = /^Upstream monitor HTTP (\d+)$/.exec(error);
  return status
    ? t('Upstream monitor HTTP {{status}}', { status: status[1] })
    : t(error);
};
const statusTag = (status, t) => {
  const info = statusInfo(status);
  return <Tag color={info.color}>{t(info.label)}</Tag>;
};

const MonitorHistory = ({ item, t }) => (
  <div className='space-y-3'>
    {!!item.buckets?.length && (
      <div>
        <Typography.Text strong>{t('Upstream health history')}</Typography.Text>
        <div className='flex gap-1 mt-2' style={{ overflowX: 'auto' }}>
          {item.buckets.map((bucket, index) => (
            <Tooltip
              key={`${bucket.time}-${index}`}
              content={
                <div>
                  <div>
                    {dateTime(bucket.time)} ·{' '}
                    {t(statusInfo(bucket.status).label)}
                  </div>
                  <div>
                    {t('Success rate')}: {percent(bucket.metrics?.success_rate)}
                  </div>
                  <div>
                    {t('Error rate')}: {percent(bucket.metrics?.error_rate)}
                  </div>
                  <div>TTFT P50: {latency(bucket.metrics?.ttft?.p50_ms)}</div>
                </div>
              }
            >
              <span
                tabIndex={0}
                aria-label={`${dateTime(bucket.time)} ${t(statusInfo(bucket.status).label)}`}
                style={{
                  background: statusInfo(bucket.status).fill,
                  height: 24,
                  minWidth: 10,
                  flex: 1,
                  borderRadius: 3,
                }}
              />
            </Tooltip>
          ))}
        </div>
        <div className='flex justify-between mt-1 text-xs text-gray-500'>
          <span>{dateTime(item.buckets[0]?.time)}</span>
          <span>{dateTime(item.buckets[item.buckets.length - 1]?.time)}</span>
        </div>
      </div>
    )}
    {!!item.quality_buckets?.length && (
      <div>
        <Typography.Text strong>{t('Quality probe history')}</Typography.Text>
        <div className='flex gap-1 mt-2' style={{ overflowX: 'auto' }}>
          {item.quality_buckets.map((bucket, index) => (
            <Tooltip
              key={`${bucket.time}-${index}`}
              content={`${dateTime(bucket.time)} · ${t('Checked / degraded')}: ${bucket.checked} / ${bucket.degraded}`}
            >
              <span
                style={{
                  background: statusInfo(
                    bucket.checked > 0
                      ? bucket.degraded > 0
                        ? 'critical'
                        : 'healthy'
                      : 'unknown',
                  ).fill,
                  height: 16,
                  minWidth: 10,
                  flex: 1,
                  borderRadius: 3,
                }}
              />
            </Tooltip>
          ))}
        </div>
      </div>
    )}
    {item.models?.length > 0 && (
      <div className='break-words'>{item.models.join(', ')}</div>
    )}
    <Space wrap>
      <span>
        {t('Cache rate')}: {percent(item.metrics?.cache_rate)}
      </span>
      <span>TTFT P95: {latency(item.metrics?.ttft?.p95_ms)}</span>
      <span>
        {t('Average duration')}: {latency(item.metrics?.duration?.avg_ms)}
      </span>
      <span>
        {t('Requests reported by upstream')}:{' '}
        {item.metrics?.request_count ?? '—'}
      </span>
    </Space>
  </div>
);

const ChannelUpstreamMonitorModal = ({ channel, onCancel }) => {
  const { t } = useTranslation('upstreamMonitor');
  const [config, setConfig] = useState(DEFAULT_CONFIG);
  const [groupIDs, setGroupIDs] = useState('');
  const [headers, setHeaders] = useState('');
  const [replaceHeaders, setReplaceHeaders] = useState(false);
  const [configOpen, setConfigOpen] = useState(true);
  const [loadingConfig, setLoadingConfig] = useState(false);
  const [configLoaded, setConfigLoaded] = useState(false);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState('');
  const [snapshot, setSnapshot] = useState(null);
  const [keyword, setKeyword] = useState('');
  const [now, setNow] = useState(Date.now());
  const generation = useRef(0);
  const channelID = channel?.id;

  useEffect(() => {
    if (!channelID) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 30000);
    return () => clearInterval(timer);
  }, [channelID]);

  const fetchData = async (id, version) => {
    setLoading(true);
    setError('');
    setSnapshot(null);
    try {
      const response = await API.get(`/api/channel/${id}/upstream_monitor`, {
        skipErrorHandler: true,
        disableDuplicate: true,
      });
      if (generation.current !== version) return;
      if (!response.data?.success)
        throw new Error(
          response.data?.message || t('Unable to load upstream monitoring'),
        );
      setSnapshot(response.data.data);
    } catch (err) {
      if (generation.current === version)
        setError(err.response?.data?.message || err.message);
    } finally {
      if (generation.current === version) setLoading(false);
    }
  };

  useEffect(() => {
    const version = ++generation.current;
    setConfig(DEFAULT_CONFIG);
    setGroupIDs('');
    setHeaders('');
    setReplaceHeaders(false);
    setConfigOpen(true);
    setSnapshot(null);
    setError('');
    setKeyword('');
    setLoading(false);
    setSaving(false);
    setDirty(false);
    setConfigLoaded(false);
    if (!channelID) return;
    setLoadingConfig(true);
    API.get(`/api/channel/${channelID}/upstream_monitor/config`, {
      skipErrorHandler: true,
      disableDuplicate: true,
    })
      .then((response) => {
        if (generation.current !== version) return;
        if (!response.data?.success)
          throw new Error(
            response.data?.message || t('Unable to load upstream monitoring'),
          );
        const saved = response.data.data;
        setConfig(saved);
        setConfigLoaded(true);
        setGroupIDs((saved.group_ids || []).join(', '));
        setConfigOpen(!saved.enabled);
        if (saved.enabled) fetchData(channelID, version);
      })
      .catch((err) => {
        if (generation.current === version)
          setError(err.response?.data?.message || err.message);
      })
      .finally(() => {
        if (generation.current === version) setLoadingConfig(false);
      });
    return () => {
      generation.current++;
    };
  }, [channelID]);

  const changeConfig = (key, value) => {
    setConfig((previous) => ({ ...previous, [key]: value }));
    setDirty(true);
    setSnapshot(null);
  };

  const saveConfig = async () => {
    const version = generation.current;
    setSaving(true);
    setError('');
    try {
      const ids = groupIDs.trim()
        ? groupIDs
            .trim()
            .split(/[,，\s]+/)
            .map(Number)
        : [];
      if (ids.some((id) => !Number.isSafeInteger(id) || id <= 0))
        throw new Error(t('Upstream group IDs must be positive integers'));
      let parsedHeaders = {};
      if (replaceHeaders && headers.trim()) {
        try {
          parsedHeaders = JSON.parse(headers);
        } catch {
          throw new Error(
            t('Monitor headers must be a JSON object of strings'),
          );
        }
        if (
          !parsedHeaders ||
          Array.isArray(parsedHeaders) ||
          typeof parsedHeaders !== 'object' ||
          Object.values(parsedHeaders).some(
            (value) => typeof value !== 'string',
          )
        )
          throw new Error(
            t('Monitor headers must be a JSON object of strings'),
          );
      }
      const response = await API.put(
        `/api/channel/${channelID}/upstream_monitor/config`,
        {
          enabled: config.enabled,
          adapter: config.adapter,
          endpoint: config.endpoint,
          group_ids: ids,
          keep_headers: !replaceHeaders,
          headers: parsedHeaders,
        },
        { skipErrorHandler: true },
      );
      if (generation.current !== version) return;
      if (!response.data?.success)
        throw new Error(
          response.data?.message || t('Unable to save upstream monitoring'),
        );
      const saved = response.data.data;
      setConfig(saved);
      setGroupIDs((saved.group_ids || []).join(', '));
      setDirty(false);
      setHeaders('');
      setReplaceHeaders(false);
      setSnapshot(null);
      showSuccess(t('Upstream monitor configuration saved'));
      if (saved.enabled) {
        setConfigOpen(false);
        await fetchData(channelID, version);
      }
    } catch (err) {
      if (generation.current === version)
        setError(err.response?.data?.message || err.message);
    } finally {
      if (generation.current === version) setSaving(false);
    }
  };

  const isSchedule = snapshot?.kind === 'schedule';
  const freshness = getUpstreamMonitorFreshness(snapshot, now);
  const items = (snapshot?.items || []).filter((item) =>
    `${item.group_id} ${item.name} ${item.platform || ''} ${(item.models || []).join(' ')}`
      .toLowerCase()
      .includes(keyword.toLowerCase()),
  );
  const columns = [
    {
      title: t('Upstream group'),
      dataIndex: 'name',
      render: (_, item) => (
        <div>
          <strong>{item.name || `#${item.group_id}`}</strong>
          <div className='text-xs text-gray-500'>
            {[item.group_id ? `#${item.group_id}` : '', item.platform]
              .filter(Boolean)
              .join(' · ')}
          </div>
        </div>
      ),
    },
    {
      title: isSchedule
        ? t('Health')
        : t('Reported health for the selected time window'),
      dataIndex: 'status',
      render: (value) => statusTag(value, t),
    },
    ...(isSchedule
      ? [
          {
            title: t('Probe enabled'),
            render: (_, item) =>
              item.schedule?.enabled == null
                ? '—'
                : t(item.schedule.enabled ? 'Enabled' : 'Disabled'),
          },
          {
            title: t('Probe interval (minutes)'),
            render: (_, item) => item.schedule?.interval_minutes ?? '—',
          },
          {
            title: t('Next probe'),
            render: (_, item) =>
              item.schedule?.enabled === false
                ? '—'
                : dateTime(item.schedule?.next_run_at),
          },
          {
            title: t('Probe models'),
            render: (_, item) => (
              <span className='break-words'>
                {item.models?.join(', ') || '—'}
              </span>
            ),
          },
        ]
      : [
          {
            title: t('Score'),
            dataIndex: 'score',
            render: (value) => (value == null ? '—' : value.toFixed(1)),
          },
          {
            title: t('Success rate'),
            render: (_, item) => percent(item.metrics?.success_rate),
          },
          {
            title: t('Error rate'),
            render: (_, item) => percent(item.metrics?.error_rate),
          },
          {
            title: 'TTFT P50',
            render: (_, item) => latency(item.metrics?.ttft?.p50_ms),
          },
        ]),
  ];

  return (
    <Modal
      title={`${t('Upstream monitoring')} · ${channel?.name || ''}`}
      visible={!!channel}
      onCancel={onCancel}
      footer={<Button onClick={onCancel}>{t('Close')}</Button>}
      width={1050}
      style={{ maxWidth: '96vw' }}
      bodyStyle={{ maxHeight: '75vh', overflowY: 'auto' }}
    >
      <div className='space-y-4'>
        <Banner
          type='info'
          closeIcon={null}
          description={t(
            'Displays observations published by the upstream. Local channel status is managed separately.',
          )}
        />
        <Spin spinning={loadingConfig}>
          <Collapse
            activeKey={configOpen ? ['config'] : []}
            onChange={(keys) => setConfigOpen(keys.includes('config'))}
          >
            <Collapse.Panel
              header={t('Monitor configuration')}
              itemKey='config'
            >
              <fieldset
                disabled={!configLoaded || loadingConfig || saving || loading}
                className='space-y-3 border-0 p-0 m-0 min-w-0'
              >
                <Space>
                  <Switch
                    aria-label={t('Enable upstream monitoring')}
                    checked={config.enabled}
                    disabled={
                      !configLoaded || loadingConfig || saving || loading
                    }
                    onChange={(value) => changeConfig('enabled', value)}
                  />
                  <Typography.Text>
                    {t('Enable upstream monitoring')}
                  </Typography.Text>
                </Space>
                <label className='block space-y-1'>
                  <span>{t('Response format')}</span>
                  <Select
                    aria-label={t('Response format')}
                    value={config.adapter}
                    disabled={
                      !configLoaded || loadingConfig || saving || loading
                    }
                    style={{ width: '100%' }}
                    onChange={(value) => changeConfig('adapter', value)}
                    optionList={[
                      { value: 'auto', label: t('Auto detect format') },
                      {
                        value: 'sub2api_matrix',
                        label: t('sub2api health matrix'),
                      },
                      {
                        value: 'sub2api_quality',
                        label: t('sub2api quality probe schedules'),
                      },
                      {
                        value: 'normalized',
                        label: t('Normalized monitoring JSON'),
                      },
                    ]}
                  />
                </label>
                <label className='block space-y-1'>
                  <span>{t('Monitor URL')}</span>
                  <Input
                    aria-label={t('Monitor URL')}
                    value={config.endpoint}
                    placeholder='/api/v1/channel-monitor-v2/matrix?range=90m&group_by=platform_group&timezone=Asia%2FShanghai'
                    onChange={(value) => changeConfig('endpoint', value)}
                  />
                </label>
                <Typography.Text type='tertiary' size='small'>
                  {t(
                    'Use a full URL or a path starting with /. Paths use the channel origin; query parameters are preserved.',
                  )}
                </Typography.Text>
                <label className='block space-y-1'>
                  <span>{t('Upstream group IDs (optional)')}</span>
                  <Input
                    aria-label={t('Upstream group IDs (optional)')}
                    value={groupIDs}
                    placeholder='62, 142'
                    onChange={(value) => {
                      setGroupIDs(value);
                      setDirty(true);
                      setSnapshot(null);
                    }}
                  />
                </label>
                <Typography.Text type='tertiary' size='small'>
                  {t(
                    'Leave empty to show all upstream groups. These IDs are unrelated to local channel groups.',
                  )}
                </Typography.Text>
                <Space>
                  <Switch
                    aria-label={t('Replace monitor authentication headers')}
                    checked={replaceHeaders}
                    disabled={
                      !configLoaded || loadingConfig || saving || loading
                    }
                    onChange={(value) => {
                      setReplaceHeaders(value);
                      setDirty(true);
                    }}
                  />
                  <Typography.Text>
                    {t('Replace monitor authentication headers')}
                  </Typography.Text>
                  {config.headers_configured && (
                    <Tag color='blue'>{t('Authentication configured')}</Tag>
                  )}
                </Space>
                {replaceHeaders && (
                  <TextArea
                    aria-label={t('Monitor authentication headers')}
                    value={headers}
                    onChange={(value) => {
                      setHeaders(value);
                      setDirty(true);
                    }}
                    rows={3}
                    placeholder={
                      '{"Authorization": "Bearer ...", "Cookie": "..."}'
                    }
                  />
                )}
                <Typography.Paragraph type='tertiary' size='small'>
                  {t(
                    'Headers are write-only. Keep this switch off to retain them; enable it with an empty value to clear them. The channel API key is not sent automatically.',
                  )}
                </Typography.Paragraph>
                <Button
                  theme='solid'
                  onClick={saveConfig}
                  loading={saving}
                  disabled={!configLoaded || loadingConfig || loading}
                >
                  {t('Save and fetch monitoring')}
                </Button>
              </fieldset>
            </Collapse.Panel>
          </Collapse>
        </Spin>
        {error && (
          <Banner
            type='danger'
            closeIcon={null}
            description={errorMessage(error, t)}
          />
        )}
        <div className='flex items-center justify-between gap-3 flex-wrap'>
          <Input
            aria-label={t('Filter upstream groups or models')}
            placeholder={t('Filter upstream groups or models')}
            value={keyword}
            onChange={setKeyword}
            showClear
            style={{ maxWidth: 340 }}
          />
          <Button
            onClick={() => fetchData(channelID, generation.current)}
            disabled={
              !configLoaded ||
              loadingConfig ||
              saving ||
              configOpen ||
              dirty ||
              !config.enabled
            }
            loading={loading}
          >
            {t('Refresh monitoring')}
          </Button>
        </div>
        {snapshot && (
          <>
            {snapshot.coverage?.requested_start &&
              snapshot.coverage?.requested_end && (
                <Typography.Paragraph type='tertiary' size='small'>
                  {t('Upstream time range')}:{' '}
                  {dateTime(snapshot.coverage.requested_start)} –{' '}
                  {dateTime(snapshot.coverage.requested_end)}
                </Typography.Paragraph>
              )}
            <Typography.Paragraph type='tertiary' size='small'>
              {t('Fetched at')}:{' '}
              {dateTime(new Date(snapshot.fetched_at * 1000))} ·{' '}
              {t('Cache: up to 30 seconds')} · {snapshot.adapter}
              {freshness.dataThrough != null && (
                <>
                  {' '}
                  · {t('Upstream data through')}:{' '}
                  {dateTime(freshness.dataThrough)}
                </>
              )}
            </Typography.Paragraph>
            {freshness.stale && (
              <Banner
                type='warning'
                closeIcon={null}
                description={t(
                  'Upstream data is delayed. These results do not describe current availability.',
                )}
              />
            )}
            {!isSchedule && freshness.dataThrough == null && (
              <Banner
                type='info'
                closeIcon={null}
                description={t(
                  'Upstream data time is unavailable. Fetch time does not indicate when the upstream was measured.',
                )}
              />
            )}
            {snapshot.coverage?.coverage_complete === false && (
              <Banner
                type='warning'
                closeIcon={null}
                description={t('Upstream time coverage is incomplete.')}
              />
            )}
            {isSchedule && (
              <Banner
                type='warning'
                closeIcon={null}
                description={t(
                  'This endpoint returns probe schedules, not health results. Enabled probes do not mean healthy channels. Use a result or matrix endpoint to view health.',
                )}
              />
            )}
            <Typography.Text>
              {t('Upstream groups shown')}: {items.length} /{' '}
              {snapshot.total_items}
            </Typography.Text>
          </>
        )}
        <Table
          size='small'
          loading={loading}
          columns={columns}
          dataSource={items.map((item, index) => ({
            ...item,
            key: `${item.platform}-${item.group_id}-${index}`,
          }))}
          scroll={{ x: 850 }}
          pagination={{ pageSize: 10, showSizeChanger: false }}
          expandedRowRender={(item) => <MonitorHistory item={item} t={t} />}
          empty={
            <Empty
              description={t(
                snapshot
                  ? 'No matching upstream monitoring data'
                  : 'Configure and fetch upstream monitoring to view results',
              )}
            />
          }
        />
      </div>
    </Modal>
  );
};

export default ChannelUpstreamMonitorModal;
