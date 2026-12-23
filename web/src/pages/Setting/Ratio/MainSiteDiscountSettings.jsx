import React, { useEffect, useRef, useState } from 'react';
import {
  Button,
  Card,
  Input,
  Popconfirm,
  Select,
  Table,
  Tag,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../helpers';
import MainSiteDiscountEditor, {
  discountToTenths,
  mainSiteDiscountsUrl,
} from './components/MainSiteDiscountEditor';

const rulesUrl = `${mainSiteDiscountsUrl}/rules`;

export default function MainSiteDiscountSettings() {
  const { t } = useTranslation();
  const [catalog, setCatalog] = useState({ models: [], rules: [] });
  const [loading, setLoading] = useState(true);
  const [reload, setReload] = useState(0);
  const [modelName, setModelName] = useState('');
  const [focusGroup, setFocusGroup] = useState('');
  const [search, setSearch] = useState('');
  const [defaultGroups, setDefaultGroups] = useState(null);
  const [clearedRule, setClearedRule] = useState(null);
  const [editorSaving, setEditorSaving] = useState(false);
  const [removing, setRemoving] = useState(false);
  const editor = useRef(null);

  useEffect(() => {
    const request = new AbortController();
    setLoading(true);
    API.get(rulesUrl, { signal: request.signal })
      .then(({ data }) => {
        if (request.signal.aborted) return;
        if (!data.success) throw new Error(data.message);
        setCatalog(data.data);
      })
      .catch((error) => {
        if (!request.signal.aborted) showError(error.message);
      })
      .finally(() => {
        if (!request.signal.aborted) setLoading(false);
      });
    return () => request.abort();
  }, [reload]);

  const refreshRules = () => setReload((current) => current + 1);
  const selectModel = (name, group = '') => {
    setModelName(name || '');
    setFocusGroup(group);
    setClearedRule(null);
  };

  const removeRule = async (rule) => {
    setRemoving(true);
    try {
      const { data } = await API.delete(rulesUrl, {
        data: { rule_key: rule.rule_key, group_name: rule.group_name },
      });
      if (!data.success) throw new Error(data.message);
      setClearedRule(rule);
      showSuccess(t('保存成功'));
      refreshRules();
    } catch (error) {
      showError(error.message);
    } finally {
      setRemoving(false);
    }
  };

  const models = [
    ...new Set([...catalog.models, ...(modelName ? [modelName] : [])]),
  ];
  const query = search.trim().toLowerCase();
  const rules = catalog.rules.filter(({ model_name, group_name }) =>
    [model_name, group_name].some((value) =>
      value.toLowerCase().includes(query),
    ),
  );
  const busy = editorSaving || removing;

  return (
    <div className='flex flex-col gap-4'>
      <Card title={t('Main-site default discounts by billing group')}>
        <MainSiteDiscountEditor
          disabled={busy}
          onSave={(settings) => setDefaultGroups(settings.groups)}
          onSavingChange={setEditorSaving}
        />
      </Card>
      <div ref={editor}>
        <Card title={t('Model discounts by billing group')}>
          <Select
            aria-label={t('模型')}
            placeholder={t('选择模型')}
            optionList={models.map((name) => ({ label: name, value: name }))}
            style={{ width: '100%', maxWidth: 420 }}
            filter
            showClear
            loading={loading}
            disabled={busy}
            value={modelName || undefined}
            onChange={(name) => selectModel(name)}
          />
          {modelName && (
            <div className='mt-4'>
              <MainSiteDiscountEditor
                key={modelName}
                modelName={modelName}
                focusGroup={focusGroup}
                clearedRule={clearedRule}
                defaultGroups={defaultGroups}
                disabled={busy}
                onSave={refreshRules}
                onSavingChange={setEditorSaving}
              />
            </div>
          )}
        </Card>
      </div>
      <Card
        title={t('Configured model discounts')}
        headerExtraContent={
          <Button loading={loading} onClick={refreshRules}>
            {t('刷新')}
          </Button>
        }
      >
        <Input
          aria-label={t('Search models and billing groups')}
          placeholder={t('Search models and billing groups')}
          value={search}
          onChange={setSearch}
          showClear
          style={{ width: '100%', maxWidth: 420, marginBottom: 12 }}
        />
        <Table
          rowKey={(row) => JSON.stringify([row.rule_key, row.group_name])}
          loading={loading || removing}
          pagination={{ pageSize: 10 }}
          dataSource={rules}
          columns={[
            {
              title: t('模型'),
              dataIndex: 'model_name',
              render: (name, rule) =>
                name || <span title={rule.rule_key}>{t('Unknown model')}</span>,
            },
            { title: t('分组'), dataIndex: 'group_name' },
            {
              title: t('折扣'),
              dataIndex: 'ratio',
              render: (ratio) =>
                t('{{discount}}折', { discount: discountToTenths(ratio) }),
            },
            {
              title: t('状态'),
              dataIndex: 'available',
              render: (available) =>
                available ? (
                  <Tag color='green'>{t('可用')}</Tag>
                ) : (
                  <Tag color='grey'>{t('Currently unavailable')}</Tag>
                ),
            },
            {
              title: t('操作'),
              render: (_, rule) => (
                <div className='flex flex-wrap gap-1'>
                  <Button
                    theme='borderless'
                    disabled={busy || !rule.available}
                    onClick={() => {
                      selectModel(rule.model_name, rule.group_name);
                      editor.current?.scrollIntoView({ block: 'start' });
                    }}
                  >
                    {t('编辑')}
                  </Button>
                  <Popconfirm
                    title={t('Clear this model discount?')}
                    onConfirm={() => removeRule(rule)}
                    disabled={busy}
                  >
                    <Button theme='borderless' type='danger' disabled={busy}>
                      {t('清除')}
                    </Button>
                  </Popconfirm>
                </div>
              ),
            },
          ]}
        />
      </Card>
    </div>
  );
}
