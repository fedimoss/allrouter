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

import React, { useEffect, useMemo, useState } from 'react';
import {
  Banner,
  Button,
  Input,
  InputNumber,
  Modal,
  Radio,
  RadioGroup,
  Select,
  Space,
  Switch,
  TextArea,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../helpers';
import {
  MATRIX_PATH,
  monitorRefreshHint,
} from '../../../hooks/channels/upstreamMonitorUtils';
import CardChannelHealth from '../model-pricing/view/card/CardChannelHealth';

const NEWAPI_STATS_PATH = '/api/monitor/stats/model';

const ADAPTER_OPTIONS = [
  { value: 'auto', label: '自动识别' },
  { value: 'sub2api_matrix', label: 'sub2api 健康矩阵 (matrix)' },
  {
    value: 'newapi_monitor_stats',
    label: 'new-api 模型监控 (/api/monitor/stats/model)',
  },
  { value: 'sub2api_quality', label: 'sub2api 质量检测计划 (quality)' },
  { value: 'normalized', label: '标准化监控 JSON' },
];

const MANUAL_STATUS_OPTIONS = [
  { value: 'auto', label: '自动（按成功率判定）' },
  { value: 'healthy', label: '健康 (healthy)' },
  { value: 'warning', label: '告警 (warning)' },
  { value: 'critical', label: '严重异常 (critical)' },
  { value: 'unknown', label: '未知 (unknown)' },
];

const SERVING_OPTIONS = [
  { value: 'available', label: '可用 (available)' },
  { value: 'unavailable', label: '不可用 (unavailable)' },
  { value: 'unknown', label: '未知 (unknown)' },
];

const numOrNull = (val) =>
  typeof val === 'number' && Number.isFinite(val) && val >= 0 ? val : null;

const pctToFraction = (pct) => {
  const num = numOrNull(pct);
  if (num === null) return undefined;
  return Math.max(0, Math.min(1, num / 100));
};

const fractionToPct = (frac) => {
  const num = numOrNull(frac);
  if (num === null) return undefined;
  return Number((num * 100).toFixed(2));
};

const buildTemplateEndpoint = (current, path, fallbackOrigin) => {
  const trimmed = (current || '').trim();
  if (trimmed) {
    try {
      const parsed = new URL(trimmed);
      if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
        return parsed.origin + path;
      }
    } catch {
      // Fallback to template default origin below.
    }
  }
  return fallbackOrigin + path;
};

const extractOrigin = (raw) => {
  const trimmed = String(raw || '').trim();
  if (!trimmed) return '';
  try {
    const u = new URL(trimmed);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return '';
    return u.origin.toLowerCase();
  } catch {
    return '';
  }
};

const formatMonitorError = (msg) => {
  if (
    msg ===
    'Monitor authentication must be replaced when the target origin changes'
  ) {
    return '外部地址域名已变更，请开启「替换已保存请求头」后重新填写或留空保存';
  }
  return msg;
};

const parseUpstreamGroupFilters = (text, adapter) => {
  const tokens = String(text || '')
    .split(/[,;\n]+/)
    .map((v) => v.trim())
    .filter(Boolean);
  if (
    adapter === 'newapi_monitor_stats' ||
    adapter === 'newapi_model_performance'
  ) {
    return { groupIDs: [], groupNames: tokens };
  }
  const groupIDs = [];
  const groupNames = [];
  for (const token of tokens) {
    if (/^\d+$/.test(token) && Number(token) > 0) {
      groupIDs.push(Number(token));
    } else {
      groupNames.push(token);
    }
  }
  return { groupIDs, groupNames };
};

