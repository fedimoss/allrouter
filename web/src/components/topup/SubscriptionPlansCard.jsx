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
  Badge,
  Button,
  Card,
  Divider,
  Select,
  Skeleton,
  Space,
  Tag,
  Tooltip,
  Typography,
  Progress,
} from '@douyinfe/semi-ui';
import {
  API,
  showError,
  showSuccess,
  renderQuota,
  renderNumber,
  getQuotaPerUnit,
} from '../../helpers';
// 使用统一的币种格式化工具，替代旧的 getCurrencyConfig 静态方法
// formatDisplayMoney：将金额格式化为带币种符号的显示字符串
// normalizeDisplayCurrency：标准化币种配置，确保 symbol / currency / unitPrice 等字段均有合理默认值
import {
  formatDisplayMoney, // 格式化金额为带币种符号的字符串（如 "$9.99"、"¥69.00"）
  normalizeDisplayCurrency, // 标准化币种配置对象，补全缺失字段并设置默认值
} from '../../helpers/currency';
import { RefreshCw, Sparkles } from 'lucide-react';
import SubscriptionPurchaseModal from './modals/SubscriptionPurchaseModal';
import CryptoPaymentDrawer from './CryptoPaymentDrawer';
import {
  isLakalaQRCodePayment,
  saveLakalaQRCodePayment,
  LAKALA_QRCODE_ROUTE,
} from '../../helpers/lakalaPayment';
import {
  formatSubscriptionDuration,
  formatSubscriptionResetPeriod,
  formatSubscriptionWindowSeconds,
  formatSubscriptionWindowType,
  getSubscriptionQuotaWindows,
  getSubscriptionQuotaWindowMode,
  getSubscriptionWeeklyAmount,
  getSubscriptionWeeklyUsed,
  getSubscriptionWeeklyRemaining,
  getSubscriptionWeeklyResetAt,
  getSubscriptionFiveHourAmount,
  getSubscriptionFiveHourUsed,
  getSubscriptionFiveHourRemaining,
  getSubscriptionFiveHourResetAt,
} from '../../helpers/subscriptionFormat';

const { Text } = Typography;

// 过滤易支付方式
function getEpayMethods(payMethods = []) {
  return (payMethods || []).filter(
    (m) => m?.type && m.type !== 'stripe' && m.type !== 'creem',
  );
}

function isPaymentResponseSuccessful(response) {
  // Accept both an Axios response (`response.data`) and a parsed fetch
  // payload.  Older payment endpoints signal success via
  // `message: "success"`, while newer endpoints use `success: true`.
  return (
    response?.data?.success === true ||
    response?.data?.message === 'success' ||
    response?.success === true ||
    response?.message === 'success'
  );
}

function getSubscriptionPurchaseScopeKey(plan) {
  const group = String(plan?.purchase_limit_group || '')
    .trim()
    .toLowerCase();
  if (group) {
    return `group:${Number(plan?.provider_id || 0)}:${group}`;
  }
  return plan?.id ? `plan:${plan.id}` : '';
}

// 提交易支付表单
function submitEpayForm({ url, params }) {
  const form = document.createElement('form');
  form.action = url;
  form.method = 'POST';
  const isSafari =
    navigator.userAgent.indexOf('Safari') > -1 &&
    navigator.userAgent.indexOf('Chrome') < 1;
  if (!isSafari) form.target = '_blank';
  Object.keys(params || {}).forEach((key) => {
    const input = document.createElement('input');
    input.type = 'hidden';
    input.name = key;
    input.value = params[key];
    form.appendChild(input);
  });
  document.body.appendChild(form);
  form.submit();
  document.body.removeChild(form);
}

// 根据展示币种选择对应的 Stripe Price ID
// CNY -> stripe_price_cny_id（人民币专用 Stripe Price）
// 其他币种 -> stripe_price_id（美元 Stripe Price）
function getStripePriceIdForDisplayCurrency(plan, displayCurrency) {
  if (!plan) return ''; // 套餐为空时返回空字符串
  const normalized = normalizeDisplayCurrency(displayCurrency); // 标准化币种配置
  if (normalized.currency === 'CNY') {
    // 如果是人民币
    return plan.stripe_price_cny_id || ''; // 返回人民币 Stripe Price ID
  }
  return plan.stripe_price_id || ''; // 否则返回美元 Stripe Price ID
}

