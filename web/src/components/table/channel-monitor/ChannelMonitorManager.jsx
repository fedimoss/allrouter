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

import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Button,
  Collapse,
  Empty,
  Input,
  Modal,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from '@douyinfe/semi-ui';
import { Eye, Plus, RefreshCw, Search, Trash2, Edit3 } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../helpers';
import { monitorRefreshSchedule } from '../../../hooks/channels/upstreamMonitorUtils';
import '../../../i18n/upstream-monitor';
import {
  formatCardLatency,
  formatCardRate,
  formatCardThroughput,
  healthBarTone,
} from '../model-pricing/view/card/cardChannelHealthUtils';
import ChannelMonitorConfigModal from './ChannelMonitorConfigModal';
import ChannelMonitorPreviewModal from './ChannelMonitorPreviewModal';

const STATUS_TAG_META = {
  healthy: { color: 'green', label: '健康' },
  warning: { color: 'orange', label: '告警' },
  critical: { color: 'red', label: '严重异常' },
  unknown: { color: 'grey', label: '未知' },
};

const ADAPTER_LABELS = {
  auto: '自动识别',
  sub2api_matrix: 'sub2api Matrix',
  newapi_monitor_stats: 'new-api 模型监控',
  sub2api_quality: 'sub2api 检测计划',
  normalized: '标准化 JSON',
};

const renderRefreshTag = (record, t) => {
  if (!record.refresh_token_configured) return null;
  const tag = (
    <Tag size='small' color='amber'>
      {t('Auto-renew')}
    </Tag>
  );
  const schedule = monitorRefreshSchedule(record, t);
  return schedule ? <Tooltip content={schedule}>{tag}</Tooltip> : tag;
};

const renderPreviewCell = (record, t) => {
  const preview = record.preview;
  if (!record.enabled) {
    return (
      <Tag color='grey' size='small'>
        已禁用
      </Tag>
    );
  }
  if (record.mode === 'local' && !preview?.matched_items) {
    return (
      <Typography.Text type='secondary' size='small'>
        {preview
          ? t('No matching upstream monitoring data')
          : t('Unable to load model performance')}
      </Typography.Text>
    );
  }
  if (!preview) {
    return (
      <Typography.Text type='secondary' size='small'>
        待定时同步 / 点击预览
      </Typography.Text>
    );
  }
  const meta = STATUS_TAG_META[preview.status] || STATUS_TAG_META.unknown;
  const ratePct =
    typeof preview.success_rate === 'number'
      ? preview.success_rate * 100
      : null;
  const rateText = formatCardRate(ratePct);
  const latencyText = formatCardLatency(
    preview.avg_latency_ms ?? preview.avg_ttft_ms,
  );
  const throughputText = formatCardThroughput(
    preview.avg_tps,
    typeof preview.cache_rate === 'number' ? preview.cache_rate * 100 : null,
    t('Cache rate'),
  );
  const bars = Array.isArray(preview.buckets) ? preview.buckets.slice(-16) : [];

  return (
    <div className='flex flex-col gap-1'>
      <div className='flex flex-wrap items-center gap-1.5 text-xs'>
        <Tag color={meta.color} size='small'>
          {meta.label}
        </Tag>
        <span className='font-mono font-medium'>{rateText}</span>
        {latencyText && (
          <span className='font-mono text-[var(--semi-color-text-2)]'>
            {latencyText}
          </span>
        )}
        {throughputText && (
          <span className='font-mono text-[var(--semi-color-text-2)]'>
            {throughputText}
          </span>
        )}
      </div>
      {bars.length > 0 && (
        <div className='flex items-center gap-0.5'>
          {bars.map((b, idx) => {
            const tone = healthBarTone({
              status: b.status,
              successRate:
                typeof b.success_rate === 'number'
                  ? b.success_rate * 100
                  : null,
            });
            const bg =
              tone === 'healthy'
                ? '#10b981'
                : tone === 'warning'
                  ? '#f59e0b'
                  : tone === 'critical'
                    ? '#ef4444'
                    : 'rgba(148, 163, 184, 0.35)';
            return (
              <span
                key={idx}
                style={{
                  width: 4,
                  height: 10,
                  borderRadius: 2,
                  background: bg,
                  display: 'inline-block',
                }}
              />
            );
          })}
        </div>
      )}
    </div>
  );
};