const ChannelMonitorConfigModal = ({
  visible,
  initialRecord,
  isEditing,
  modelGroups = {},
  onCancel,
  onSaved,
  onSavedAndPreview,
}) => {
  const { t } = useTranslation('upstreamMonitor');
  const [modelName, setModelName] = useState('');
  const [groupName, setGroupName] = useState('default');
  const [enabled, setEnabled] = useState(true);
  const [mode, setMode] = useState('upstream');

  // Upstream mode state
  const [adapter, setAdapter] = useState('auto');
  const [endpoint, setEndpoint] = useState('');
  const [upstreamModel, setUpstreamModel] = useState('');
  const [upstreamGroupFiltersText, setUpstreamGroupFiltersText] = useState('');
  const [proxy, setProxy] = useState('');
  const [headersConfigured, setHeadersConfigured] = useState(false);
  const [replaceHeaders, setReplaceHeaders] = useState(true);
  const [headersText, setHeadersText] = useState('');
  const [refreshConfigured, setRefreshConfigured] = useState(false);
  const [refreshToken, setRefreshToken] = useState('');
  const [clearRefreshToken, setClearRefreshToken] = useState(false);

  // Manual mode state
  const [manualStatus, setManualStatus] = useState('auto');
  const [servingState, setServingState] = useState('available');
  const [successRatePct, setSuccessRatePct] = useState(99.96);
  const [errorRatePct, setErrorRatePct] = useState(undefined);
  const [cacheRatePct, setCacheRatePct] = useState(undefined);
  const [score, setScore] = useState(undefined);
  const [avgLatencyMs, setAvgLatencyMs] = useState(1200);
  const [p50LatencyMs, setP50LatencyMs] = useState(undefined);
  const [p95LatencyMs, setP95LatencyMs] = useState(undefined);
  const [avgTtftMs, setAvgTtftMs] = useState(600);
  const [p50TtftMs, setP50TtftMs] = useState(undefined);
  const [p95TtftMs, setP95TtftMs] = useState(undefined);
  const [tps, setTps] = useState(undefined);
  const [bucketCount, setBucketCount] = useState(24);
  const [bucketSeconds, setBucketSeconds] = useState(3600);

  const [saving, setSaving] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');

  useEffect(() => {
    if (!visible) return;
    setErrorMsg('');
    const rec = initialRecord || {};
    setModelName(rec.model || '');
    setGroupName(rec.group || 'default');
    setEnabled(rec.enabled !== undefined ? Boolean(rec.enabled) : true);
    setMode(['manual', 'local'].includes(rec.mode) ? rec.mode : 'upstream');

    setAdapter(rec.adapter || 'auto');
    setEndpoint(rec.endpoint || '');
    setUpstreamModel(rec.upstream_model || '');
    const combinedGroups = [
      ...(Array.isArray(rec.group_ids) ? rec.group_ids.map(String) : []),
      ...(Array.isArray(rec.upstream_channels) ? rec.upstream_channels : []),
    ];
    setUpstreamGroupFiltersText(combinedGroups.join(', '));
    setProxy(rec.proxy || '');
    const hasHeaders = Boolean(rec.headers_configured);
    setHeadersConfigured(hasHeaders);
    setReplaceHeaders(!hasHeaders);
    setHeadersText('');
    setRefreshConfigured(Boolean(rec.refresh_token_configured));
    setRefreshToken('');
    setClearRefreshToken(false);

    const m = rec.manual || null;
    setManualStatus(m?.status || 'auto');
    setServingState(m?.serving_state || 'available');
    setSuccessRatePct(m ? fractionToPct(m.success_rate) : 99.96);
    setErrorRatePct(m ? fractionToPct(m.error_rate) : undefined);
    setCacheRatePct(m ? fractionToPct(m.cache_rate) : undefined);
    setScore(m && m.score !== undefined ? m.score : undefined);
    setAvgLatencyMs(
      m
        ? m.avg_latency_ms !== undefined
          ? m.avg_latency_ms
          : undefined
        : 1200,
    );
    setP50LatencyMs(
      m && m.p50_latency_ms !== undefined ? m.p50_latency_ms : undefined,
    );
    setP95LatencyMs(
      m && m.p95_latency_ms !== undefined ? m.p95_latency_ms : undefined,
    );
    setAvgTtftMs(
      m ? (m.avg_ttft_ms !== undefined ? m.avg_ttft_ms : undefined) : 600,
    );
    setP50TtftMs(m && m.p50_ttft_ms !== undefined ? m.p50_ttft_ms : undefined);
    setP95TtftMs(m && m.p95_ttft_ms !== undefined ? m.p95_ttft_ms : undefined);
    setTps(m && m.tps !== undefined ? m.tps : undefined);
    setBucketCount(m?.bucket_count > 0 ? m.bucket_count : 24);
    setBucketSeconds(m?.bucket_seconds > 0 ? m.bucket_seconds : 3600);
  }, [visible, initialRecord]);

  const initialOrigin = useMemo(
    () => extractOrigin(initialRecord?.endpoint),
    [initialRecord],
  );

  const handleEndpointChange = (nextEndpoint) => {
    setEndpoint(nextEndpoint);
    if (headersConfigured && !replaceHeaders && initialOrigin) {
      const nextOrigin = extractOrigin(nextEndpoint);
      if (nextOrigin && nextOrigin !== initialOrigin) {
        setReplaceHeaders(true);
      }
    }
  };

  const modelOptions = useMemo(() => {
    const names = Object.keys(modelGroups || {}).sort();
    return names.map((name) => ({ value: name, label: name }));
  }, [modelGroups]);

  const groupOptions = useMemo(() => {
    const forModel =
      modelName && Array.isArray(modelGroups?.[modelName])
        ? modelGroups[modelName]
        : [];
    const allGroups = new Set(['default', ...forModel]);
    if (groupName) allGroups.add(groupName);
    return Array.from(allGroups).map((g) => ({
      value: g,
      label: forModel.includes(g) ? g : `${g}`,
    }));
  }, [modelGroups, modelName, groupName]);

  // Live preview model for Manual Mode showing how the Model Card top-right looks.
  const manualCardPreviewModel = useMemo(() => {
    if (mode !== 'manual') return null;
    const rateFrac = pctToFraction(successRatePct);
    const derivedStatus =
      manualStatus && manualStatus !== 'auto'
        ? manualStatus
        : rateFrac === undefined
          ? 'unknown'
          : rateFrac >= 0.9
            ? 'healthy'
            : rateFrac >= 0.7
              ? 'warning'
              : 'critical';
    const count = Math.min(24, Math.max(1, Number(bucketCount) || 24));
    const nowMs = Date.now();
    const stepMs = (Number(bucketSeconds) || 3600) * 1000;
    const buckets = Array.from({ length: count }, (_, idx) => ({
      time: new Date(nowMs - (count - 1 - idx) * stepMs).toISOString(),
      status: derivedStatus,
      success_rate: rateFrac,
    }));
    return {
      performance_default: {
        status: derivedStatus,
        success_rate: rateFrac,
        cache_rate: pctToFraction(cacheRatePct),
        avg_latency_ms: numOrNull(avgLatencyMs),
        avg_ttft_ms: numOrNull(avgTtftMs),
        avg_tps: numOrNull(tps),
        buckets,
      },
    };
  }, [
    mode,
    manualStatus,
    successRatePct,
    cacheRatePct,
    avgLatencyMs,
    avgTtftMs,
    tps,
    bucketCount,
    bucketSeconds,
  ]);

  const handleSave = async (previewAfter = false) => {
    setErrorMsg('');
    const trimmedModel = String(modelName || '').trim();
    const trimmedGroup = String(groupName || '').trim();
    if (!trimmedModel) {
      setErrorMsg('请选择或填写模型名称');
      return;
    }
    if (!trimmedGroup) {
      setErrorMsg('请选择或填写分组名称');
      return;
    }

    let payload;
    try {
      if (mode === 'local') {
        payload = {
          model: trimmedModel,
          group: trimmedGroup,
          enabled,
          mode: 'local',
          keep_headers: false,
          clear_refresh_token: true,
        };
      } else if (mode === 'upstream') {
        let parsedHeaders;
        const keepHeaders = headersConfigured && !replaceHeaders;
        if (!keepHeaders && headersText.trim()) {
          const obj = JSON.parse(headersText.trim());
          if (!obj || typeof obj !== 'object' || Array.isArray(obj)) {
            throw new Error(
              '认证请求头必须是 JSON 对象，如 {"Authorization":"Bearer ..."}',
            );
          }
          for (const [k, v] of Object.entries(obj)) {
            if (typeof k !== 'string' || typeof v !== 'string') {
              throw new Error('认证请求头的键和值均必须为字符串');
            }
          }
          parsedHeaders = obj;
        }
        const { groupIDs, groupNames } = parseUpstreamGroupFilters(
          upstreamGroupFiltersText,
          adapter,
        );
        payload = {
          model: trimmedModel,
          group: trimmedGroup,
          enabled,
          mode: 'upstream',
          adapter,
          endpoint: endpoint.trim(),
          upstream_model: upstreamModel.trim(),
          upstream_channels: groupNames,
          group_ids: groupIDs,
          proxy: proxy.trim(),
          headers: parsedHeaders,
          keep_headers: keepHeaders,
          refresh_token: clearRefreshToken ? '' : refreshToken.trim(),
          clear_refresh_token: clearRefreshToken,
        };
      } else {
        payload = {
          model: trimmedModel,
          group: trimmedGroup,
          enabled,
          mode: 'manual',
          keep_headers: true,
          manual: {
            status: manualStatus,
            serving_state: servingState,
            success_rate: pctToFraction(successRatePct),
            error_rate: pctToFraction(errorRatePct),
            cache_rate: pctToFraction(cacheRatePct),
            score: numOrNull(score) ?? undefined,
            avg_latency_ms: numOrNull(avgLatencyMs) ?? undefined,
            p50_latency_ms: numOrNull(p50LatencyMs) ?? undefined,
            p95_latency_ms: numOrNull(p95LatencyMs) ?? undefined,
            avg_ttft_ms: numOrNull(avgTtftMs) ?? undefined,
            p50_ttft_ms: numOrNull(p50TtftMs) ?? undefined,
            p95_ttft_ms: numOrNull(p95TtftMs) ?? undefined,
            tps: numOrNull(tps) ?? undefined,
            bucket_count: Number(bucketCount) || 24,
            bucket_seconds: Number(bucketSeconds) || 3600,
          },
        };
      }
    } catch (err) {
      setErrorMsg(err.message || '配置格式有误');
      return;
    }

    setSaving(true);
    try {
      const { data } = await API.put('/api/channel-monitor/config', payload, {
        skipErrorHandler: true,
      });
      if (!data?.success) {
        throw new Error(data?.message || '保存配置失败');
      }
      showSuccess('渠道监控配置已保存');
      if (previewAfter) {
        onSavedAndPreview?.(data.data);
      } else {
        onSaved?.(data.data);
      }
    } catch (err) {
      const msg = formatMonitorError(
        err.response?.data?.message || err.message || '保存配置失败',
      );
      setErrorMsg(msg);
      showError(msg);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      visible={visible}
      title={
        isEditing
          ? `编辑渠道监控 · ${modelName} / ${groupName}`
          : '新增模型分组监控配置'
      }
      onCancel={onCancel}
      width={720}
      style={{ maxWidth: '94vw' }}
      bodyStyle={{ maxHeight: '72vh', overflowY: 'auto' }}
      footer={
        <div className='flex items-center justify-end gap-2'>
          <Button onClick={onCancel} disabled={saving}>
            取消
          </Button>
          <Button
            theme='light'
            loading={saving}
            onClick={() => handleSave(false)}
          >
            仅保存
          </Button>
          <Button
            theme='solid'
            loading={saving}
            onClick={() => handleSave(true)}
          >
            保存并预览
          </Button>
        </div>
      }
    >
      <div className='space-y-4'>
        {errorMsg && (
          <Banner type='danger' closeIcon={null} description={errorMsg} />
        )}

        <div className='grid grid-cols-1 sm:grid-cols-2 gap-3'>
          <div>
            <div className='text-xs font-medium mb-1'>模型名称</div>
            <Select
              filter
              allowCreate
              disabled={isEditing}
              style={{ width: '100%' }}
              placeholder='选择或输入模型名，如 deepseek-v4.1-flash'
              value={modelName}
              optionList={modelOptions}
              onChange={(val) => {
                setModelName(val);
                const groups = modelGroups?.[val];
                if (!isEditing && Array.isArray(groups) && groups.length > 0) {
                  setGroupName(
                    groups.includes('default') ? 'default' : groups[0],
                  );
                }
              }}
            />
          </div>
          <div>
            <div className='text-xs font-medium mb-1'>本地分组</div>
            <Select
              filter
              allowCreate
              disabled={isEditing}
              style={{ width: '100%' }}
              placeholder='选择或输入分组，如 default、vip'
              value={groupName}
              optionList={groupOptions}
              onChange={setGroupName}
            />
          </div>
        </div>

        <div className='flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--semi-color-border)] px-3 py-2.5'>
          <div className='flex items-center gap-2'>
            <Switch checked={enabled} onChange={setEnabled} />
            <span className='text-sm font-medium'>启用此模型分组监控</span>
          </div>
          <RadioGroup
            type='button'
            value={mode}
            onChange={(e) => setMode(e.target.value)}
          >
            <Radio value='upstream'>外部接口拉取</Radio>
            <Radio value='local'>{t('This instance')}</Radio>
            <Radio value='manual'>手动配置指标</Radio>
          </RadioGroup>
        </div>

        {mode === 'local' ? (
          <Typography.Text type='secondary' size='small'>
            {t(
              'Use local requests and scheduled tests for this model and group. No HTTP requests or credentials. Saving removes previous monitor authentication.',
            )}
          </Typography.Text>
        ) : mode === 'upstream' ? (
          <div className='space-y-3'>
            <div className='flex flex-wrap items-center gap-2'>
              <Typography.Text type='secondary' size='small'>
                快捷模板：
              </Typography.Text>
              <Button
                size='small'
                theme='light'
                onClick={() => {
                  const query = new URLSearchParams({
                    model: upstreamModel.trim() || modelName.trim(),
                    group: groupName.trim() || 'default',
                    hours: '24',
                    history_hours: '720',
                  });
                  setAdapter('newapi_model_performance');
                  handleEndpointChange(
                    buildTemplateEndpoint(
                      endpoint,
                      '/api/model-performance?' + query,
                      'https://example.com',
                    ),
                  );
                }}
              >
                {t('Model performance API')} (/api/model-performance)
              </Button>
              <Button
                size='small'
                theme='light'
                onClick={() => {
                  setAdapter('sub2api_matrix');
                  handleEndpointChange(
                    buildTemplateEndpoint(
                      endpoint,
                      MATRIX_PATH,
                      'https://mdkj.lol',
                    ),
                  );
                }}
              >
                sub2api Matrix (90分钟)
              </Button>
              <Button
                size='small'
                theme='light'
                onClick={() => {
                  setAdapter('newapi_monitor_stats');
                  handleEndpointChange(
                    buildTemplateEndpoint(
                      endpoint,
                      NEWAPI_STATS_PATH,
                      'https://hub.datset.cn',
                    ),
                  );
                }}
              >
                new-api 模型监控 (/api/monitor/stats/model)
              </Button>
            </div>

            <div className='grid grid-cols-1 sm:grid-cols-3 gap-3'>
              <div>
                <div className='text-xs font-medium mb-1'>响应格式</div>
                <Select
                  style={{ width: '100%' }}
                  value={adapter}
                  optionList={[
                    ...ADAPTER_OPTIONS,
                    {
                      value: 'newapi_model_performance',
                      label:
                        t('Model performance API') +
                        ' (/api/model-performance)',
                    },
                  ]}
                  onChange={setAdapter}
                />
              </div>
              <div className='sm:col-span-2'>
                <div className='text-xs font-medium mb-1'>
                  外部监控完整地址 (HTTP/HTTPS)
                </div>
                <Input
                  value={endpoint}
                  onChange={handleEndpointChange}
                  placeholder='https://hub.datset.cn/api/monitor/stats/model 或 https://mdkj.lol/api/v1/channel-monitor-v2/matrix?...'
                />
              </div>
            </div>

            <div className='grid grid-cols-1 sm:grid-cols-2 gap-3'>
              <div>
                <div className='text-xs font-medium mb-1'>
                  外部模型名（可选，留空匹配本地模型名）
                </div>
                <Input
                  value={upstreamModel}
                  onChange={setUpstreamModel}
                  placeholder={modelName || '例如 deepseek-v4.1-flash'}
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>代理地址（可选）</div>
                <Input
                  value={proxy}
                  onChange={setProxy}
                  placeholder='例如 http://127.0.0.1:7890 或 socks5://...'
                />
              </div>
            </div>

            <div>
              <div className='text-xs font-medium mb-1'>
                外部分组过滤（可选，逗号分隔，支持分组 ID 或分组名称）
              </div>
              <Input
                value={upstreamGroupFiltersText}
                onChange={setUpstreamGroupFiltersText}
                placeholder={
                  adapter === 'newapi_monitor_stats' ||
                  adapter === 'newapi_model_performance'
                    ? '填写外部分组名称，例如 DS-F4.1-OF-L80, default（留空不过滤）'
                    : adapter === 'sub2api_matrix' ||
                        adapter === 'sub2api_quality'
                      ? '填写外部分组 ID 或名称，例如 62, 63（留空展示全部分组）'
                      : 'sub2api 填分组 ID（如 62, 63），new-api 填分组名称（如 DS-F4.1-OF-L80, default），留空不过滤'
                }
              />
            </div>

            <div className='rounded-xl border border-[var(--semi-color-border)] p-3 space-y-2.5'>
              <div className='flex items-center justify-between'>
                <span className='text-xs font-medium'>
                  认证请求头 JSON（可选，写后不回显）
                </span>
                {headersConfigured && (
                  <Space>
                    <span className='text-xs text-[var(--semi-color-text-2)]'>
                      替换已保存请求头
                    </span>
                    <Switch
                      size='small'
                      checked={replaceHeaders}
                      onChange={setReplaceHeaders}
                    />
                  </Space>
                )}
              </div>
              {headersConfigured && !replaceHeaders ? (
                <Typography.Text type='secondary' size='small'>
                  已保留当前保存的认证请求头。如需修改或清空，请打开右上角「替换已保存请求头」。
                </Typography.Text>
              ) : (
                <TextArea
                  rows={2}
                  value={headersText}
                  onChange={setHeadersText}
                  placeholder='{"Authorization": "Bearer ..."}（公开接口可留空）'
                />
              )}

              <div className='pt-1 border-t border-[var(--semi-color-border)] space-y-1.5'>
                <div className='flex items-center justify-between'>
                  <span className='text-xs font-medium'>
                    sub2api 刷新令牌 rt_...（可选，写后不回显）
                  </span>
                  {refreshConfigured && (
                    <Space>
                      <span className='text-xs text-[var(--semi-color-text-2)]'>
                        移除已保存刷新令牌
                      </span>
                      <Switch
                        size='small'
                        checked={clearRefreshToken}
                        onChange={(checked) => {
                          setClearRefreshToken(checked);
                          if (checked) setRefreshToken('');
                        }}
                      />
                    </Space>
                  )}
                </div>
                <Input
                  mode='password'
                  autoComplete='new-password'
                  disabled={clearRefreshToken}
                  value={refreshToken}
                  onChange={setRefreshToken}
                  placeholder={
                    refreshConfigured
                      ? '已配置刷新令牌，留空保持不变'
                      : '仅 sub2api 需自动续期时填写'
                  }
                />
                <Typography.Text type='secondary' size='small'>
                  {monitorRefreshHint(t)}
                </Typography.Text>
              </div>
            </div>

            <Typography.Text type='secondary' size='small'>
              所有指向同一外部地址与凭据的模型分组配置会自动合并请求并共享 Redis
              缓存，由后台定时任务统一预热，不随用户访问量放大外部请求频率。
            </Typography.Text>
          </div>
        ) : (
          <div className='space-y-3'>
            {manualCardPreviewModel && (
              <div className='flex items-center justify-between rounded-xl border border-[var(--semi-color-border)] bg-[var(--semi-color-fill-0)] px-3.5 py-2.5'>
                <div>
                  <div className='text-xs font-medium'>
                    卡片右上角实时预览（{groupName || 'default'} 分组）
                  </div>
                  <div className='text-xs text-[var(--semi-color-text-2)]'>
                    模型广场卡片与详情页性能图表将直接展示此处手动配置的指标
                  </div>
                </div>
                <CardChannelHealth model={manualCardPreviewModel} />
              </div>
            )}

            <div className='grid grid-cols-1 sm:grid-cols-2 gap-3'>
              <div>
                <div className='text-xs font-medium mb-1'>健康状态</div>
                <Select
                  style={{ width: '100%' }}
                  value={manualStatus}
                  optionList={MANUAL_STATUS_OPTIONS}
                  onChange={setManualStatus}
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>服务状态</div>
                <Select
                  style={{ width: '100%' }}
                  value={servingState}
                  optionList={SERVING_OPTIONS}
                  onChange={setServingState}
                />
              </div>
            </div>

            <div className='grid grid-cols-2 sm:grid-cols-4 gap-3'>
              <div>
                <div className='text-xs font-medium mb-1'>成功率 (%)</div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  max={100}
                  precision={2}
                  value={successRatePct}
                  onChange={setSuccessRatePct}
                  placeholder='99.96'
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>
                  错误率 (%)（可选）
                </div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  max={100}
                  precision={2}
                  value={errorRatePct}
                  onChange={setErrorRatePct}
                  placeholder='自动反算'
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>缓存命中率 (%)</div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  max={100}
                  precision={2}
                  value={cacheRatePct}
                  onChange={setCacheRatePct}
                  placeholder='89.01'
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>综合评分 (0-100)</div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  max={100}
                  precision={1}
                  value={score}
                  onChange={setScore}
                  placeholder='99.5'
                />
              </div>
            </div>

            <div className='grid grid-cols-2 sm:grid-cols-3 gap-3'>
              <div>
                <div className='text-xs font-medium mb-1'>平均延迟 (ms)</div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  value={avgLatencyMs}
                  onChange={setAvgLatencyMs}
                  placeholder='例如 6710 表示 6.71s'
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>
                  P50 延迟 (ms)（可选）
                </div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  value={p50LatencyMs}
                  onChange={setP50LatencyMs}
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>
                  P95 延迟 (ms)（可选）
                </div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  value={p95LatencyMs}
                  onChange={setP95LatencyMs}
                />
              </div>
            </div>

            <div className='grid grid-cols-2 sm:grid-cols-3 gap-3'>
              <div>
                <div className='text-xs font-medium mb-1'>
                  平均首 Token TTFT (ms)
                </div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  value={avgTtftMs}
                  onChange={setAvgTtftMs}
                  placeholder='例如 1200'
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>
                  P50 TTFT (ms)（可选）
                </div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  value={p50TtftMs}
                  onChange={setP50TtftMs}
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>
                  P95 TTFT (ms)（可选）
                </div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  value={p95TtftMs}
                  onChange={setP95TtftMs}
                />
              </div>
            </div>

            <div className='grid grid-cols-2 sm:grid-cols-3 gap-3'>
              <div>
                <div className='text-xs font-medium mb-1'>
                  TPS (t/s)（可选）
                </div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  precision={1}
                  value={tps}
                  onChange={setTps}
                  placeholder='例如 59.0'
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>
                  色条时间桶数量 (1-48)
                </div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={1}
                  max={48}
                  value={bucketCount}
                  onChange={setBucketCount}
                />
              </div>
              <div>
                <div className='text-xs font-medium mb-1'>单桶时长 (秒)</div>
                <InputNumber
                  style={{ width: '100%' }}
                  min={60}
                  max={86400}
                  value={bucketSeconds}
                  onChange={setBucketSeconds}
                />
              </div>
            </div>
          </div>
        )}
      </div>
    </Modal>
  );
};

export default ChannelMonitorConfigModal;