const SubscriptionPlansCard = ({
  t,
  loading = false,
  plans = [],
  payMethods = [], // 可用的支付方式列表（包含 stripe、creem、易支付等）
  displayCurrency, // 从父组件传入的展示币种配置（含 symbol、currency、unitPrice 等）
  enableOnlineTopUp = false,
  enableStripeTopUp = false,
  enableCreemTopUp = false,
  enableWaffoPancakeSubscription = false,
  billingPreference,
  onChangeBillingPreference,
  activeSubscriptions = [],
  allSubscriptions = [],
  pendingSubscriptionOrders = [],
  reloadSubscriptionSelf,
  withCard = true,
}) => {
  const [open, setOpen] = useState(false);
  const [selectedPlan, setSelectedPlan] = useState(null);
  const [paying, setPaying] = useState(false);
  const [selectedEpayMethod, setSelectedEpayMethod] = useState('');
  const [refreshing, setRefreshing] = useState(false);
  const [cryptoDrawerVisible, setCryptoDrawerVisible] = useState(false);
  const [cryptoResumeOrder, setCryptoResumeOrder] = useState(null);

  const epayMethods = useMemo(() => getEpayMethods(payMethods), [payMethods]); // 过滤出易支付方式列表
  // 标准化币种配置，确保 symbol / currency / unitPrice 等字段均有合理默认值
  const normalizedDisplayCurrency = useMemo(
    () => normalizeDisplayCurrency(displayCurrency), // 调用工具函数补全缺失字段
    [displayCurrency], // 当 displayCurrency 变化时重新计算
  );

  useEffect(() => {
    if (!Array.isArray(plans) || plans.length === 0) return;
    const raw = sessionStorage.getItem('resume_subscription_order');
    if (!raw) return;
    try {
      const resumeOrder = JSON.parse(raw);
      const match = plans.find(
        (item) => Number(item?.plan?.id) === Number(resumeOrder?.plan_id),
      );
      if (!match || resumeOrder?.kind !== 'crypto') {
        sessionStorage.removeItem('resume_subscription_order');
        return;
      }
      setSelectedPlan(match);
      setCryptoResumeOrder(resumeOrder);
      setCryptoDrawerVisible(true);
      sessionStorage.removeItem('resume_subscription_order');
    } catch {
      sessionStorage.removeItem('resume_subscription_order');
    }
  }, [plans]);

  // 根据币种配置格式化套餐价格：CNY 时按 unitPrice 换算，其他币种直接展示原价
  const formatPlanPrice = (priceAmount) => {
    const price = Number(priceAmount || 0); // 将价格转为数字，空值默认为 0
    const displayAmount =
      normalizedDisplayCurrency.currency === 'CNY' // 如果展示币种是人民币
        ? price * normalizedDisplayCurrency.unitPrice // 原价 × 汇率 = 人民币金额
        : price; // 非人民币直接使用原价（USD）
    return formatDisplayMoney(displayAmount, normalizedDisplayCurrency.symbol); // 格式化为带符号的字符串
  };

  // 权益行额度是内部单位：先换成美元，再走与标价相同的时区币种
  const formatPlanQuota = (quota) => {
    const perUnit = getQuotaPerUnit();
    const usd =
      Number(quota || 0) /
      (Number.isFinite(perUnit) && perUnit > 0 ? perUnit : 1);
    return formatPlanPrice(usd);
  };

  const openBuy = (p) => {
    setSelectedPlan(p);
    setSelectedEpayMethod(epayMethods?.[0]?.type || '');
    setOpen(true);
  };

  const closeBuy = () => {
    setOpen(false);
    setSelectedPlan(null);
    setCryptoResumeOrder(null);
    setPaying(false);
  };

  const handleRefresh = async () => {
    setRefreshing(true);
    try {
      await reloadSubscriptionSelf?.();
    } finally {
      setRefreshing(false);
    }
  };

  const startSubscriptionRefreshPolling = () => {
    let attempts = 0;
    const maxAttempts = 15;
    const intervalMs = 3000;

    const poll = async () => {
      attempts += 1;
      try {
        await reloadSubscriptionSelf?.();
      } catch (e) {
        // ignore polling errors within the retry window
      }
      if (attempts < maxAttempts) {
        window.setTimeout(poll, intervalMs);
      }
    };

    window.setTimeout(poll, intervalMs);
  };

  const payStripe = async () => {
    // 根据展示币种选择对应的 Stripe Price ID（USD 或 CNY）
    const stripePriceId = getStripePriceIdForDisplayCurrency(
      selectedPlan?.plan, // 当前选中的套餐
      normalizedDisplayCurrency, // 标准化后的币种配置
    );
    if (!stripePriceId) {
      // 如果当前币种没有配置对应的 Stripe Price ID
      showError(t('该套餐未配置 Stripe'));
      return;
    }
    setPaying(true);
    try {
      const res = await API.post('/api/subscription/stripe/pay', {
        plan_id: selectedPlan.plan.id, // 套餐 ID
        display_currency: normalizedDisplayCurrency.currency, // 前端展示币种（USD/CNY），后端据此选择对应的 Stripe Price
      });
      if (isPaymentResponseSuccessful(res)) {
        window.open(res.data.data?.pay_link, '_blank');
        startSubscriptionRefreshPolling();
        showSuccess(t('已打开支付页面'));
        closeBuy();
      } else {
        const errorMsg =
          typeof res.data?.data === 'string'
            ? res.data.data
            : res.data?.message || t('支付失败');
        showError(errorMsg);
      }
    } catch (e) {
      showError(t('支付请求失败'));
    } finally {
      setPaying(false);
    }
  };

  const payCreem = async () => {
    if (!selectedPlan?.plan?.creem_product_id) {
      showError(t('该套餐未配置 Creem'));
      return;
    }
    setPaying(true);
    try {
      const res = await API.post('/api/subscription/creem/pay', {
        plan_id: selectedPlan.plan.id,
      });
      if (isPaymentResponseSuccessful(res)) {
        window.open(res.data.data?.checkout_url, '_blank');
        startSubscriptionRefreshPolling();
        showSuccess(t('已打开支付页面'));
        closeBuy();
      } else {
        const errorMsg =
          typeof res.data?.data === 'string'
            ? res.data.data
            : res.data?.message || t('支付失败');
        showError(errorMsg);
      }
    } catch (e) {
      showError(t('支付请求失败'));
    } finally {
      setPaying(false);
    }
  };

  const payWaffoPancake = async () => {
    if (!selectedPlan?.plan?.waffo_pancake_product_id) {
      showError(t('该套餐未配置 Waffo Pancake'));
      return;
    }
    setPaying(true);
    try {
      const res = await API.post('/api/subscription/waffo-pancake/pay', {
        plan_id: selectedPlan.plan.id,
      });
      if (isPaymentResponseSuccessful(res)) {
        const checkoutURL = res.data.data?.checkout_url;
        if (checkoutURL) {
          window.open(checkoutURL, '_blank');
        }
        startSubscriptionRefreshPolling();
        showSuccess(t('已打开支付页面'));
        closeBuy();
      } else {
        const errorMsg =
          typeof res.data?.data === 'string'
            ? res.data.data
            : res.data?.message || t('支付失败');
        showError(errorMsg);
      }
    } catch (e) {
      showError(t('支付请求失败'));
    } finally {
      setPaying(false);
    }
  };

  const payEpay = async () => {
    if (!selectedEpayMethod) {
      showError(t('请选择支付方式'));
      return;
    }
    setPaying(true);
    try {
      const res = await API.post('/api/subscription/epay/pay', {
        plan_id: selectedPlan.plan.id,
        payment_method: selectedEpayMethod,
      });
      if (isPaymentResponseSuccessful(res)) {
        // 拉卡拉扫码支付：返回二维码数据，跳转到二维码展示页面
        if (isLakalaQRCodePayment(res.data.url, res.data.data)) {
          const tradeNo = saveLakalaQRCodePayment(res.data.data, {
            returnTo: '/console/topup',
            successPath: '/console/topup?pay=success',
          });
          window.open(
            `${LAKALA_QRCODE_ROUTE}?trade_no=${encodeURIComponent(tradeNo)}`,
            '_blank',
          );
          startSubscriptionRefreshPolling();
          showSuccess(t('已发起支付'));
          closeBuy();
          return;
        }
        // 易支付表单跳转
        submitEpayForm({ url: res.data.url, params: res.data.data });
        startSubscriptionRefreshPolling();
        showSuccess(t('已发起支付'));
        closeBuy();
      } else {
        const errorMsg =
          typeof res.data?.data === 'string'
            ? res.data.data
            : res.data?.message || t('支付失败');
        showError(errorMsg);
      }
    } catch (e) {
      showError(t('支付请求失败'));
    } finally {
      setPaying(false);
    }
  };

  const payCrypto = () => {
    setCryptoResumeOrder(null);
    setCryptoDrawerVisible(true);
  };

  const createSubscriptionCryptoOrder = async (networkName) => {
    const planId = selectedPlan?.plan?.id;
    if (!planId) throw new Error('No plan selected');
    const resp = await fetch('/api/subscription/crypto/pay', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'New-Api-User': String(
          JSON.parse(localStorage.getItem('user') || '{}').id || '',
        ),
      },
      credentials: 'include',
      body: JSON.stringify({ plan_id: planId, network: networkName }),
    });
    const data = await resp.json();
    if (!isPaymentResponseSuccessful(data)) {
      throw new Error(data.message || '支付请求失败');
    }
    return data.data;
  };

  const confirmSubscriptionCryptoOrder = async (tradeNo, txHash) => {
    const resp = await fetch('/api/subscription/crypto/confirm', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'New-Api-User': String(
          JSON.parse(localStorage.getItem('user') || '{}').id || '',
        ),
      },
      credentials: 'include',
      body: JSON.stringify({ trade_no: tradeNo, tx_hash: txHash }),
    });
    const data = await resp.json();
    if (!isPaymentResponseSuccessful(data)) {
      throw new Error(data.message || '支付请求失败');
    }
    return data.data;
  };

  const handleCryptoPaySuccess = () => {
    setCryptoDrawerVisible(false);
    setCryptoResumeOrder(null);
    closeBuy();
    startSubscriptionRefreshPolling();
  };

  // 当前订阅信息 - 支持多个订阅
  const hasActiveSubscription = activeSubscriptions.length > 0;
  const hasAnySubscription = allSubscriptions.length > 0;
  const disableSubscriptionPreference = !hasActiveSubscription;
  const isSubscriptionPreference =
    billingPreference === 'subscription_first' ||
    billingPreference === 'subscription_only';
  const subscriptionPreferenceLabel =
    billingPreference === 'subscription_only' ? t('仅用订阅') : t('优先订阅');

  const planPurchaseCountMap = useMemo(() => {
    const map = new Map();
    (allSubscriptions || []).forEach((sub) => {
      const planId = sub?.subscription?.plan_id;
      if (!planId) return;
      map.set(planId, (map.get(planId) || 0) + 1);
    });
    (pendingSubscriptionOrders || []).forEach((order) => {
      const planId = order?.plan_id;
      if (!planId) return;
      map.set(planId, (map.get(planId) || 0) + 1);
    });
    return map;
  }, [allSubscriptions, pendingSubscriptionOrders]);

  // A non-empty purchase_limit_group makes both limits span every plan in
  // that provider scope. Mirror the backend's "strictest positive limit"
  // rule so both K3 cards show the same remaining stock and disabled state.
  const purchaseScopeStatsMap = useMemo(() => {
    const map = new Map();
    (plans || []).forEach((item) => {
      const plan = item?.plan;
      const key = getSubscriptionPurchaseScopeKey(plan);
      if (!key) return;
      const current = map.get(key) || {
        maxPurchasePerUser: 0,
        totalPurchaseLimit: 0,
        issuedCount: 0,
        reservedCount: 0,
      };
      const maxPerUser = Number(plan?.max_purchase_per_user || 0);
      const totalLimit = Number(plan?.total_purchase_limit || 0);
      if (
        maxPerUser > 0 &&
        (current.maxPurchasePerUser <= 0 ||
          maxPerUser < current.maxPurchasePerUser)
      ) {
        current.maxPurchasePerUser = maxPerUser;
      }
      if (
        totalLimit > 0 &&
        (current.totalPurchaseLimit <= 0 ||
          totalLimit < current.totalPurchaseLimit)
      ) {
        current.totalPurchaseLimit = totalLimit;
      }
      current.issuedCount += Number(plan?.issued_count || 0);
      current.reservedCount += Number(plan?.reserved_count || 0);
      map.set(key, current);
    });
    return map;
  }, [plans]);

  const planTitleMap = useMemo(() => {
    const map = new Map();
    (plans || []).forEach((p) => {
      const plan = p?.plan;
      if (!plan?.id) return;
      map.set(plan.id, plan.title || '');
    });
    return map;
  }, [plans]);

  const getPlanPurchaseCount = (plan) => {
    const targetKey = getSubscriptionPurchaseScopeKey(plan);
    if (!targetKey || !plan?.purchase_limit_group) {
      return planPurchaseCountMap.get(plan?.id) || 0;
    }
    return (
      (allSubscriptions || []).reduce((count, summary) => {
        const purchasedPlan = summary?.plan;
        const planId = summary?.subscription?.plan_id;
        const scopePlan =
          purchasedPlan ||
          plans.find((item) => item?.plan?.id === planId)?.plan;
        return getSubscriptionPurchaseScopeKey(scopePlan) === targetKey
          ? count + 1
          : count;
      }, 0) +
      (pendingSubscriptionOrders || []).reduce((count, order) => {
        const pendingPlan = plans.find(
          (item) => Number(item?.plan?.id) === Number(order?.plan_id),
        )?.plan;
        return getSubscriptionPurchaseScopeKey(pendingPlan) === targetKey
          ? count + 1
          : count;
      }, 0)
    );
  };

  const getPlanPurchaseScopeStats = (plan) =>
    purchaseScopeStatsMap.get(getSubscriptionPurchaseScopeKey(plan)) || {
      maxPurchasePerUser: Number(plan?.max_purchase_per_user || 0),
      totalPurchaseLimit: Number(plan?.total_purchase_limit || 0),
      issuedCount: Number(plan?.issued_count || 0),
      reservedCount: Number(plan?.reserved_count || 0),
    };

  const formatPlanModelLimits = (plan) => {
    const models = String(plan?.model_limits || '')
      .split(',')
      .map((item) => item.trim())
      .filter(Boolean);
    if (models.length === 0) {
      return { label: t('全部模型'), tooltip: '' };
    }
    return {
      label:
        models.length <= 3
          ? models.join(', ')
          : `${models.slice(0, 3).join(', ')} +${models.length - 3}`,
      tooltip: models.join(', '),
    };
  };

  const getPlanModelGroup = (plan) => {
    const group = String(
      plan?.model_group || plan?.model_group_snapshot || '',
    ).trim();
    // Older or malformed plan data may contain the field label as its value.
    if (!group || group === '分组' || group === 'Group') return '';
    return group;
  };

  // 计算单个订阅的剩余天数
  const getRemainingDays = (sub) => {
    if (!sub?.subscription?.end_time) return 0;
    const now = Date.now() / 1000;
    const remaining = sub.subscription.end_time - now;
    return Math.max(0, Math.ceil(remaining / 86400));
  };

  // 计算单个订阅的使用进度
  const getUsagePercent = (sub) => {
    const total = getSubscriptionWeeklyAmount(sub);
    const used = getSubscriptionWeeklyUsed(sub);
    if (total <= 0) return 0;
    const percent = (used / total) * 100;
    if (percent > 0 && percent < 1) {
      return percent.toFixed(2);
    }
    return Math.round(percent);
  };

  const cardContent = (
    <>
      {/* 卡片头部 */}
      {loading ? (
        <div className='space-y-4'>
          {/* 我的订阅骨架屏 */}
          <Card className='!rounded-xl w-full' bodyStyle={{ padding: '12px' }}>
            <div className='flex items-center justify-between mb-3'>
              <Skeleton.Title active style={{ width: 100, height: 20 }} />
              <Skeleton.Button active style={{ width: 24, height: 24 }} />
            </div>
            <div className='space-y-2'>
              <Skeleton.Paragraph active rows={2} />
            </div>
          </Card>
          {/* 套餐列表骨架屏 */}
          <div className='grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-2 xl:grid-cols-3 gap-5 w-full px-1'>
            {[1, 2, 3].map((i) => (
              <Card
                key={i}
                className='!rounded-xl w-full h-full'
                bodyStyle={{ padding: 16 }}
              >
                <Skeleton.Title
                  active
                  style={{ width: '60%', height: 24, marginBottom: 8 }}
                />
                <Skeleton.Paragraph
                  active
                  rows={1}
                  style={{ marginBottom: 12 }}
                />
                <div className='text-center py-4'>
                  <Skeleton.Title
                    active
                    style={{ width: '40%', height: 32, margin: '0 auto' }}
                  />
                </div>
                <Skeleton.Paragraph active rows={3} style={{ marginTop: 12 }} />
                <Skeleton.Button
                  active
                  block
                  style={{ marginTop: 16, height: 32 }}
                />
              </Card>
            ))}
          </div>
        </div>
      ) : (
        <Space vertical style={{ width: '100%' }} spacing={8}>
          {/* 当前订阅状态 */}
          <Card className='!rounded-xl w-full' bodyStyle={{ padding: '12px' }}>
            <div className='flex items-center justify-between mb-2 gap-3'>
              <div className='flex items-center gap-2 flex-1 min-w-0'>
                <Text strong>{t('我的订阅')}</Text>
                {hasActiveSubscription ? (
                  <Tag
                    color='white'
                    size='small'
                    shape='circle'
                    prefixIcon={<Badge dot type='success' />}
                  >
                    {activeSubscriptions.length} {t('个生效中')}
                  </Tag>
                ) : (
                  <Tag color='white' size='small' shape='circle'>
                    {t('无生效')}
                  </Tag>
                )}
                {allSubscriptions.length > activeSubscriptions.length && (
                  <Tag color='white' size='small' shape='circle'>
                    {allSubscriptions.length - activeSubscriptions.length}{' '}
                    {t('个已过期')}
                  </Tag>
                )}
                {pendingSubscriptionOrders.length > 0 && (
                  <Tag color='orange' size='small' shape='circle'>
                    {pendingSubscriptionOrders.length} {t('待支付')}
                  </Tag>
                )}
              </div>
              <div className='flex items-center gap-2'>
                <Select
                  value={billingPreference}
                  onChange={onChangeBillingPreference}
                  size='small'
                  optionList={[
                    {
                      value: 'subscription_first',
                      label: disableSubscriptionPreference
                        ? `${t('优先订阅')} (${t('无生效')})`
                        : t('优先订阅'),
                      disabled: disableSubscriptionPreference,
                    },
                    { value: 'wallet_first', label: t('优先钱包') },
                    {
                      value: 'subscription_only',
                      label: disableSubscriptionPreference
                        ? `${t('仅用订阅')} (${t('无生效')})`
                        : t('仅用订阅'),
                      disabled: disableSubscriptionPreference,
                    },
                    { value: 'wallet_only', label: t('仅用钱包') },
                  ]}
                />
                <Button
                  size='small'
                  theme='light'
                  type='tertiary'
                  icon={
                    <RefreshCw
                      size={12}
                      className={refreshing ? 'animate-spin' : ''}
                    />
                  }
                  onClick={handleRefresh}
                  loading={refreshing}
                />
              </div>
            </div>
            {disableSubscriptionPreference &&
              isSubscriptionPreference &&
              billingPreference === 'subscription_first' && (
                <Text type='tertiary' size='small'>
                  {t('已保存偏好为')}
                  {subscriptionPreferenceLabel}
                  {t('，当前无生效订阅，将自动使用钱包')}
                </Text>
              )}

            {hasAnySubscription ? (
              <>
                <Divider margin={8} />
                <div className='max-h-64 overflow-y-auto pr-1 semi-table-body'>
                  {allSubscriptions.map((sub, subIndex) => {
                    const isLast = subIndex === allSubscriptions.length - 1;
                    const subscription = sub.subscription;
                    const quotaWindowMode = getSubscriptionQuotaWindowMode(sub);
                    const quotaWindows = getSubscriptionQuotaWindows(sub);
                    const weeklyAmount = getSubscriptionWeeklyAmount(sub);
                    const weeklyUsed = getSubscriptionWeeklyUsed(sub);
                    const weeklyRemaining = getSubscriptionWeeklyRemaining(sub);
                    const weeklyResetAt = getSubscriptionWeeklyResetAt(sub);
                    const fiveHourAmount = getSubscriptionFiveHourAmount(sub);
                    const fiveHourUsed = getSubscriptionFiveHourUsed(sub);
                    const fiveHourRemaining =
                      getSubscriptionFiveHourRemaining(sub);
                    const fiveHourResetAt = getSubscriptionFiveHourResetAt(sub);
                    const totalAmount =
                      quotaWindowMode === 'dual'
                        ? weeklyAmount
                        : Number(subscription?.amount_total || 0);
                    const usedAmount =
                      quotaWindowMode === 'dual'
                        ? weeklyUsed
                        : Number(subscription?.amount_used || 0);
                    const remainAmount =
                      quotaWindowMode === 'dual'
                        ? weeklyRemaining
                        : totalAmount > 0
                          ? Math.max(0, totalAmount - usedAmount)
                          : 0;
                    // The summary includes an issuance-time plan snapshot,
                    // including the title. Prefer it so a deleted/renamed
                    // catalog plan remains identifiable to the subscriber;
                    // fall back to the current catalog for older responses.
                    const planTitle =
                      sub?.plan?.title ||
                      planTitleMap.get(subscription?.plan_id) ||
                      '';
                    const remainDays = getRemainingDays(sub);
                    const usagePercent = getUsagePercent(sub);
                    const now = Date.now() / 1000;
                    const isExpired = (subscription?.end_time || 0) < now;
                    const isCancelled = subscription?.status === 'cancelled';
                    const isActive =
                      subscription?.status === 'active' && !isExpired;
                    const modelLimit = formatPlanModelLimits(sub?.plan);
                    const subscriptionModelGroup = getPlanModelGroup(
                      sub?.plan || sub,
                    );
                    const formatResetAt = (timestamp) =>
                      timestamp > 0
                        ? new Date(timestamp * 1000).toLocaleString()
                        : '';

                    return (
                      <div key={subscription?.id || subIndex}>
                        {/* 订阅概要 */}
                        <div className='flex items-center justify-between text-xs mb-2'>
                          <div className='flex items-center gap-2'>
                            <span className='font-medium'>
                              {planTitle
                                ? `${planTitle} · ${t('订阅')} #${subscription?.id}`
                                : `${t('订阅')} #${subscription?.id}`}
                            </span>
                            {isActive ? (
                              <Tag
                                color='white'
                                size='small'
                                shape='circle'
                                prefixIcon={<Badge dot type='success' />}
                              >
                                {t('生效')}
                              </Tag>
                            ) : isCancelled ? (
                              <Tag color='white' size='small' shape='circle'>
                                {t('已作废')}
                              </Tag>
                            ) : (
                              <Tag color='white' size='small' shape='circle'>
                                {t('已过期')}
                              </Tag>
                            )}
                          </div>
                          {isActive && (
                            <span className='text-gray-500'>
                              {t('剩余')} {remainDays} {t('天')}
                            </span>
                          )}
                        </div>
                        <div className='text-xs text-gray-500 mb-2'>
                          {isActive
                            ? t('至')
                            : isCancelled
                              ? t('作废于')
                              : t('过期于')}{' '}
                          {new Date(
                            (subscription?.end_time || 0) * 1000,
                          ).toLocaleString()}
                        </div>
                        {isActive && quotaWindows.length > 0 ? (
                          <>
                            {quotaWindows.map((window, windowIndex) => {
                              const windowLabel = formatSubscriptionWindowType(
                                window.type,
                                t,
                              );
                              // Progress 只接受 number；超额时由组件内部将条形裁到 100%，
                              // 文字仍展示真实百分比，便于看出是否已用超。
                              const usedPercent =
                                window.limit > 0
                                  ? (window.used / window.limit) * 100
                                  : 0;
                              const usedPercentText = usedPercent.toFixed(2);
                              return (
                                <div
                                  className='text-xs text-gray-500 mb-2 flex items-center'
                                  key={`${window.type}-${windowIndex}`}
                                >
                                  <div
                                    style={{
                                      width: '80px',
                                      textAlign: 'justify',
                                    }}
                                  >
                                    {windowLabel}:{' '}
                                  </div>

                                  {window.limit > 0 && (
                                    <>
                                      <div
                                        style={{
                                          width: '100px',
                                          marginRight: '5px',
                                        }}
                                      >
                                        <Progress
                                          percent={usedPercent}
                                          orbitStroke='#dfdfdf'
                                          aria-label={`${windowLabel} ${t('已使用')} ${usedPercentText}%`}
                                        />
                                      </div>
                                      <div style={{ marginRight: '20px' }}>
                                        <span
                                          style={{
                                            color: '#222',
                                            fontSize: '18px',
                                            fontWeight: 'bold',
                                          }}
                                        >
                                          {usedPercentText}
                                        </span>
                                        <span
                                          style={{
                                            color: '#333',
                                            fontSize: '12px',
                                          }}
                                        >
                                          %
                                        </span>
                                        <span
                                          style={{
                                            color: '#999',
                                            fontSize: '12px',
                                            marginLeft: '2px',
                                          }}
                                        >
                                          {t('已使用')}
                                        </span>
                                      </div>
                                    </>
                                  )}

                                  {window.limit > 0 ? (
                                    <>
                                      {renderQuota(window.used)}/
                                      {renderQuota(window.limit)} · {t('剩余')}{' '}
                                      {renderQuota(window.remaining)}
                                    </>
                                  ) : (
                                    <>
                                      {t('不限')} · {t('已用')}{' '}
                                      {renderQuota(window.used)}
                                    </>
                                  )}
                                  {window.window_seconds > 0 &&
                                    (window.type === 'custom' ||
                                      Number(window.duration || 1) > 1) && (
                                      <>
                                        {' '}
                                        ·{' '}
                                        {formatSubscriptionWindowSeconds(
                                          window.window_seconds,
                                          t,
                                        )}
                                      </>
                                    )}
                                  {window.reset_at > 0 && (
                                    <>
                                      {' '}
                                      · {t('重置')}{' '}
                                      {formatResetAt(window.reset_at)}
                                    </>
                                  )}
                                </div>
                              );
                            })}
                          </>
                        ) : (
                          <>
                            {isActive && weeklyResetAt > 0 && (
                              <div className='text-xs text-gray-500 mb-2'>
                                {t('下一次重置')}:{' '}
                                {formatResetAt(weeklyResetAt)}
                              </div>
                            )}
                            <div className='text-xs text-gray-500 mb-2'>
                              {t('总额度')}:{' '}
                              {totalAmount > 0 ? (
                                <Tooltip
                                  content={`${t('原生额度')}：${usedAmount}/${totalAmount} · ${t('剩余')} ${remainAmount}`}
                                >
                                  <span className='inline-flex flex-col gap-0.5 align-top'>
                                    <span>
                                      {renderQuota(usedAmount)}/
                                      {renderQuota(totalAmount)} · {t('剩余')}{' '}
                                      {renderQuota(remainAmount)}
                                    </span>
                                    {usedAmount > 0 && (
                                      <span className='text-[11px] text-gray-400'>
                                        {t('原生额度')}:{' '}
                                        {renderNumber(usedAmount)} /{' '}
                                        {renderNumber(totalAmount)}
                                      </span>
                                    )}
                                  </span>
                                </Tooltip>
                              ) : (
                                t('不限')
                              )}
                              {totalAmount > 0 && (
                                <span className='ml-2'>
                                  {t('已用')} {usagePercent}%
                                </span>
                              )}
                            </div>
                          </>
                        )}
                        <div className='text-xs text-gray-500 mb-2'>
                          {t('适用模型')}:{' '}
                          {modelLimit.tooltip ? (
                            <Tooltip content={modelLimit.tooltip}>
                              <span>{modelLimit.label}</span>
                            </Tooltip>
                          ) : (
                            <span>{modelLimit.label}</span>
                          )}
                          <div className='mt-1 text-xs text-amber-700'>
                            {subscriptionModelGroup
                              ? t('Limited to the {{group}} group', {
                                  group: subscriptionModelGroup,
                                })
                              : t('Available for all groups')}
                          </div>
                        </div>
                        {!isLast && <Divider margin={12} />}
                      </div>
                    );
                  })}
                </div>
              </>
            ) : (
              <div className='text-xs text-gray-500'>
                {t('购买套餐后即可享受模型权益')}
              </div>
            )}
          </Card>

          {/* 可购买套餐 - 标准定价卡片 */}
          {plans.length > 0 ? (
            <div className='grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-2 xl:grid-cols-3 gap-5 w-full px-1'>
              {plans.map((p, index) => {
                const plan = p?.plan;
                const quotaWindowMode = getSubscriptionQuotaWindowMode(plan);
                const quotaWindows = getSubscriptionQuotaWindows(plan);
                const weeklyAmount = getSubscriptionWeeklyAmount(plan);
                const totalAmount = [
                  'weekly',
                  'daily',
                  'monthly',
                  'yearly',
                  'custom',
                  'dual',
                ].includes(quotaWindowMode)
                  ? weeklyAmount
                  : Number(plan?.total_amount || 0);
                // 使用统一的 formatPlanPrice 格式化价格，替代旧的 getCurrencyConfig + 手动换算
                // formatPlanPrice 内部会根据币种自动进行汇率换算（CNY 时 ×unitPrice）
                const displayPrice = formatPlanPrice(plan?.price_amount || 0);
                const isPopular = index === 0 && plans.length > 1;
                const purchaseScopeStats = getPlanPurchaseScopeStats(plan);
                const limit = purchaseScopeStats.maxPurchasePerUser;
                const limitLabel = limit > 0 ? `${t('限购')} ${limit}` : null;
                const globalLimit = purchaseScopeStats.totalPurchaseLimit;
                const globalAllocated =
                  purchaseScopeStats.issuedCount +
                  purchaseScopeStats.reservedCount;
                const globalRemaining = Math.max(
                  0,
                  globalLimit - globalAllocated,
                );
                const globalLimitLabel =
                  globalLimit > 0
                    ? null // ? `${t('剩余')} ${globalRemaining} ${t('份')}`
                    : null;
                const totalLabel =
                  totalAmount > 0
                    ? `${t('总额度')}: ${formatPlanQuota(totalAmount)}`
                    : `${t('总额度')}: ${t('不限')}`;
                const upgradeLabel = plan?.upgrade_group
                  ? `${t('升级分组')}: ${plan.upgrade_group}`
                  : null;
                const resetLabel =
                  quotaWindowMode === 'legacy' &&
                  formatSubscriptionResetPeriod(plan, t) !== t('不重置')
                    ? `${t('额度重置')}: ${formatSubscriptionResetPeriod(plan, t)}`
                    : null;
                const quotaWindowBenefits =
                  quotaWindowMode !== 'legacy' && quotaWindows.length > 0
                    ? quotaWindows.map((window, windowIndex) => ({
                        key: `${window.type}-${windowIndex}`,
                        label:
                          window.limit > 0
                            ? `${formatSubscriptionWindowType(window.type, t)}: ${formatPlanQuota(window.limit)}`
                            : `${formatSubscriptionWindowType(window.type, t)}: ${t('不限')}`,
                        tooltip:
                          window.window_seconds > 0
                            ? formatSubscriptionWindowSeconds(
                                window.window_seconds,
                                t,
                              )
                            : '',
                      }))
                    : [];
                const planBenefits = [
                  {
                    label: `${t('有效期')}: ${formatSubscriptionDuration(plan, t)}`,
                  },
                  resetLabel ? { label: resetLabel } : null,
                  ...quotaWindowBenefits,
                  quotaWindowMode === 'legacy' &&
                    (totalAmount > 0
                      ? {
                          label: totalLabel,
                          tooltip: `${t('原生额度')}：${totalAmount}`,
                        }
                      : { label: totalLabel }),
                  limitLabel ? { label: limitLabel } : null,
                  globalLimitLabel ? { label: globalLimitLabel } : null,
                  upgradeLabel ? { label: upgradeLabel } : null,
                ].filter(Boolean);

                return (
                  <Card
                    key={plan?.id}
                    className={`!rounded-xl transition-all hover:shadow-lg w-full h-full ${
                      isPopular ? 'ring-2 ring-purple-500' : ''
                    }`}
                    bodyStyle={{ padding: 0 }}
                  >
                    <div className='p-4 h-full flex flex-col'>
                      {/* 推荐标签 */}
                      {isPopular && (
                        <div className='mb-2'>
                          <Tag color='purple' shape='circle' size='small'>
                            <Sparkles size={10} className='mr-1' />
                            {t('推荐')}
                          </Tag>
                        </div>
                      )}
                      {/* 套餐名称 */}
                      <div className='mb-3'>
                        <Typography.Title
                          heading={5}
                          ellipsis={{ rows: 1, showTooltip: true }}
                          style={{ margin: 0 }}
                        >
                          {plan?.title || t('订阅套餐')}
                        </Typography.Title>
                        {plan?.subtitle && (
                          <Text
                            type='tertiary'
                            size='small'
                            ellipsis={{ rows: 1, showTooltip: true }}
                            style={{ display: 'block' }}
                          >
                            {plan.subtitle}
                          </Text>
                        )}
                        <div className='mt-1 text-xs font-medium text-amber-700'>
                          {getPlanModelGroup(plan)
                            ? t('Limited to the {{group}} group', {
                                group: getPlanModelGroup(plan),
                              })
                            : t('Available for all groups')}
                        </div>
                      </div>

                      {/* 价格区域：displayPrice 已包含币种符号，无需再单独渲染 symbol */}
                      <div className='py-2'>
                        <div className='flex items-baseline justify-start'>
                          {/* displayPrice 由 formatPlanPrice 生成，已包含币种符号（如 $、¥） */}
                          <span className='text-3xl font-bold text-purple-600'>
                            {displayPrice}
                          </span>
                        </div>
                      </div>

                      {/* 套餐权益描述 */}
                      <div className='flex flex-col items-start gap-1 pb-2'>
                        {planBenefits.map((item) => {
                          const content = (
                            <div className='flex items-center gap-2 text-xs text-gray-500'>
                              <Badge dot type='tertiary' />
                              <span>{item.label}</span>
                            </div>
                          );
                          if (!item.tooltip) {
                            return (
                              <div
                                key={item.label}
                                className='w-full flex justify-start'
                              >
                                {content}
                              </div>
                            );
                          }
                          return (
                            // <Tooltip key={item.label} content={item.tooltip}>
                            //   <div className='w-full flex justify-start'>
                            //     {content}
                            //   </div>
                            // </Tooltip>
                            <div className='w-full flex justify-start'>
                              {content}
                            </div>
                          );
                        })}
                      </div>

                      <div className='mt-auto'>
                        <Divider margin={12} />

                        {/* 购买按钮 */}
                        {(() => {
                          const count = getPlanPurchaseCount(plan);
                          const reached = limit > 0 && count >= limit;
                          const notPurchasable =
                            Number(plan?.allow_purchase ?? 1) !== 1;
                          const soldOut =
                            globalLimit > 0 && globalRemaining <= 0;
                          const disabled = soldOut || reached || notPurchasable;
                          const tip = soldOut
                            ? t('该套餐已发放完毕')
                            : notPurchasable
                              ? t('该套餐暂不允许订阅')
                              : reached
                                ? t('已达到购买上限') + ` (${count}/${limit})`
                                : '';
                          const buttonEl = (
                            <Button
                              theme='outline'
                              type='primary'
                              block
                              disabled={disabled}
                              onClick={() => {
                                if (!disabled) openBuy(p);
                              }}
                            >
                              {soldOut
                                ? t('已发放完毕')
                                : notPurchasable
                                  ? t('暂不可订阅')
                                  : reached
                                    ? t('已达上限')
                                    : t('立即订阅')}
                            </Button>
                          );
                          return disabled ? (
                            <Tooltip content={tip} position='top'>
                              {buttonEl}
                            </Tooltip>
                          ) : (
                            buttonEl
                          );
                        })()}
                      </div>
                    </div>
                  </Card>
                );
              })}
            </div>
          ) : (
            <div className='text-center text-gray-400 text-sm py-4'>
              {t('暂无可购买套餐')}
            </div>
          )}
        </Space>
      )}
    </>
  );

  return (
    <>
      {withCard ? (
        <Card className='!rounded-2xl shadow-sm border-0'>{cardContent}</Card>
      ) : (
        <div className='space-y-3'>{cardContent}</div>
      )}

      {/* 购买确认弹窗 */}
      <SubscriptionPurchaseModal
        t={t}
        visible={open}
        onCancel={closeBuy}
        selectedPlan={selectedPlan}
        paying={paying}
        selectedEpayMethod={selectedEpayMethod}
        setSelectedEpayMethod={setSelectedEpayMethod}
        epayMethods={epayMethods}
        displayCurrency={normalizedDisplayCurrency} // 传入标准化后的币种配置给购买弹窗使用（含 symbol、currency、unitPrice）
        enableOnlineTopUp={enableOnlineTopUp}
        enableStripeTopUp={enableStripeTopUp}
        enableCreemTopUp={enableCreemTopUp}
        enableWaffoPancakeSubscription={enableWaffoPancakeSubscription}
        purchaseLimitInfo={
          selectedPlan?.plan?.id
            ? {
                limit: getPlanPurchaseScopeStats(selectedPlan.plan)
                  .maxPurchasePerUser,
                count: getPlanPurchaseCount(selectedPlan.plan),
              }
            : null
        }
        onPayStripe={payStripe}
        onPayCreem={payCreem}
        onPayWaffoPancake={payWaffoPancake}
        onPayEpay={payEpay}
        onPayCrypto={payCrypto}
      />

      <CryptoPaymentDrawer
        visible={cryptoDrawerVisible}
        onClose={() => {
          setCryptoDrawerVisible(false);
          setCryptoResumeOrder(null);
        }}
        amount={(() => {
          const price = Number(selectedPlan?.plan?.price_amount || 0);
          return normalizedDisplayCurrency.currency === 'CNY'
            ? price * normalizedDisplayCurrency.unitPrice
            : price;
        })()}
        currency={normalizedDisplayCurrency.currency || 'USD'}
        t={t}
        onSuccess={handleCryptoPaySuccess}
        initialOrder={cryptoResumeOrder}
        createOrder={createSubscriptionCryptoOrder}
        confirmOrder={confirmSubscriptionCryptoOrder}
      />
    </>
  );
};

export default SubscriptionPlansCard;
