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

// Run from web/: bunx i18next-cli sync --config src/i18n/upstream-monitor/i18next.config.js
export default {
  locales: ['en', 'zh-CN', 'zh-TW', 'fr', 'ru', 'ja', 'vi'],
  extract: {
    input: [
      'src/hooks/channels/upstreamMonitorUtils.js',
      'src/components/table/channel-monitor/ChannelMonitorManager.jsx',
      'src/components/table/channel-monitor/ChannelMonitorConfigModal.jsx',
      'src/components/table/channel-monitor/ChannelMonitorPreviewModal.jsx',
      'src/components/table/channels/modals/ChannelUpstreamMonitorModal.jsx',
      'src/components/table/channels/UpstreamMonitorHistory.jsx',
      'src/components/table/model-pricing/ChannelStatusBadge.jsx',
      'src/components/table/model-pricing/UpstreamMonitorStatusBadge.jsx',
      'src/components/table/model-pricing/modal/ModelDetailSideSheet.jsx',
      'src/components/table/model-pricing/modal/components/ModelPerformance.jsx',
      'src/components/table/model-pricing/modal/components/PerformanceDashboard.jsx',
      'src/components/table/model-pricing/modal/components/ModelUpstreamMonitor.jsx',
      'src/pages/Setting/Operation/SettingsMonitoring.jsx',
    ],
    output: 'src/i18n/upstream-monitor/{{language}}.json',
    primaryLanguage: 'en',
    defaultNS: 'upstreamMonitor',
    sort: true,
    removeUnusedKeys: false,
    nsSeparator: false,
    keySeparator: false,
    mergeNamespaces: true,
  },
};
