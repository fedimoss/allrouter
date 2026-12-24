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

import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Input,
  Radio,
  RadioGroup,
  Space,
  Table,
  TextArea,
  Typography,
} from '@douyinfe/semi-ui';
import { IconCopy, IconDelete, IconPlus } from '@douyinfe/semi-icons';
import { useTranslation } from 'react-i18next';
import { API, copy, showError, showSuccess } from '../../../helpers';
import {
  DEFAULT_TOOL_PRICES,
  initialToolPrices,
  parseToolPricesJson,
  TOOL_PRICE_OPTION_KEY,
  toolPriceRowsToObject,
} from './toolPriceUtils';

const { Text } = Typography;

export default function ToolPriceSettings({ options, refresh }) {
  const { t } = useTranslation();
  const [rows, setRows] = useState([]);
  const [mode, setMode] = useState('visual');
  const [jsonText, setJsonText] = useState('');
  const [saving, setSaving] = useState(false);
  const nextId = useRef(0);
  const raw = options?.[TOOL_PRICE_OPTION_KEY];

  const loadPrices = (prices) => {
    setRows(
      Object.entries(prices).map(([key, price]) => ({
        id: nextId.current++,
        key,
        price: String(price),
      })),
    );
    setJsonText(JSON.stringify(prices, null, 2));
  };

  useEffect(() => {
    loadPrices(initialToolPrices(raw));
  }, [raw]);

  const describeError = (error) => {
    switch (error.code) {
      case 'object':
        return t('JSON must be an object');
      case 'key':
        return t('Tool identifier cannot be empty');
      case 'duplicate':
        return t('Tool identifiers must be unique');
      case 'price':
        return t(
          'Tool prices must be finite non-negative numbers; use 0 to disable a charge',
        );
      default:
        return t('Please fix JSON errors before saving');
    }
  };

  const validation = useMemo(() => {
    try {
      return {
        prices:
          mode === 'json'
            ? parseToolPricesJson(jsonText)
            : toolPriceRowsToObject(rows),
      };
    } catch (error) {
      return { error };
    }
  }, [mode, jsonText, rows]);

  const switchMode = (value) => {
    if (validation.error) {
      showError(describeError(validation.error));
      return;
    }
    loadPrices(validation.prices);
    setMode(value);
  };

  const updateRow = (id, field, value) => {
    setRows((current) =>
      current.map((row) => (row.id === id ? { ...row, [field]: value } : row)),
    );
  };

  const handleSave = async () => {
    if (validation.error) return showError(describeError(validation.error));
    setSaving(true);
    try {
      const res = await API.put('/api/option/', {
        key: TOOL_PRICE_OPTION_KEY,
        value: JSON.stringify(validation.prices),
      });
      if (!res.data.success)
        return showError(res.data.message || t('保存失败'));
      showSuccess(t('保存成功'));
      await refresh?.();
    } catch (error) {
      showError(error.message || t('保存失败'));
    } finally {
      setSaving(false);
    }
  };

  const columns = [
    {
      title: t('Tool identifier'),
      dataIndex: 'key',
      render: (value, row) => (
        <Input
          aria-label={t('Tool identifier')}
          value={value}
          disabled={saving}
          placeholder='web_search_preview:gpt-4o*'
          onChange={(key) => updateRow(row.id, 'key', key)}
        />
      ),
    },
    {
      title: t('Price ($/1K calls)'),
      dataIndex: 'price',
      width: 210,
      render: (value, row) => (
        <Input
          type='number'
          min={0}
          step='any'
          aria-label={t('Price ($/1K calls)') + ': ' + row.key}
          value={value}
          disabled={saving}
          onChange={(price) => updateRow(row.id, 'price', price)}
        />
      ),
    },
    {
      title: t('操作'),
      width: 64,
      render: (_, row) => (
        <Button
          aria-label={t('删除')}
          icon={<IconDelete />}
          type='danger'
          theme='borderless'
          disabled={saving}
          onClick={() =>
            setRows((current) => current.filter((item) => item.id !== row.id))
          }
        />
      ),
    },
  ];

  return (
    <div style={{ maxWidth: 1000 }}>
      <Banner
        type='info'
        closeIcon={null}
        style={{ marginBottom: 16 }}
        description={
          <>
            <div>
              {t(
                'Configure per-tool unit prices ($/1K calls). Per-request models do not incur additional tool fees.',
              )}
            </div>
            <div>
              {t(
                'Use tool_name for a default price and tool_name:model_prefix* for a model override. The longest matching prefix wins; 0 disables that charge.',
              )}
            </div>
            <div>
              {t(
                'Tool prices apply only when upstream usage is collected; configuring a tool does not enable it.',
              )}
            </div>
          </>
        }
      />
      <RadioGroup
        type='button'
        size='small'
        value={mode}
        disabled={saving}
        onChange={(event) => switchMode(event.target.value)}
        style={{ marginBottom: 12 }}
      >
        <Radio value='visual'>{t('可视化编辑')}</Radio>
        <Radio value='json'>JSON</Radio>
      </RadioGroup>
      {mode === 'visual' ? (
        <Table
          columns={columns}
          dataSource={rows}
          rowKey='id'
          size='small'
          pagination={false}
          scroll={{ x: 560 }}
        />
      ) : (
        <TextArea
          aria-label={t('Tool prices JSON')}
          value={jsonText}
          disabled={saving}
          onChange={setJsonText}
          autosize={{ minRows: 10, maxRows: 24 }}
          style={{ fontFamily: 'monospace' }}
        />
      )}
      {validation.error && (
        <Text
          type='danger'
          role='alert'
          style={{ display: 'block', marginTop: 8 }}
        >
          {describeError(validation.error)}
        </Text>
      )}
      <div
        style={{
          display: 'flex',
          flexWrap: 'wrap',
          justifyContent: 'space-between',
          gap: 12,
          marginTop: 16,
        }}
      >
        <Space>
          {mode === 'visual' ? (
            <Button
              icon={<IconPlus />}
              disabled={saving}
              onClick={() =>
                setRows((current) => [
                  ...current,
                  { id: nextId.current++, key: '', price: '0' },
                ])
              }
            >
              {t('添加')}
            </Button>
          ) : (
            <Button icon={<IconCopy />} onClick={() => copy(jsonText)}>
              {t('复制')}
            </Button>
          )}
          <Button
            disabled={saving}
            onClick={() => loadPrices(DEFAULT_TOOL_PRICES)}
          >
            {t('恢复默认')}
          </Button>
        </Space>
        <Button
          type='primary'
          theme='solid'
          loading={saving}
          disabled={!!validation.error}
          onClick={handleSave}
        >
          {t('Save tool prices')}
        </Button>
      </div>
    </div>
  );
}
