import React, { useEffect, useRef, useState } from 'react';
import { Button, InputNumber, Spin, Typography } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../../helpers';

const { Text } = Typography;
export const mainSiteDiscountsUrl = '/api/option/main_site_discounts';
export const discountToTenths = (ratio) =>
  ratio == null ? '' : Number((ratio * 10).toFixed(8));

export default function MainSiteDiscountEditor({
  modelName = '',
  focusGroup,
  defaultGroups,
  clearedRule,
  disabled = false,
  onSave,
  onSavingChange,
}) {
  const { t } = useTranslation();
  const [data, setData] = useState(null);
  const [values, setValues] = useState({});
  const [savedValues, setSavedValues] = useState({});
  const [cache, setCache] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [reload, setReload] = useState(0);
  const focusInput = useRef(null);
  const url = modelName
    ? `${mainSiteDiscountsUrl}?model=${encodeURIComponent(modelName)}`
    : mainSiteDiscountsUrl;

  useEffect(() => {
    let active = true;
    setLoading(true);
    API.get(url)
      .then(({ data: response }) => {
        if (!active) return;
        if (!response.success) throw new Error(response.message);
        const settings = response.data.settings;
        setData(response.data);
        const initialValues = Object.fromEntries(
          Object.entries(settings.groups || {}).map(([group, ratio]) => [
            group,
            discountToTenths(ratio),
          ]),
        );
        setValues(initialValues);
        setSavedValues(initialValues);
        setCache(discountToTenths(settings.cache));
      })
      .catch((error) => {
        if (!active) return;
        setData(null);
        showError(error.message);
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [url, reload]);

  useEffect(() => {
    if (!loading && focusGroup) {
      focusInput.current?.querySelector('input')?.focus();
    }
  }, [focusGroup, loading]);

  useEffect(() => {
    if (loading || clearedRule?.model_name !== modelName) return;
    const group = clearedRule.group_name;
    setValues((current) => ({ ...current, [group]: '' }));
    setSavedValues((current) => ({ ...current, [group]: '' }));
  }, [clearedRule, loading, modelName]);

  const getValue = (source, group) =>
    Object.hasOwn(source, group) ? source[group] : '';
  const entries = (data?.groups || [])
    .map((group) => [group, getValue(values, group)])
    .filter(([group, value]) =>
      modelName ? value !== getValue(savedValues, group) : value !== '',
    );

  const save = async () => {
    const valid = (value) =>
      Number.isFinite(value) && value >= 1 && value <= 10;
    if (
      entries.some(([, value]) => value !== '' && !valid(value)) ||
      (!modelName && cache !== '' && !valid(cache))
    ) {
      showError(t('折扣必须在 1 到 10 之间'));
      return;
    }
    setSaving(true);
    onSavingChange?.(true);
    try {
      const payload = {
        groups: Object.fromEntries(
          entries.map(([group, value]) => [
            group,
            value === '' ? null : value / 10,
          ]),
        ),
      };
      if (!modelName && cache !== '') payload.cache = cache / 10;
      const { data: response } = modelName
        ? await API.patch(url, payload)
        : await API.put(url, payload);
      if (!response.success) throw new Error(response.message);
      showSuccess(t('保存成功'));
      setSavedValues(values);
      onSave?.(payload);
    } catch (error) {
      showError(error.message);
    } finally {
      setSaving(false);
      onSavingChange?.(false);
    }
  };

  return (
    <Spin spinning={loading}>
      {!data && !loading && (
        <Button
          htmlType='button'
          onClick={() => setReload((current) => current + 1)}
        >
          {t('重试')}
        </Button>
      )}
      {data && modelName && data.groups.length === 0 && (
        <Text type='tertiary'>
          {t('No billing groups are available for this model.')}
        </Text>
      )}
      {data && (!modelName || data.groups.length > 0) && (
        <div className='flex flex-col gap-3'>
          <Text size='small' type='tertiary'>
            {modelName
              ? t(
                  'Leave blank to inherit the main-site discount for this group.',
                )
              : t(
                  'Enter 8 for 80% of the existing price. Leave blank for full price.',
                )}
          </Text>
          <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
            {data.groups.map((group) => (
              <label
                key={group}
                ref={group === focusGroup ? focusInput : null}
                className='flex flex-col gap-1'
              >
                <Text>{group}</Text>
                <InputNumber
                  aria-label={group}
                  min={1}
                  max={10}
                  step={0.1}
                  value={getValue(values, group)}
                  placeholder={String(
                    discountToTenths(
                      (defaultGroups ?? data.defaults.groups)?.[group],
                    ) || 10,
                  )}
                  disabled={disabled || loading || saving}
                  onChange={(value) =>
                    setValues((current) => ({
                      ...current,
                      [group]:
                        value == null || value === '' ? '' : Number(value),
                    }))
                  }
                />
              </label>
            ))}
            {!modelName && (
              <label className='flex flex-col gap-1'>
                <Text>{t('Main-site cache discount')}</Text>
                <InputNumber
                  aria-label={t('Main-site cache discount')}
                  min={1}
                  max={10}
                  step={0.1}
                  value={cache}
                  placeholder='10'
                  disabled={disabled || loading || saving}
                  onChange={(value) =>
                    setCache(value == null || value === '' ? '' : Number(value))
                  }
                />
              </label>
            )}
          </div>
          <div>
            <Button
              htmlType='button'
              loading={saving}
              disabled={
                disabled || loading || Boolean(modelName && !entries.length)
              }
              onClick={save}
            >
              {t('Save discounts')}
            </Button>
          </div>
        </div>
      )}
    </Spin>
  );
}
