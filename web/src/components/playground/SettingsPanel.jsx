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
import { Select } from '@douyinfe/semi-ui';
import { ChevronDown, PanelsTopLeft, X } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { renderGroupOption, selectFilter } from '../../helpers';
import ParameterControl from './ParameterControl';
import ImageUrlInput from './ImageUrlInput';
import ConfigManager from './ConfigManager';
import CustomRequestEditor from './CustomRequestEditor';
import { MiniMaxH3VideoForm } from './VideoGenerationArea';
// Seedance 表单独立于 H3，避免两套模型的参数和状态互相耦合。
import { SeedanceVideoForm } from './SeedanceVideoArea';
import { MINIMAX_H3_MODELS } from '../../constants/playground.constants';

const ToggleSwitch = ({ checked, disabled, onChange }) => {
  return (
    <button
      type='button'
      className='playground-v2-switch'
      data-active={checked}
      data-disabled={disabled}
      disabled={disabled}
      onClick={() => !disabled && onChange(!checked)}
      aria-pressed={checked}
    />
  );
};

const SettingsPanel = ({
  inputs,
  parameterEnabled,
  models,
  groups,
  styleState,
  showDebugPanel,
  customRequestMode,
  customRequestBody,
  onInputChange,
  onParameterToggle,
  onCloseSettings,
  onConfigImport,
  onConfigReset,
  onCustomRequestModeChange,
  onCustomRequestBodyChange,
  previewPayload,
  messages,
  miniMaxH3VideoController,
  isMiniMaxH3: isMiniMaxH3Override, // 操练场按面板类型算好后传入，覆盖仅按模型名的判断
  // 由 Playground 传入当前模型是否命中 Seedance 面板及其控制器。
  isSeedanceVideo,
  seedanceVideoController,
}) => {
  const { t } = useTranslation();
  console.log('groups==', groups);
  const isMiniMaxH3 =
    isMiniMaxH3Override ?? MINIMAX_H3_MODELS.includes(inputs.model); // 没传入时退回按标准模型名判断
  // 视频面板统一隐藏通用聊天参数，只保留模型专用表单。
  const isVideoPanel = isMiniMaxH3 || isSeedanceVideo;

  const currentConfig = {
    inputs,
    parameterEnabled,
    showDebugPanel,
    customRequestMode,
    customRequestBody,
  };

  return (
    <div className='playground-v2-settings h-full'>
      {styleState.isMobile && (
        <div className='playground-v2-settings-header'>
          <div>
            <h2 className='playground-v2-panel-title'>{t('操练场设置')}</h2>
            <div className='playground-v2-panel-subtitle'>
              {t('按模型、分组和采样参数实时调整对话请求。')}
            </div>
          </div>

          <button
            type='button'
            className='playground-v2-icon-button'
            onClick={onCloseSettings || (() => {})}
            aria-label={t('关闭')}
          >
            <X size={16} />
          </button>
        </div>
      )}

      <div className='playground-v2-settings-body'>
        <div className='playground-v2-settings-stack'>
          <div className='playground-v2-settings-section'>
            <div className='playground-v2-section-kicker'>Model Config</div>
            <div
              className='playground-v2-settings-stack'
              style={{ gap: '16px' }}
            >
              <div className='playground-v2-field'>
                <label className='playground-v2-field-label'>{t('模型')}</label>
                <Select
                  placeholder={t('请选择模型')}
                  selection
                  filter={selectFilter}
                  searchPosition='dropdown'
                  optionList={models}
                  value={inputs.model}
                  disabled={customRequestMode}
                  className='playground-v2-select'
                  dropdownClassName='playground-v2-select-dropdown'
                  dropdownStyle={{ maxWidth: '100%' }}
                  arrowIcon={<ChevronDown size={16} strokeWidth={2.25} />}
                  onChange={(value) => onInputChange('model', value)}
                />
              </div>

              <div className='playground-v2-field'>
                <label className='playground-v2-field-label'>{t('分组')}</label>
                <Select
                  placeholder={t('请选择分组')}
                  selection
                  filter={selectFilter}
                  searchPosition='dropdown'
                  optionList={groups}
                  value={inputs.group}
                  disabled={customRequestMode}
                  className='playground-v2-select'
                  dropdownClassName='playground-v2-select-dropdown'
                  dropdownStyle={{ maxWidth: '100%' }}
                  arrowIcon={<ChevronDown size={16} strokeWidth={2.25} />}
                  renderOptionItem={renderGroupOption}
                  onChange={(value) => onInputChange('group', value)}
                />
              </div>
            </div>
          </div>

          {isMiniMaxH3 && !styleState.isMobile && miniMaxH3VideoController && (
            <MiniMaxH3VideoForm controller={miniMaxH3VideoController} compact />
          )}

          {/* 桌面端把 Seedance 表单放在左侧设置栏的 compact 区域。 */}
          {isSeedanceVideo &&
            !styleState.isMobile &&
            seedanceVideoController && (
              <SeedanceVideoForm controller={seedanceVideoController} compact />
            )}

          {/* 视频模型不展示图片 URL、采样参数等通用聊天配置。 */}
          {!isVideoPanel && (
            <>
              <ImageUrlInput
                imageUrls={inputs.imageUrls}
                imageEnabled={inputs.imageEnabled}
                disabled={customRequestMode}
                onImageUrlsChange={(urls) => onInputChange('imageUrls', urls)}
                onImageEnabledChange={(enabled) =>
                  onInputChange('imageEnabled', enabled)
                }
              />

              <ParameterControl
                inputs={inputs}
                parameterEnabled={parameterEnabled}
                onInputChange={onInputChange}
                onParameterToggle={onParameterToggle}
                disabled={customRequestMode}
              />

              <CustomRequestEditor
                customRequestMode={customRequestMode}
                customRequestBody={customRequestBody}
                onCustomRequestModeChange={onCustomRequestModeChange}
                onCustomRequestBodyChange={onCustomRequestBodyChange}
                defaultPayload={previewPayload}
              />
            </>
          )}

          {!isVideoPanel && (
            <div className='playground-v2-settings-section'>
              <div className='playground-v2-section-kicker'>Configuration</div>
              <ConfigManager
                currentConfig={currentConfig}
                onConfigImport={onConfigImport}
                onConfigReset={onConfigReset}
                styleState={styleState}
                messages={messages}
              />
            </div>
          )}

          {!isVideoPanel && (
            <div className='playground-v2-settings-section'>
              <div className='playground-v2-toggle-row'>
                <div>
                  <div className='playground-v2-field-label'>
                    <PanelsTopLeft size={16} />
                    {t('流式输出')}
                  </div>
                  <div className='playground-v2-field-hint'>
                    {t('开启后将实时接收响应，并在调试面板中查看 SSE 数据流。')}
                  </div>
                </div>

                <ToggleSwitch
                  checked={inputs.stream}
                  disabled={customRequestMode}
                  onChange={(checked) => onInputChange('stream', checked)}
                />
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};

export default SettingsPanel;
