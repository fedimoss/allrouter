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

import React, { useCallback, useEffect, useState, useRef } from 'react';
import { Button, Card, Col, Form, Row, Spin, Tag } from '@douyinfe/semi-ui';
import {
  compareObjects,
  API,
  showError,
  showSuccess,
  showWarning,
  parseHttpStatusCodeRules,
  isRoot,
} from '../../../helpers';
import { useTranslation } from 'react-i18next';
import HttpStatusCodeRulesInput from '../../../components/settings/HttpStatusCodeRulesInput';

const ALLOWLIST = 'monitor_setting.auto_test_channel_model_allowlist';
const MONITOR_DEFAULTS = {
  ChannelDisableThreshold: '',
  QuotaRemindThreshold: '',
  AutomaticDisableChannelEnabled: false,
  AutomaticEnableChannelEnabled: false,
  AutomaticDisableKeywords: '',
  AutomaticDisableStatusCodes: '401',
  AutomaticRetryStatusCodes:
    '100-199,300-399,401-407,409-499,500-503,505-523,525-599',
  'monitor_setting.auto_test_channel_enabled': false,
  'perf_metrics_setting.enabled': true,
  'perf_metrics_setting.display_priority': 'configured_first',
  'perf_metrics_setting.model_allowlist': '',
  'perf_metrics_setting.model_display_priorities': '',
  'monitor_setting.auto_test_channel_minutes': 10,
  [ALLOWLIST]: '',
};

