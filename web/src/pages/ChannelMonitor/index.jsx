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

import React, { useCallback, useEffect, useState } from 'react';
import { Card, Spin, TabPane, Tabs } from '@douyinfe/semi-ui';
import { API, isRoot, showError, toBoolean } from '../../helpers';
import ChannelMonitorManager from '../../components/table/channel-monitor/ChannelMonitorManager';
import SettingsMonitoring from '../Setting/Operation/SettingsMonitoring';

const MONITOR_OPTION_DEFAULTS = {
  ChannelDisableThreshold: 0,
  QuotaRemindThreshold: 0,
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
  'monitor_setting.auto_test_channel_model_allowlist': '',
};

const ChannelMonitorPage = () => {
  const rootUser = isRoot();
  const [activeTab, setActiveTab] = useState('monitors');
  const [options, setOptions] = useState(MONITOR_OPTION_DEFAULTS);
  const [optionsLoading, setOptionsLoading] = useState(false);
  const [optionsLoaded, setOptionsLoaded] = useState(false);

  const loadMonitorOptions = useCallback(async () => {
    if (!rootUser) return;
    setOptionsLoading(true);
    try {
      const res = await API.get('/api/option/');
      const { success, message, data } = res.data;
      if (success) {
        const next = { ...MONITOR_OPTION_DEFAULTS };
        (data || []).forEach((item) => {
          if (
            Object.prototype.hasOwnProperty.call(
              MONITOR_OPTION_DEFAULTS,
              item.key,
            )
          ) {
            if (typeof MONITOR_OPTION_DEFAULTS[item.key] === 'boolean') {
              next[item.key] = toBoolean(item.value);
            } else {
              next[item.key] = item.value;
            }
          }
        });
        setOptions(next);
        setOptionsLoaded(true);
      } else {
        showError(message);
      }
    } catch {
      showError('加载监控设置失败');
    } finally {
      setOptionsLoading(false);
    }
  }, [rootUser]);

  useEffect(() => {
    if (activeTab === 'settings' && rootUser && !optionsLoaded) {
      void loadMonitorOptions();
    }
  }, [activeTab, rootUser, optionsLoaded, loadMonitorOptions]);

  return (
    <div className='px-2 py-2'>
      <Card bordered={false} bodyStyle={{ padding: '16px 20px' }}>
        <Tabs type='line' activeKey={activeTab} onChange={setActiveTab}>
          <TabPane tab='模型分组监控' itemKey='monitors'>
            <div className='pt-3'>
              <ChannelMonitorManager />
            </div>
          </TabPane>
          {rootUser && (
            <TabPane tab='系统监控设置' itemKey='settings'>
              <div className='pt-3'>
                <Spin spinning={optionsLoading} size='large'>
                  <SettingsMonitoring
                    options={options}
                    refresh={loadMonitorOptions}
                  />
                </Spin>
              </div>
            </TabPane>
          )}
        </Tabs>
      </Card>
    </div>
  );
};

export default ChannelMonitorPage;
