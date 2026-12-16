import React, { useEffect, useState } from 'react';
import {
  Banner,
  Button,
  Popconfirm,
  Select,
  Space,
  Table,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../helpers';

const rulesUrl = '/api/option/model_paid_quota_rules';

export default function ModelPaidQuotaRules() {
  const { t } = useTranslation();
  const [groups, setGroups] = useState([]);
  const [rules, setRules] = useState([]);
  const [legacyModels, setLegacyModels] = useState([]);
  const [group, setGroup] = useState('');
  const [model, setModel] = useState('');
  const [models, setModels] = useState([]);
  const [loadingModels, setLoadingModels] = useState(false);
  const [saving, setSaving] = useState(false);

  const loadRules = async () => {
    try {
      const { data } = await API.get(rulesUrl);
      if (!data.success) {
        showError(data.message);
        return;
      }
      setGroups(data.data.groups);
      setRules(data.data.rules);
      setLegacyModels(data.data.legacy_models);
    } catch (error) {
      showError(error);
    }
  };

  useEffect(() => {
    loadRules();
  }, []);

  useEffect(() => {
    if (!group) return;
    const request = new AbortController();
    API.get(`${rulesUrl}/models`, {
      params: { group },
      signal: request.signal,
    })
      .then(({ data }) => {
        if (request.signal.aborted) return;
        if (data.success) setModels(data.data);
        else showError(data.message);
      })
      .catch((error) => {
        if (!request.signal.aborted) showError(error);
      })
      .finally(() => {
        if (!request.signal.aborted) setLoadingModels(false);
      });
    return () => request.abort();
  }, [group]);

  const changeGroup = (value) => {
    if ((value || '') === group) return;
    setGroup(value || '');
    setModel('');
    setModels([]);
    setLoadingModels(Boolean(value));
  };

  const saveRule = async (groupName, modelName, enabled) => {
    setSaving(true);
    try {
      const { data } = await API.put(rulesUrl, {
        group_name: groupName,
        model_name: modelName,
        enabled,
      });
      if (!data.success) {
        showError(data.message);
        return;
      }
      showSuccess(t('保存成功'));
      await loadRules();
    } catch (error) {
      showError(error);
    } finally {
      setSaving(false);
    }
  };

  const alreadyEnabled = rules.some(
    (rule) => rule.group_name === group && rule.model_name === model,
  );

  return (
    <Space vertical align='start' style={{ width: '100%' }}>
      {legacyModels.length > 0 && (
        <Banner
          type='warning'
          title={t('Reconfigure legacy rules by site and group')}
          description={legacyModels.join(', ')}
        />
      )}
      <Typography.Text type='secondary'>
        {t(
          'Matching calls require recharged balance even when the user has rewards or a subscription.',
        )}
      </Typography.Text>
      <Space wrap>
        <Select
          aria-label={t('分组')}
          placeholder={t('选择分组')}
          optionList={groups.map((name) => ({ label: name, value: name }))}
          style={{ width: 180 }}
          filter
          value={group || undefined}
          onChange={changeGroup}
        />
        <Select
          aria-label={t('模型')}
          placeholder={t('选择模型')}
          optionList={models.map(({ model_name, marketplace_hidden }) => ({
            label: marketplace_hidden
              ? `${model_name} (${t('Hidden from the marketplace')})`
              : model_name,
            value: model_name,
          }))}
          style={{ width: 310 }}
          filter
          disabled={!group}
          loading={loadingModels}
          value={model || undefined}
          onChange={setModel}
        />
        <Button
          type='primary'
          theme='solid'
          loading={saving}
          disabled={!group || !model || alreadyEnabled}
          onClick={() => saveRule(group, model, true)}
        >
          {t('Require recharged balance')}
        </Button>
      </Space>
      <Table
        style={{ width: '100%' }}
        rowKey={(record) =>
          JSON.stringify([record.group_name, record.model_name])
        }
        loading={saving}
        dataSource={rules}
        pagination={{ pageSize: 10 }}
        columns={[
          { title: t('分组'), dataIndex: 'group_name' },
          { title: t('模型'), dataIndex: 'model_name' },
          {
            title: t('操作'),
            render: (_, record) => (
              <Popconfirm
                title={t('Remove the recharged balance requirement?')}
                onConfirm={() =>
                  saveRule(record.group_name, record.model_name, false)
                }
              >
                <Button type='danger' theme='borderless' disabled={saving}>
                  {t('移除')}
                </Button>
              </Popconfirm>
            ),
          },
        ]}
      />
    </Space>
  );
}