const ChannelMonitorManager = () => {
  const { t } = useTranslation('upstreamMonitor');
  const [loading, setLoading] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [configs, setConfigs] = useState([]);
  const [legacyMonitors, setLegacyMonitors] = useState([]);
  const [migratingChannelID, setMigratingChannelID] = useState(null);
  const [modelGroups, setModelGroups] = useState({});
  const [syncInfo, setSyncInfo] = useState(null);

  const [keyword, setKeyword] = useState('');
  const [filterGroup, setFilterGroup] = useState('all');
  const [filterMode, setFilterMode] = useState('all');

  const [modalVisible, setModalVisible] = useState(false);
  const [editingRecord, setEditingRecord] = useState(null);
  const [isEditing, setIsEditing] = useState(false);
  const [previewRecord, setPreviewRecord] = useState(null);

  const loadCatalog = useCallback(async () => {
    setLoading(true);
    try {
      const { data } = await API.get('/api/channel-monitor/catalog', {
        skipErrorHandler: true,
      });
      if (!data?.success) {
        throw new Error(data?.message || '加载渠道监控配置失败');
      }
      setConfigs(Array.isArray(data.data?.configs) ? data.data.configs : []);
      setLegacyMonitors(
        Array.isArray(data.data?.legacy_channel_monitors)
          ? data.data.legacy_channel_monitors
          : [],
      );
      setModelGroups(data.data?.model_groups || {});
      setSyncInfo(data.data?.sync_info || null);
    } catch (err) {
      showError(err.response?.data?.message || err.message || '加载失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadCatalog();
  }, [loadCatalog]);

  const handleMigrateLegacy = async (item) => {
    setMigratingChannelID(item.channel_id);
    try {
      const { data } = await API.post(
        `/api/channel-monitor/legacy/${item.channel_id}/migrate`,
        null,
        { skipErrorHandler: true },
      );
      if (!data?.success) {
        throw new Error(data?.message || '迁移失败');
      }
      showSuccess(
        `已迁移 ${data.data?.migrated_count ?? 0} 条模型分组监控配置（认证头与刷新令牌已完整保留）`,
      );
      await loadCatalog();
    } catch (err) {
      showError(err.response?.data?.message || err.message || '迁移失败');
    } finally {
      setMigratingChannelID(null);
    }
  };

  const handleDeleteLegacy = (item) => {
    Modal.confirm({
      title: `确认删除旧渠道 #${item.channel_id} (${item.channel_name || '未命名'}) 的外部监控配置？`,
      content: '删除后该渠道将不再通过旧版渠道级监控生效。',
      okType: 'danger',
      onOk: async () => {
        try {
          const { data } = await API.delete(
            `/api/channel-monitor/legacy/${item.channel_id}`,
            { skipErrorHandler: true },
          );
          if (!data?.success) {
            throw new Error(data?.message || '删除失败');
          }
          showSuccess('已删除旧版渠道监控配置');
          await loadCatalog();
        } catch (err) {
          showError(err.response?.data?.message || err.message || '删除失败');
        }
      },
    });
  };

  const handleSyncNow = async () => {
    setSyncing(true);
    try {
      const { data } = await API.post('/api/channel-monitor/sync', null, {
        skipErrorHandler: true,
      });
      if (!data?.success) {
        throw new Error(data?.message || '触发同步失败');
      }
      const syncedCount = data.data?.synced_endpoints ?? 0;
      showSuccess(`同步完成，已刷新 ${syncedCount} 个唯一外部监控端点缓存`);
      await loadCatalog();
    } catch (err) {
      showError(err.response?.data?.message || err.message || '同步失败');
    } finally {
      setSyncing(false);
    }
  };

  const handleToggleEnabled = async (record, nextEnabled) => {
    try {
      const { data } = await API.put(
        '/api/channel-monitor/config',
        {
          model: record.model,
          group: record.group,
          enabled: nextEnabled,
          mode: record.mode,
          adapter: record.adapter,
          endpoint: record.endpoint,
          group_ids: record.group_ids,
          proxy: record.proxy,
          upstream_model: record.upstream_model,
          upstream_channels: record.upstream_channels,
          manual: record.manual,
          keep_headers: true,
        },
        { skipErrorHandler: true },
      );
      if (!data?.success) {
        throw new Error(data?.message || '更新状态失败');
      }
      showSuccess(nextEnabled ? '已启用' : '已禁用');
      await loadCatalog();
    } catch (err) {
      showError(err.response?.data?.message || err.message || '更新失败');
    }
  };

  const handleDelete = (record) => {
    Modal.confirm({
      title: `确认删除 ${record.model} / ${record.group} 的监控配置？`,
      content: '删除后该模型分组不再展示此处配置的外部监控或手动指标。',
      okType: 'danger',
      onOk: async () => {
        try {
          const { data } = await API.delete('/api/channel-monitor/config', {
            params: { model: record.model, group: record.group },
            skipErrorHandler: true,
          });
          if (!data?.success) {
            throw new Error(data?.message || '删除失败');
          }
          showSuccess('已删除配置');
          await loadCatalog();
        } catch (err) {
          showError(err.response?.data?.message || err.message || '删除失败');
        }
      },
    });
  };

  const allGroups = useMemo(() => {
    const set = new Set(['default']);
    for (const c of configs) set.add(c.group);
    for (const groups of Object.values(modelGroups)) {
      for (const g of groups || []) set.add(g);
    }
    return Array.from(set).sort();
  }, [configs, modelGroups]);

  const configuredPairSet = useMemo(() => {
    const set = new Set();
    for (const c of configs) set.add(`${c.model}\0${c.group}`);
    return set;
  }, [configs]);

  const filteredConfigs = useMemo(() => {
    const q = keyword.trim().toLowerCase();
    return configs.filter((c) => {
      if (filterGroup !== 'all' && c.group !== filterGroup) return false;
      if (filterMode === 'upstream' && c.mode !== 'upstream') return false;
      if (filterMode === 'local' && c.mode !== 'local') return false;
      if (filterMode === 'manual' && c.mode !== 'manual') return false;
      if (filterMode === 'disabled' && c.enabled) return false;
      if (!q) return true;
      return (
        c.model.toLowerCase().includes(q) ||
        c.group.toLowerCase().includes(q) ||
        (c.endpoint || '').toLowerCase().includes(q) ||
        (c.upstream_model || '').toLowerCase().includes(q) ||
        (c.upstream_channels || []).some((ch) => ch.toLowerCase().includes(q))
      );
    });
  }, [configs, keyword, filterGroup, filterMode]);

  const quickAddModels = useMemo(() => {
    const q = keyword.trim().toLowerCase();
    return Object.entries(modelGroups)
      .filter(([model]) => !q || model.toLowerCase().includes(q))
      .sort(([a], [b]) => a.localeCompare(b))
      .slice(0, 60);
  }, [modelGroups, keyword]);

  const openCreateModal = (presetModel = '', presetGroup = 'default') => {
    const existing = configs.find(
      (c) => c.model === presetModel && c.group === presetGroup,
    );
    if (existing) {
      setEditingRecord(existing);
      setIsEditing(true);
    } else {
      setEditingRecord(
        presetModel ? { model: presetModel, group: presetGroup } : null,
      );
      setIsEditing(false);
    }
    setModalVisible(true);
  };

  const columns = [
    {
      title: '模型 / 分组',
      key: 'model_group',
      render: (_, record) => (
        <div className='space-y-1'>
          <div className='font-semibold text-sm'>{record.model}</div>
          <Tag size='small' color='blue'>
            {record.group}
          </Tag>
        </div>
      ),
    },
    {
      title: '模式与来源',
      key: 'mode',
      render: (_, record) => (
        <div className='space-y-1'>
          <Tag
            size='small'
            color={record.mode === 'manual' ? 'purple' : 'cyan'}
          >
            {record.mode === 'local'
              ? t('This instance')
              : record.mode === 'manual'
                ? '手动配置指标'
                : '外部接口拉取'}
          </Tag>
          {record.mode === 'upstream' && (
            <div className='text-xs text-[var(--semi-color-text-2)]'>
              {record.adapter === 'newapi_model_performance'
                ? t('Model performance API')
                : ADAPTER_LABELS[record.adapter] || record.adapter}
            </div>
          )}
        </div>
      ),
    },
    {
      title: '配置摘要',
      key: 'summary',
      render: (_, record) => {
        if (record.mode === 'local') return '/api/model-performance';
        if (record.mode === 'manual') {
          const m = record.manual || {};
          const parts = [];
          if (typeof m.success_rate === 'number')
            parts.push(`成功率 ${(m.success_rate * 100).toFixed(2)}%`);
          if (typeof m.avg_latency_ms === 'number')
            parts.push(`延迟 ${formatCardLatency(m.avg_latency_ms)}`);
          if (typeof m.avg_ttft_ms === 'number')
            parts.push(`TTFT ${formatCardLatency(m.avg_ttft_ms)}`);
          const throughputText = formatCardThroughput(
            m.tps,
            typeof m.cache_rate === 'number' ? m.cache_rate * 100 : null,
            t('Cache rate'),
          );
          if (throughputText) parts.push(throughputText);
          return (
            <Typography.Text size='small' type='secondary'>
              {parts.join(' · ') || '手动指标'}
            </Typography.Text>
          );
        }
        return (
          <div className='max-w-xs space-y-0.5'>
            <Tooltip content={record.endpoint}>
              <div className='truncate text-xs font-mono'>
                {record.endpoint || '—'}
              </div>
            </Tooltip>
            <div className='flex flex-wrap gap-1 text-xs text-[var(--semi-color-text-2)]'>
              {record.upstream_model && (
                <span>外部模型: {record.upstream_model}</span>
              )}
              {(record.group_ids?.length > 0 ||
                record.upstream_channels?.length > 0) && (
                <span>
                  外部分组:{' '}
                  {[
                    ...(record.group_ids || []).map(String),
                    ...(record.upstream_channels || []),
                  ].join(', ')}
                </span>
              )}
              {record.headers_configured && (
                <Tag size='small' color='grey'>
                  已配认证头
                </Tag>
              )}
              {renderRefreshTag(record, t)}
            </div>
          </div>
        );
      },
    },
    {
      title: t('Health'),
      key: 'preview',
      render: (_, record) => renderPreviewCell(record, t),
    },
    {
      title: '启用',
      key: 'enabled',
      width: 80,
      render: (_, record) => (
        <Switch
          size='small'
          checked={Boolean(record.enabled)}
          onChange={(checked) => handleToggleEnabled(record, checked)}
        />
      ),
    },
    {
      title: '操作',
      key: 'actions',
      width: 170,
      render: (_, record) => (
        <Space>
          <Tooltip content='编辑配置'>
            <Button
              size='small'
              theme='light'
              icon={<Edit3 size={14} />}
              onClick={() => {
                setEditingRecord(record);
                setIsEditing(true);
                setModalVisible(true);
              }}
            />
          </Tooltip>
          <Tooltip content='预览实时监控'>
            <Button
              size='small'
              theme='light'
              type='secondary'
              icon={<Eye size={14} />}
              disabled={!record.enabled}
              onClick={() => setPreviewRecord(record)}
            />
          </Tooltip>
          <Tooltip content='删除配置'>
            <Button
              size='small'
              theme='light'
              type='danger'
              icon={<Trash2 size={14} />}
              onClick={() => handleDelete(record)}
            />
          </Tooltip>
        </Space>
      ),
    },
  ];

  return (
    <div className='space-y-4'>
      {syncInfo && (
        <div className='flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--semi-color-border)] bg-[var(--semi-color-fill-0)] px-3.5 py-2 text-xs'>
          <div className='flex flex-wrap items-center gap-2'>
            <Tag
              color={syncInfo.redis_enabled ? 'green' : 'orange'}
              size='small'
            >
              {syncInfo.redis_enabled
                ? 'Redis L2 共享缓存已启用'
                : '本地 L1 内存缓存模式'}
            </Tag>
            <Tag color={syncInfo.sync_enabled ? 'blue' : 'grey'} size='small'>
              {syncInfo.sync_enabled
                ? `后台定时同步：每 ${syncInfo.sync_interval_seconds}s`
                : '后台定时同步已关闭'}
            </Tag>
            <span className='text-[var(--semi-color-text-2)]'>
              新鲜缓存 {syncInfo.cache_ttl_seconds}s · 兜底保留{' '}
              {Math.round(syncInfo.stale_ttl_seconds / 60)} 分钟 · 同源最小间隔{' '}
              {syncInfo.origin_pace_ms}ms
            </span>
          </div>
          <span className='text-[var(--semi-color-text-2)]'>
            已配置 {configs.length} 条模型分组监控
          </span>
        </div>
      )}

      {legacyMonitors.length > 0 && (
        <div className='rounded-xl border border-[var(--semi-color-warning-light-active)] bg-[var(--semi-color-warning-light-default)] p-3.5 space-y-2.5'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='text-sm font-semibold'>
              检测到 {legacyMonitors.length}{' '}
              条旧版「渠道级」外部监控配置（仍在模型广场兜底生效）
            </div>
            <Typography.Text type='secondary' size='small'>
              点击「一键迁移」可保留原地址、认证请求头、刷新令牌与模型映射，转为下方模型分组监控统一管理
            </Typography.Text>
          </div>
          <div className='space-y-2'>
            {legacyMonitors.map((item) => {
              const pairs = Object.entries(item.model_groups || {});
              return (
                <div
                  key={item.channel_id}
                  className='flex flex-wrap items-center justify-between gap-3 rounded-lg border border-[var(--semi-color-border)] bg-[var(--semi-color-bg-0)] px-3 py-2'
                >
                  <div className='min-w-0 flex-1 space-y-1'>
                    <div className='flex flex-wrap items-center gap-1.5 text-xs'>
                      <Tag size='small' color='amber'>
                        渠道 #{item.channel_id}
                      </Tag>
                      <span className='font-semibold'>
                        {item.channel_name || '已删除渠道'}
                      </span>
                      <Tag size='small' color={item.enabled ? 'green' : 'grey'}>
                        {item.enabled ? '已启用' : '已禁用'}
                      </Tag>
                      {item.headers_configured && (
                        <Tag size='small' color='grey'>
                          已配认证头
                        </Tag>
                      )}
                      {renderRefreshTag(item, t)}
                    </div>
                    <div className='truncate font-mono text-xs text-[var(--semi-color-text-2)]'>
                      {item.endpoint || '—'}
                      {item.group_ids?.length > 0
                        ? ` · 外部分组 ID: ${item.group_ids.join(', ')}`
                        : ''}
                    </div>
                    {pairs.length > 0 && (
                      <div className='flex flex-wrap items-center gap-1 text-xs'>
                        <span className='text-[var(--semi-color-text-2)]'>
                          覆盖模型分组：
                        </span>
                        {pairs.slice(0, 8).map(([m, gs]) => (
                          <Tag key={m} size='small' color='blue'>
                            {m} ({(gs || []).join(', ')})
                          </Tag>
                        ))}
                        {pairs.length > 8 && (
                          <Typography.Text type='secondary' size='small'>
                            等共 {pairs.length} 个模型
                          </Typography.Text>
                        )}
                      </div>
                    )}
                  </div>
                  <Space>
                    <Button
                      size='small'
                      theme='solid'
                      loading={migratingChannelID === item.channel_id}
                      onClick={() => handleMigrateLegacy(item)}
                    >
                      一键迁移
                    </Button>
                    <Button
                      size='small'
                      theme='light'
                      type='danger'
                      onClick={() => handleDeleteLegacy(item)}
                    >
                      删除旧配置
                    </Button>
                  </Space>
                </div>
              );
            })}
          </div>
        </div>
      )}

      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <Input
            prefix={<Search size={14} />}
            style={{ width: 240 }}
            value={keyword}
            onChange={setKeyword}
            showClear
            placeholder='搜索模型、分组或外部地址'
          />
          <Select
            style={{ width: 140 }}
            value={filterGroup}
            onChange={setFilterGroup}
            optionList={[
              { value: 'all', label: '全部分组' },
              ...allGroups.map((g) => ({ value: g, label: g })),
            ]}
          />
          <Select
            style={{ width: 140 }}
            value={filterMode}
            onChange={setFilterMode}
            optionList={[
              { value: 'all', label: '全部模式' },
              { value: 'upstream', label: '外部接口拉取' },
              { value: 'local', label: t('This instance') },
              { value: 'manual', label: '手动配置指标' },
              { value: 'disabled', label: '已禁用' },
            ]}
          />
        </div>

        <Space>
          <Button
            theme='light'
            icon={<RefreshCw size={14} />}
            loading={syncing}
            onClick={handleSyncNow}
          >
            立即同步缓存
          </Button>
          <Button theme='light' onClick={loadCatalog} loading={loading}>
            刷新列表
          </Button>
          <Button
            theme='solid'
            icon={<Plus size={14} />}
            onClick={() => openCreateModal()}
          >
            新增监控配置
          </Button>
        </Space>
      </div>

      <Table
        columns={columns}
        dataSource={filteredConfigs}
        rowKey={(record) => `${record.model}\0${record.group}`}
        loading={loading}
        size='middle'
        pagination={{ pageSize: 15 }}
        empty={
          <Empty description='暂无已配置的模型分组监控，可点击右上角「新增监控配置」或从下方站点模型快速配置' />
        }
      />

      {quickAddModels.length > 0 && (
        <Collapse defaultActiveKey={configs.length === 0 ? ['quick'] : []}>
          <Collapse.Panel
            header={`按站点可用模型分组快速配置（展示前 ${quickAddModels.length} 个模型，点击分组直接配置）`}
            itemKey='quick'
          >
            <div className='space-y-2 max-h-72 overflow-y-auto pr-1'>
              {quickAddModels.map(([model, groups]) => (
                <div
                  key={model}
                  className='flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--semi-color-border)] px-3 py-1.5'
                >
                  <span className='font-mono text-xs font-medium'>{model}</span>
                  <div className='flex flex-wrap items-center gap-1.5'>
                    {(groups || []).map((g) => {
                      const configured = configuredPairSet.has(
                        `${model}\0${g}`,
                      );
                      return (
                        <Tag
                          key={g}
                          size='small'
                          color={configured ? 'green' : 'grey'}
                          style={{ cursor: 'pointer' }}
                          onClick={() => openCreateModal(model, g)}
                        >
                          {g} {configured ? '✓' : '+'}
                        </Tag>
                      );
                    })}
                  </div>
                </div>
              ))}
            </div>
          </Collapse.Panel>
        </Collapse>
      )}

      <ChannelMonitorConfigModal
        visible={modalVisible}
        initialRecord={editingRecord}
        isEditing={isEditing}
        modelGroups={modelGroups}
        onCancel={() => setModalVisible(false)}
        onSaved={() => {
          setModalVisible(false);
          void loadCatalog();
        }}
        onSavedAndPreview={(saved) => {
          setModalVisible(false);
          if (!saved?.enabled || !saved.refresh_token_configured) {
            void loadCatalog();
          }
          if (saved?.enabled) {
            setPreviewRecord(saved);
          }
        }}
      />

      <ChannelMonitorPreviewModal
        record={previewRecord}
        onCancel={() => {
          setPreviewRecord(null);
          // The preview can rotate credentials after the save response.
          if (previewRecord?.refresh_token_configured) void loadCatalog();
        }}
      />
    </div>
  );
};

export default ChannelMonitorManager;
