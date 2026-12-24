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
  Typography,
} from '@douyinfe/semi-ui';
import MonitorHistory, {
  dateTime,
  latency,
  percent,
  statusTag,
} from '../UpstreamMonitorHistory';
import { API, showSuccess } from '../../../../helpers';
import '../../../../i18n/upstream-monitor';
import {
  getUpstreamMonitorFreshness,
  MATRIX_PATH,
  matrixEndpoint,
  monitorErrorMessage,
  monitorRefreshHint,
  monitorRefreshSchedule,
  observedMetrics,
} from '../../../../hooks/channels/upstreamMonitorUtils';

const DEFAULT_CONFIG = {
  enabled: false,
  adapter: 'auto',
  endpoint: '',
  group_ids: [],
};

const ChannelUpstreamMonitorModal = ({ channel, onCancel }) => {
  const { t } = useTranslation('upstreamMonitor');
  const [config, setConfig] = useState(DEFAULT_CONFIG);
  const [groupIDs, setGroupIDs] = useState('');
  const [headers, setHeaders] = useState('');
  const [replaceHeaders, setReplaceHeaders] = useState(false);
  const [refreshToken, setRefreshToken] = useState('');
  const [clearRefreshToken, setClearRefreshToken] = useState(false);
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

  const fetchData = async (id, version, saved = config) => {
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
      if (
        saved.refresh_token_configured &&
        (!saved.refresh_at || saved.refresh_at * 1000 <= Date.now())
      ) {
        // Only refresh the server-managed fields, never an in-progress edit.
        const updated = await API.get(
          `/api/channel/${id}/upstream_monitor/config`,
          {
            skipErrorHandler: true,
            disableDuplicate: true,
          },
        ).catch(() => null);
        if (generation.current === version && updated?.data?.success) {
          const latest = updated.data.data;
          setConfig((prev) => ({
            ...prev,
            headers_configured: latest.headers_configured,
            refresh_token_configured: latest.refresh_token_configured,
            refresh_at: latest.refresh_at,
          }));
        }
      }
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
    setRefreshToken('');
    setClearRefreshToken(false);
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
        if (saved.enabled) fetchData(channelID, version, saved);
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
          refresh_token: refreshToken.trim(),
          clear_refresh_token: clearRefreshToken,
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
      setRefreshToken('');
      setClearRefreshToken(false);
      setSnapshot(null);
      showSuccess(t('Upstream monitor configuration saved'));
      if (saved.enabled) {
        setConfigOpen(false);
        await fetchData(channelID, version, saved);
      }
    } catch (err) {
      if (generation.current === version)
        setError(err.response?.data?.message || err.message);
    } finally {
      if (generation.current === version) setSaving(false);
    }
  };

  const isSchedule = snapshot?.kind === 'schedule';
  const matrixURL = matrixEndpoint(config.endpoint);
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
            render: (_, item) =>
              percent(observedMetrics(item.metrics).success_rate),
          },
          {
            title: t('Error rate'),
            render: (_, item) =>
              percent(observedMetrics(item.metrics).error_rate),
          },
          {
            title: 'TTFT P50',
            render: (_, item) =>
              latency(observedMetrics(item.metrics).ttft?.p50_ms),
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
                        value: 'newapi_model_performance',
                        label: t('Model performance API'),
                      },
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
                    placeholder={MATRIX_PATH}
                    onChange={(value) => changeConfig('endpoint', value)}
                  />
                </label>
                <div className='flex flex-wrap items-center gap-2'>
                  <Button
                    size='small'
                    disabled={
                      !matrixURL ||
                      !configLoaded ||
                      loadingConfig ||
                      saving ||
                      loading
                    }
                    onClick={() => {
                      changeConfig('adapter', 'sub2api_matrix');
                      changeConfig('endpoint', matrixURL);
                    }}
                  >
                    {t('Use Matrix template (90 min)')}
                  </Button>
                  <Typography.Text type='tertiary' size='small'>
                    {t(
                      'Use a full URL or a path starting with /. Paths use the channel origin; query parameters are preserved.',
                    )}
                  </Typography.Text>
                </div>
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
                <label className='block space-y-1'>
                  <span>{t('sub2api refresh token (optional)')}</span>
                  <Input
                    aria-label={t('sub2api refresh token (optional)')}
                    mode='password'
                    autoComplete='new-password'
                    value={refreshToken}
                    placeholder='rt_...'
                    disabled={clearRefreshToken}
                    onChange={(value) => {
                      setRefreshToken(value);
                      setDirty(true);
                    }}
                  />
                </label>
                {config.refresh_token_configured && (
                  <Tag color='blue'>
                    {monitorRefreshSchedule(config, t) ||
                      t('Automatic token refresh configured')}
                  </Tag>
                )}
                <Typography.Paragraph type='tertiary' size='small'>
                  {monitorRefreshHint(t)}
                </Typography.Paragraph>
                <Space>
                  <Switch
                    aria-label={t('Remove saved refresh token')}
                    checked={clearRefreshToken}
                    onChange={(value) => {
                      setClearRefreshToken(value);
                      if (value) setRefreshToken('');
                      setDirty(true);
                    }}
                  />
                  <Typography.Text>
                    {t('Remove saved refresh token')}
                  </Typography.Text>
                </Space>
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
            description={monitorErrorMessage(error, t)}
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