export default function SettingsMonitoring(props) {
  const { t } = useTranslation();
  const { t: tMonitor } = useTranslation('upstreamMonitor');
  const rootUser = isRoot();
  const [loading, setLoading] = useState(false);
  const [channelTestStatus, setChannelTestStatus] = useState(null);
  const [channelTestStatusLoading, setChannelTestStatusLoading] =
    useState(false);
  const [channelTestStatusError, setChannelTestStatusError] = useState('');
  const [inputs, setInputs] = useState(MONITOR_DEFAULTS);
  const statusRequest = useRef(null);
  const refForm = useRef();
  const syncRequest = useRef(null);
  const [syncing, setSyncing] = useState(false);
  const [previousList, setPreviousList] = useState(null);
  const [inputsRow, setInputsRow] = useState(inputs);
  const parsedAutoDisableStatusCodes = parseHttpStatusCodeRules(
    inputs.AutomaticDisableStatusCodes || '',
  );
  const parsedAutoRetryStatusCodes = parseHttpStatusCodeRules(
    inputs.AutomaticRetryStatusCodes || '',
  );

  const loadChannelTestStatus = useCallback(
    async (showLoading = false) => {
      if (!rootUser) return;
      statusRequest.current?.abort();
      const abort = new AbortController();
      statusRequest.current = abort;
      if (showLoading) setChannelTestStatusLoading(true);
      try {
        const res = await API.get('/api/channel-monitor/auto-test/status', {
          skipErrorHandler: true,
          disableDuplicate: true,
          signal: abort.signal,
        });
        if (abort.signal.aborted) return;
        if (!res.data?.success) {
          throw new Error(
            res.data?.message || tMonitor('Unable to load test status'),
          );
        }
        setChannelTestStatus(res.data.data || null);
        setChannelTestStatusError('');
      } catch (error) {
        if (!abort.signal.aborted) {
          setChannelTestStatusError(
            error.message || tMonitor('Unable to load test status'),
          );
        }
      } finally {
        if (!abort.signal.aborted) setChannelTestStatusLoading(false);
      }
    },
    [rootUser, tMonitor],
  );

  useEffect(() => {
    if (!rootUser) return;
    void loadChannelTestStatus();
    const timer = window.setInterval(() => {
      void loadChannelTestStatus();
    }, 15000);
    return () => {
      window.clearInterval(timer);
      statusRequest.current?.abort();
    };
  }, [rootUser, loadChannelTestStatus]);

  const formatChannelTestTime = (value) => {
    if (!value) return t('暂无');
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? t('暂无') : date.toLocaleString();
  };

  const channelTestStatusText = (() => {
    if (!channelTestStatus) return t('加载中...');
    if (channelTestStatus.running) return tMonitor('Testing...');
    if (channelTestStatus.error) return tMonitor('Test run failed');
    if (!channelTestStatus.enabled)
      return tMonitor('Scheduled testing is disabled');
    if (!channelTestStatus.has_result) return tMonitor('No test run yet');
    if (channelTestStatus.tested_channels === 0)
      return tMonitor('No channels matched the test allowlist');
    return channelTestStatus.all_healthy
      ? tMonitor('All tested channels are healthy')
      : tMonitor('Unhealthy channels detected');
  })();

  const channelTestStatusColor = (() => {
    if (!channelTestStatus || channelTestStatus.running) return 'blue';
    if (channelTestStatus.error) return 'red';
    if (!channelTestStatus.enabled || !channelTestStatus.has_result)
      return 'grey';
    if (channelTestStatus.tested_channels === 0) return 'orange';
    return channelTestStatus.all_healthy ? 'green' : 'red';
  })();

  function replaceAllowlist(value) {
    refForm.current?.setValue(ALLOWLIST, value);
    setInputs((prev) => ({ ...prev, [ALLOWLIST]: value }));
  }

  async function syncEnabledModels() {
    if (!rootUser || syncRequest.current || loading) return;
    const abort = new AbortController();
    syncRequest.current = abort;
    setSyncing(true);
    try {
      const { data } = await API.get('/api/channel-monitor/auto-test/models', {
        signal: abort.signal,
        skipErrorHandler: true,
        disableDuplicate: true,
      });
      if (abort.signal.aborted) return;
      if (!data?.success || !Array.isArray(data.data)) {
        return showError(tMonitor('Unable to load enabled channel models'));
      }
      if (!data.data.length) {
        return showWarning(
          tMonitor('No enabled channel models. Allowlist unchanged.'),
        );
      }
      const value = data.data.join('\n');
      if (value !== inputs[ALLOWLIST]) {
        replaceAllowlist(value);
        setPreviousList(inputs[ALLOWLIST]);
      }
      showSuccess(
        tMonitor('Synced {{total}} models. Save settings to apply.', {
          total: data.data.length,
        }),
      );
    } catch {
      if (!abort.signal.aborted)
        showError(tMonitor('Unable to load enabled channel models'));
    } finally {
      if (syncRequest.current === abort) {
        syncRequest.current = null;
        setSyncing(false);
      }
    }
  }

  function onSubmit() {
    const updateArray = compareObjects(inputs, inputsRow);
    if (!updateArray.length) return showWarning(t('你似乎并没有修改什么'));
    if (!parsedAutoDisableStatusCodes.ok) {
      const details =
        parsedAutoDisableStatusCodes.invalidTokens &&
        parsedAutoDisableStatusCodes.invalidTokens.length > 0
          ? `: ${parsedAutoDisableStatusCodes.invalidTokens.join(', ')}`
          : '';
      return showError(`${t('自动禁用状态码格式不正确')}${details}`);
    }
    if (!parsedAutoRetryStatusCodes.ok) {
      const details =
        parsedAutoRetryStatusCodes.invalidTokens &&
        parsedAutoRetryStatusCodes.invalidTokens.length > 0
          ? `: ${parsedAutoRetryStatusCodes.invalidTokens.join(', ')}`
          : '';
      return showError(`${t('自动重试状态码格式不正确')}${details}`);
    }
    const requestQueue = updateArray.map((item) => {
      let value = '';
      if (typeof inputs[item.key] === 'boolean') {
        value = String(inputs[item.key]);
      } else {
        const normalizedMap = {
          AutomaticDisableStatusCodes: parsedAutoDisableStatusCodes.normalized,
          AutomaticRetryStatusCodes: parsedAutoRetryStatusCodes.normalized,
        };
        value = normalizedMap[item.key] ?? inputs[item.key];
      }
      return API.put('/api/option/', {
        key: item.key,
        value,
      });
    });
    setLoading(true);
    Promise.all(requestQueue)
      .then((res) => {
        if (res.some((response) => !response?.data?.success)) {
          return showError(t('部分保存失败，请重试'));
        }
        showSuccess(t('保存成功'));
        props.refresh();
      })
      .catch(() => {
        showError(t('保存失败，请重试'));
      })
      .finally(() => {
        setLoading(false);
      });
  }

  useEffect(() => {
    const currentInputs = { ...MONITOR_DEFAULTS };
    for (let key in props.options) {
      if (Object.prototype.hasOwnProperty.call(MONITOR_DEFAULTS, key)) {
        currentInputs[key] = props.options[key];
      }
    }
    setInputs(currentInputs);
    setPreviousList(null);
    setSyncing(false);
    setInputsRow(structuredClone(currentInputs));
    refForm.current?.setValues(currentInputs);
    return () => {
      syncRequest.current?.abort();
      syncRequest.current = null;
    };
  }, [props.options]);

  return (
    <>
      {rootUser && (
        <Card
          title={tMonitor('Scheduled test status')}
          bordered
          style={{ marginBottom: 15 }}
          headerExtraContent={
            <Button
              size='small'
              loading={channelTestStatusLoading}
              onClick={() => void loadChannelTestStatus(true)}
            >
              {tMonitor('Refresh test status')}
            </Button>
          }
        >
          {channelTestStatusError ? (
            <div className='text-sm text-[var(--semi-color-danger)]'>
              {channelTestStatusError}
            </div>
          ) : (
            <div className='space-y-3'>
              <div className='flex flex-wrap items-center gap-2'>
                <Tag color={channelTestStatusColor}>
                  {channelTestStatusText}
                </Tag>
                {channelTestStatus?.trigger && (
                  <span className='text-xs text-[var(--semi-color-text-2)]'>
                    {channelTestStatus.trigger === 'automatic'
                      ? tMonitor('Scheduled test')
                      : tMonitor('Manual test')}
                  </span>
                )}
                {channelTestStatus?.running && (
                  <span className='text-xs text-[var(--semi-color-text-2)]'>
                    {tMonitor('Testing channels, please wait')}
                  </span>
                )}
              </div>
              <div className='grid grid-cols-2 gap-2 text-sm md:grid-cols-5'>
                <div>
                  <div className='text-[var(--semi-color-text-2)]'>
                    {tMonitor('Total channels')}
                  </div>
                  <div className='font-semibold'>
                    {channelTestStatus?.total_channels ?? 0}
                  </div>
                </div>
                <div>
                  <div className='text-[var(--semi-color-text-2)]'>
                    {tMonitor('Healthy channels')}
                  </div>
                  <div className='font-semibold text-green-600'>
                    {channelTestStatus?.healthy_channels ?? 0}
                  </div>
                </div>
                <div>
                  <div className='text-[var(--semi-color-text-2)]'>
                    {tMonitor('Unhealthy channels')}
                  </div>
                  <div className='font-semibold text-red-600'>
                    {channelTestStatus?.unhealthy_channels ?? 0}
                  </div>
                </div>
                <div>
                  <div className='text-[var(--semi-color-text-2)]'>
                    {tMonitor('Skipped channels')}
                  </div>
                  <div className='font-semibold'>
                    {channelTestStatus?.skipped_channels ?? 0}
                  </div>
                </div>
                <div>
                  <div className='text-[var(--semi-color-text-2)]'>
                    {tMonitor('Test interval')}
                  </div>
                  <div className='font-semibold'>
                    {channelTestStatus?.interval_minutes ?? 0} {t('分钟')}
                  </div>
                </div>
              </div>
              <div className='text-xs text-[var(--semi-color-text-2)]'>
                {tMonitor('Last started')}:{' '}
                {formatChannelTestTime(channelTestStatus?.last_run_started_at)}
                {' · '}
                {tMonitor('Last completed')}:{' '}
                {formatChannelTestTime(channelTestStatus?.last_run_finished_at)}
                {' · '}
                {tMonitor('Tested models')}:{' '}
                {channelTestStatus?.tested_models ?? 0}/
                {channelTestStatus?.total_models ?? 0}
                {channelTestStatus?.last_run_duration_ms > 0 && (
                  <>
                    {' · '}
                    {t('耗时')}:{' '}
                    {(channelTestStatus.last_run_duration_ms / 1000).toFixed(1)}
                    s
                  </>
                )}
              </div>
              {channelTestStatus?.error && (
                <div className='rounded border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700'>
                  {tMonitor(channelTestStatus.error)}
                </div>
              )}
              {channelTestStatus?.failures?.length > 0 && (
                <div className='space-y-1 rounded border border-red-200 bg-red-50 px-3 py-2 text-sm'>
                  <div className='font-semibold text-red-700'>
                    {tMonitor('Channel failure details')}
                  </div>
                  {channelTestStatus.failures.map((failure) => (
                    <div key={`${failure.channel_id}-${failure.model}`}>
                      <span className='font-medium'>
                        #{failure.channel_id}{' '}
                        {failure.channel_name || tMonitor('Unnamed channel')}
                      </span>
                      <span className='ml-2'>{failure.model}</span>
                      <span className='ml-2 text-red-700'>
                        {tMonitor(failure.error)}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </Card>
      )}
      <Spin spinning={loading}>
        <Form
          values={inputs}
          getFormApi={(formAPI) => (refForm.current = formAPI)}
          style={{ marginBottom: 15 }}
        >
          <Form.Section text={t('监控设置')}>
            <Form.Select
              field='perf_metrics_setting.display_priority'
              label={tMonitor('Performance display priority')}
              extraText={tMonitor(
                'Applies to model cards and details for each visible group. If the preferred data is unavailable, display the other available data. Collection settings are unchanged.',
              )}
              optionList={[
                {
                  value: 'configured_first',
                  label: tMonitor(
                    'Configured monitoring first (fetched or manual)',
                  ),
                },
                {
                  value: 'passive_first',
                  label: tMonitor('Passive monitoring first'),
                },
                {
                  value: 'active_first',
                  label: tMonitor('Scheduled testing first'),
                },
              ]}
              style={{ width: '100%', maxWidth: 480 }}
              onChange={(value) =>
                setInputs({
                  ...inputs,
                  'perf_metrics_setting.display_priority': value,
                })
              }
            />
            <Form.Switch
              field='perf_metrics_setting.enabled'
              label={tMonitor('Collect passive model performance')}
              extraText={tMonitor(
                'Collects performance from actual relay requests for model details. No additional test requests are sent.',
              )}
              onChange={(value) =>
                setInputs({ ...inputs, 'perf_metrics_setting.enabled': value })
              }
            />
            <Form.TextArea
              field='perf_metrics_setting.model_allowlist'
              label={tMonitor('Passive performance model allowlist')}
              placeholder={tMonitor(
                'One exact model name per line or separated by commas',
              )}
              extraText={tMonitor(
                'Passive monitoring only records listed exact local model names before channel mapping. Leave empty to monitor no models. Names are case-sensitive; wildcards are not supported. Applies to all local groups. Only new samples are affected; historical data is retained.',
              )}
              autosize={{ minRows: 3, maxRows: 8 }}
              disabled={!inputs['perf_metrics_setting.enabled']}
              onChange={(value) =>
                setInputs({
                  ...inputs,
                  'perf_metrics_setting.model_allowlist': value,
                })
              }
            />
            <Form.TextArea
              field='perf_metrics_setting.model_display_priorities'
              label={tMonitor('Per-model performance display priority')}
              placeholder={
                'model-a=passive_first\nmodel-b=configured_first\nmodel-c=active_first'
              }
              extraText={tMonitor(
                'One local model per line: model=passive_first, configured_first, or active_first. Unlisted models use the global priority.',
              )}
              autosize={{ minRows: 3, maxRows: 8 }}
              onChange={(value) =>
                setInputs({
                  ...inputs,
                  'perf_metrics_setting.model_display_priorities': value,
                })
              }
            />
            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Switch
                  field={'monitor_setting.auto_test_channel_enabled'}
                  label={t('定时测试所有通道')}
                  size='default'
                  checkedText='｜'
                  uncheckedText='〇'
                  onChange={(value) =>
                    setInputs({
                      ...inputs,
                      'monitor_setting.auto_test_channel_enabled': value,
                    })
                  }
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  label={t('自动测试所有通道间隔时间')}
                  step={1}
                  min={1}
                  suffix={t('分钟')}
                  extraText={t('每隔多少分钟测试一次所有通道')}
                  placeholder={''}
                  field={'monitor_setting.auto_test_channel_minutes'}
                  onChange={(value) =>
                    setInputs({
                      ...inputs,
                      'monitor_setting.auto_test_channel_minutes':
                        parseInt(value),
                    })
                  }
                />
              </Col>
            </Row>
            <Form.TextArea
              field={ALLOWLIST}
              disabled={syncing}
              label={tMonitor('Scheduled test model allowlist')}
              placeholder={tMonitor(
                'One exact model name per line or separated by commas',
              )}
              extraText={
                <div className='flex flex-wrap items-center gap-2'>
                  {rootUser && (
                    <Button
                      htmlType='button'
                      size='small'
                      loading={syncing}
                      disabled={loading}
                      onClick={syncEnabledModels}
                    >
                      {tMonitor('Sync enabled channel models')}
                    </Button>
                  )}
                  {previousList !== null && (
                    <Button
                      htmlType='button'
                      size='small'
                      theme='borderless'
                      disabled={syncing || loading}
                      onClick={() => {
                        replaceAllowlist(previousList);
                        setPreviousList(null);
                      }}
                    >
                      {tMonitor('Undo sync')}
                    </Button>
                  )}
                  {tMonitor(
                    'Scheduled tests only test listed local model names before channel mapping. Leave empty to test no models. Manual tests are unaffected.',
                  )}
                </div>
              }
              autosize={{ minRows: 3, maxRows: 8 }}
              onChange={(value) => {
                setPreviousList(null);
                setInputs((prev) => ({ ...prev, [ALLOWLIST]: value }));
              }}
            />
            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  label={t('测试所有渠道的最长响应时间')}
                  step={1}
                  min={0}
                  suffix={t('秒')}
                  extraText={t(
                    '当运行通道全部测试时，超过此时间将自动禁用通道',
                  )}
                  placeholder={''}
                  field={'ChannelDisableThreshold'}
                  onChange={(value) =>
                    setInputs({
                      ...inputs,
                      ChannelDisableThreshold: String(value),
                    })
                  }
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.InputNumber
                  label={t('额度提醒阈值')}
                  step={1}
                  min={0}
                  suffix={'Token'}
                  extraText={t('低于此额度时将发送邮件提醒用户')}
                  placeholder={''}
                  field={'QuotaRemindThreshold'}
                  onChange={(value) =>
                    setInputs({
                      ...inputs,
                      QuotaRemindThreshold: String(value),
                    })
                  }
                />
              </Col>
            </Row>
            <Row gutter={16}>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Switch
                  field={'AutomaticDisableChannelEnabled'}
                  label={t('失败时自动禁用通道')}
                  size='default'
                  checkedText='｜'
                  uncheckedText='〇'
                  onChange={(value) => {
                    setInputs({
                      ...inputs,
                      AutomaticDisableChannelEnabled: value,
                    });
                  }}
                />
              </Col>
              <Col xs={24} sm={12} md={8} lg={8} xl={8}>
                <Form.Switch
                  field={'AutomaticEnableChannelEnabled'}
                  label={t('成功时自动启用通道')}
                  size='default'
                  checkedText='｜'
                  uncheckedText='〇'
                  onChange={(value) =>
                    setInputs({
                      ...inputs,
                      AutomaticEnableChannelEnabled: value,
                    })
                  }
                />
              </Col>
            </Row>
            <Row gutter={16}>
              <Col xs={24} sm={16}>
                <HttpStatusCodeRulesInput
                  label={t('自动禁用状态码')}
                  placeholder={t('例如：401, 403, 429, 500-599')}
                  extraText={t(
                    '支持填写单个状态码或范围（含首尾），使用逗号分隔',
                  )}
                  field={'AutomaticDisableStatusCodes'}
                  onChange={(value) =>
                    setInputs({ ...inputs, AutomaticDisableStatusCodes: value })
                  }
                  parsed={parsedAutoDisableStatusCodes}
                  invalidText={t('自动禁用状态码格式不正确')}
                />
                <HttpStatusCodeRulesInput
                  label={t('自动重试状态码')}
                  placeholder={t('例如：401, 403, 429, 500-599')}
                  extraText={t(
                    '支持填写单个状态码或范围（含首尾），使用逗号分隔；504 和 524 始终不重试，不受此处配置影响',
                  )}
                  field={'AutomaticRetryStatusCodes'}
                  onChange={(value) =>
                    setInputs({ ...inputs, AutomaticRetryStatusCodes: value })
                  }
                  parsed={parsedAutoRetryStatusCodes}
                  invalidText={t('自动重试状态码格式不正确')}
                />
                <Form.TextArea
                  label={t('自动禁用关键词')}
                  placeholder={t('一行一个，不区分大小写')}
                  extraText={t(
                    '当渠道返回错误中包含这些关键词时（不区分大小写），自动禁用通道',
                  )}
                  field={'AutomaticDisableKeywords'}
                  autosize={{ minRows: 6, maxRows: 12 }}
                  onChange={(value) =>
                    setInputs({ ...inputs, AutomaticDisableKeywords: value })
                  }
                />
              </Col>
            </Row>
            <Row>
              <Button
                size='default'
                disabled={syncing || loading}
                onClick={onSubmit}
              >
                {t('保存监控设置')}
              </Button>
            </Row>
          </Form.Section>
        </Form>
      </Spin>
    </>
  );
}
