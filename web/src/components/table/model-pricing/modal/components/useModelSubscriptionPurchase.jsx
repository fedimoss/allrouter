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

import React, {
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import {
  API,
  AUTH_USER_ID_CONFIG_KEY,
  expireStoredSessionIfCurrent,
  getStoredUserId,
  normalizeUserId,
  resolveUnauthorizedActionForError,
  showError,
  showSuccess,
} from '../../../../../helpers';
import { normalizeDisplayCurrency } from '../../../../../helpers/currency';
import {
  isLakalaQRCodePayment,
  LAKALA_QRCODE_ROUTE,
  saveLakalaQRCodePayment,
} from '../../../../../helpers/lakalaPayment';
import { UserContext } from '../../../../../context/User';
import SubscriptionPurchaseModal from '../../../../topup/modals/SubscriptionPurchaseModal';
import CryptoPaymentDrawer from '../../../../topup/CryptoPaymentDrawer';

// 过滤出和充值页购买弹窗一致的「易支付」方式列表。
function getEpayMethods(payMethods = []) {
  return (payMethods || []).filter(
    (method) =>
      method?.type && method.type !== 'stripe' && method.type !== 'creem',
  );
}

// 兼容 Axios 响应和原生 fetch 解析后的 JSON，两者使用的成功字段不同。
function isPaymentResponseSuccessful(response) {
  return (
    response?.data?.success === true ||
    response?.data?.message === 'success' ||
    response?.success === true ||
    response?.message === 'success'
  );
}

// 有购买限购组时，同站点同组套餐共享一个统计范围；否则按单个套餐统计。
function getSubscriptionPurchaseScopeKey(plan) {
  const group = String(plan?.purchase_limit_group || '')
    .trim()
    .toLowerCase();
  if (group) {
    return `group:${Number(plan?.provider_id || 0)}:${group}`;
  }
  return plan?.id ? `plan:${plan.id}` : '';
}

// 普通易支付需要用表单 POST 到支付网关，这里复制充值页的提交方式。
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

// 展示币种为人民币时使用专用 Stripe Price，其余币种使用美元 Price。
function getStripePriceIdForDisplayCurrency(plan, displayCurrency) {
  if (!plan) return '';
  const normalized = normalizeDisplayCurrency(displayCurrency);
  if (normalized.currency === 'CNY') {
    return plan.stripe_price_cny_id || '';
  }
  return plan.stripe_price_id || '';
}

// 支付方式在后端可能以 JSON 字符串返回，过滤后只保留弹窗需要的名称和类型。
function normalizePayMethods(rawPayMethods) {
  let payMethods = rawPayMethods || [];
  try {
    if (typeof payMethods === 'string') {
      payMethods = JSON.parse(payMethods);
    }
  } catch (error) {
    payMethods = [];
  }
  if (!Array.isArray(payMethods)) return [];
  return payMethods.filter((method) => method?.name && method?.type);
}

// 把充值配置转换成购买弹窗和 Crypto Drawer 使用的字段。
function normalizeTopupPurchaseInfo(data = {}) {
  const payMethods = normalizePayMethods(data.pay_methods);
  return {
    payMethods,
    epayMethods: getEpayMethods(payMethods),
    displayCurrency: {
      currency: data.display_currency || 'USD',
      symbol: data.display_symbol || '$',
      unitPrice: data.display_unit_price || 1,
      cnyRate: data.cny_unit_price || 1,
    },
    enableOnlineTopUp: data.enable_online_topup || false,
    enableStripeTopUp: data.enable_stripe_topup || false,
    enableCreemTopUp: data.enable_creem_topup || false,
    enableWaffoPancakeSubscription:
      data.enable_waffo_pancake_subscription || false,
  };
}

// 按充值页相同的规则统计已购数量、待支付占位和同限购组的全局库存。
function createPurchaseLimitHelpers(
  plans = [],
  allSubscriptions = [],
  pendingOrders = [],
) {
  const planById = new Map();
  (plans || []).forEach((item) => {
    const plan = item?.plan;
    if (plan?.id) planById.set(Number(plan.id), plan);
  });

  const planPurchaseCountMap = new Map();
  (allSubscriptions || []).forEach((summary) => {
    const planId = summary?.subscription?.plan_id;
    if (!planId) return;
    planPurchaseCountMap.set(
      planId,
      (planPurchaseCountMap.get(planId) || 0) + 1,
    );
  });
  (pendingOrders || []).forEach((order) => {
    const planId = order?.plan_id;
    if (!planId) return;
    planPurchaseCountMap.set(
      planId,
      (planPurchaseCountMap.get(planId) || 0) + 1,
    );
  });

  // 同一个 purchase_limit_group 下的套餐共用最严格的每人限购和全局限额。
  const purchaseScopeStatsMap = new Map();
  (plans || []).forEach((item) => {
    const plan = item?.plan;
    const key = getSubscriptionPurchaseScopeKey(plan);
    if (!key) return;
    const current = purchaseScopeStatsMap.get(key) || {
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
    purchaseScopeStatsMap.set(key, current);
  });

  const getPlanPurchaseCount = (plan) => {
    const targetKey = getSubscriptionPurchaseScopeKey(plan);
    if (!targetKey || !plan?.purchase_limit_group) {
      return planPurchaseCountMap.get(plan?.id) || 0;
    }
    // 限购组需要把组内其他套餐的订阅和待支付订单一起算进来。
    const subscriptionCount = (allSubscriptions || []).reduce(
      (count, summary) => {
        const purchasedPlan = summary?.plan;
        const planId = summary?.subscription?.plan_id;
        const scopePlan = purchasedPlan || planById.get(Number(planId)) || null;
        return getSubscriptionPurchaseScopeKey(scopePlan) === targetKey
          ? count + 1
          : count;
      },
      0,
    );
    const pendingCount = (pendingOrders || []).reduce((count, order) => {
      const pendingPlan = planById.get(Number(order?.plan_id)) || null;
      return getSubscriptionPurchaseScopeKey(pendingPlan) === targetKey
        ? count + 1
        : count;
    }, 0);
    return subscriptionCount + pendingCount;
  };

  const getPlanPurchaseScopeStats = (plan) =>
    purchaseScopeStatsMap.get(getSubscriptionPurchaseScopeKey(plan)) || {
      maxPurchasePerUser: Number(plan?.max_purchase_per_user || 0),
      totalPurchaseLimit: Number(plan?.total_purchase_limit || 0),
      issuedCount: Number(plan?.issued_count || 0),
      reservedCount: Number(plan?.reserved_count || 0),
    };

  return { planById, getPlanPurchaseCount, getPlanPurchaseScopeStats };
}

// 生成与充值页一致的购买按钮状态、禁用原因和弹窗限购信息。
function getPurchaseState(plan, helpers, t) {
  if (!plan || !helpers) {
    return {
      disabled: true,
      label: t('暂不可订阅'),
      tip: t('该套餐暂不允许订阅'),
      limit: 0,
      count: 0,
    };
  }
  const scopeStats = helpers.getPlanPurchaseScopeStats(plan);
  const limit = scopeStats.maxPurchasePerUser;
  const count = helpers.getPlanPurchaseCount(plan);
  const reached = limit > 0 && count >= limit;
  const notPurchasable = Number(plan?.allow_purchase ?? 1) !== 1;
  const globalLimit = scopeStats.totalPurchaseLimit;
  const globalAllocated = scopeStats.issuedCount + scopeStats.reservedCount;
  const globalRemaining = Math.max(0, globalLimit - globalAllocated);
  const soldOut = globalLimit > 0 && globalRemaining <= 0;
  const disabled = soldOut || notPurchasable || reached;
  const label = soldOut
    ? t('已发放完毕')
    : notPurchasable
      ? t('暂不可订阅')
      : reached
        ? t('已达上限')
        : t('立即订阅');
  const tip = soldOut
    ? t('该套餐已发放完毕')
    : notPurchasable
      ? t('该套餐暂不允许订阅')
      : reached
        ? t('已达到购买上限') + ` (${count}/${limit})`
        : '';
  return { disabled, label, tip, limit, count };
}

/**
 * 模型详情「月卡价格」的自包含购买流程。
 * 不改造充值页，只复用其展示弹窗和 Drawer；用户、套餐、支付方式均按当前站点加载。
 */
export function useModelSubscriptionPurchase(t, enabled = true) {
  const navigate = useNavigate();
  const location = useLocation();
  const [userState, userDispatch] = useContext(UserContext);
  const currentUser = userState?.user || null;
  const userId = normalizeUserId(currentUser?.id);

  const [purchaseData, setPurchaseData] = useState(null);
  const [open, setOpen] = useState(false);
  const [selectedPlan, setSelectedPlan] = useState(null);
  const [paying, setPaying] = useState(false);
  const [selectedEpayMethod, setSelectedEpayMethod] = useState('');
  const [openingId, setOpeningId] = useState(null);
  const [cryptoDrawerVisible, setCryptoDrawerVisible] = useState(false);

  const mountedRef = useRef(true);
  const userIdRef = useRef(userId);
  const inFlightRef = useRef(null);
  const pollTimerRef = useRef(null);
  const pollGenerationRef = useRef(0);

  // 处理 401 分类，并在确认是当前用户失效时清理本地登录态/同步 Context。
  const clearExpiredAuthIfCurrent = useCallback(
    (error) => {
      const currentUserId = getStoredUserId();
      const action = resolveUnauthorizedActionForError(error, currentUserId);
      if (action === 'expire') {
        expireStoredSessionIfCurrent(error, currentUserId);
        userDispatch({ type: 'logout' });
      } else if (action === 'no-current-user') {
        userDispatch({ type: 'logout' });
      }
      return action;
    },
    [userDispatch],
  );

  // 原生 fetch 不走 axios 拦截器，401 时复用同一套会话失效判定。
  const handleRawUnauthorized = (requestUserId) => {
    const action = clearExpiredAuthIfCurrent({
      response: { status: 401 },
      config: { [AUTH_USER_ID_CONFIG_KEY]: requestUserId },
    });
    if (action === 'expire' || action === 'no-current-user') {
      navigate('/login', { state: { from: location }, replace: true });
    }
    return action;
  };

  // 只有当前登录用户加载出来的数据才有效，防止切换账号时短暂使用旧数据。
  const activeData =
    purchaseData && purchaseData.userId === userId ? purchaseData : null;

  const purchaseLimitHelpers = useMemo(
    () =>
      activeData
        ? createPurchaseLimitHelpers(
            activeData.plans,
            activeData.allSubscriptions,
            activeData.pendingOrders,
          )
        : null,
    [activeData],
  );

  const normalizedDisplayCurrency = useMemo(
    () => normalizeDisplayCurrency(activeData?.displayCurrency || {}),
    [activeData?.displayCurrency],
  );

  const stopSubscriptionRefreshPolling = useCallback(() => {
    // 递增序号还能阻止已经发出、尚未返回的旧轮询继续安排下一次定时器。
    pollGenerationRef.current += 1;
    if (pollTimerRef.current) {
      window.clearTimeout(pollTimerRef.current);
      pollTimerRef.current = null;
    }
  }, []);

  // 组件卸载后不再更新状态，同时清掉尚未触发的订阅轮询。
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      stopSubscriptionRefreshPolling();
    };
  }, [stopSubscriptionRefreshPolling]);

  // 已登录才懒加载购买所需数据；三个接口全部成功后才允许判断按钮状态。
  const loadPurchaseData = useCallback(async () => {
    const requestUserId = getStoredUserId();
    if (requestUserId == null) return null;

    const existing = inFlightRef.current;
    if (existing && existing.userId === requestUserId) {
      return existing.promise;
    }

    let promise;
    promise = (async () => {
      try {
        const [topupRes, plansRes, selfRes] = await Promise.all([
          API.get('/api/user/topup/info', { skipErrorHandler: true }),
          API.get('/api/subscription/plans', { skipErrorHandler: true }),
          API.get('/api/subscription/self', { skipErrorHandler: true }),
        ]);
        if (
          !topupRes?.data?.success ||
          !plansRes?.data?.success ||
          !selfRes?.data?.success
        ) {
          throw new Error('Failed to load subscription purchase data');
        }

        const topupInfo = normalizeTopupPurchaseInfo(topupRes.data.data || {});
        const plans = Array.isArray(plansRes.data.data)
          ? plansRes.data.data
          : [];
        const self = selfRes.data.data || {};
        const nextData = {
          userId: requestUserId,
          ...topupInfo,
          plans,
          allSubscriptions: Array.isArray(self.all_subscriptions)
            ? self.all_subscriptions
            : [],
          pendingOrders: Array.isArray(self.pending_orders)
            ? self.pending_orders
            : [],
        };

        if (
          mountedRef.current &&
          userIdRef.current === requestUserId &&
          getStoredUserId() === requestUserId
        ) {
          setPurchaseData(nextData);
        }
        return nextData;
      } finally {
        if (inFlightRef.current?.promise === promise) {
          inFlightRef.current = null;
        }
      }
    })();

    inFlightRef.current = { userId: requestUserId, promise };
    return promise;
  }, []);

  // 刷新订阅列表后同步更新限购数据；只轮询已有数据，不主动重拉套餐目录。
  const reloadSubscriptionSelf = useCallback(async () => {
    try {
      const res = await API.get('/api/subscription/self', {
        skipErrorHandler: true,
      });
      if (!res?.data?.success) return;
      const self = res.data.data || {};
      if (!mountedRef.current) return;
      setPurchaseData((previous) => {
        if (!previous || previous.userId !== userIdRef.current) {
          return previous;
        }
        return {
          ...previous,
          allSubscriptions: Array.isArray(self.all_subscriptions)
            ? self.all_subscriptions
            : previous.allSubscriptions,
          pendingOrders: Array.isArray(self.pending_orders)
            ? self.pending_orders
            : previous.pendingOrders,
        };
      });
    } catch (error) {
      // 轮询期间的单次失败直接忽略，和充值页保持一致。
    }
  }, []);

  // 支付发起后最多刷新 15 次、间隔 3 秒；再次发起前会取消上一轮定时器。
  const startSubscriptionRefreshPolling = useCallback(() => {
    stopSubscriptionRefreshPolling();
    const generation = pollGenerationRef.current;
    let attempts = 0;
    const maxAttempts = 15;
    const intervalMs = 3000;

    const poll = async () => {
      if (!mountedRef.current || pollGenerationRef.current !== generation) {
        return;
      }
      attempts += 1;
      await reloadSubscriptionSelf();
      if (!mountedRef.current || pollGenerationRef.current !== generation) {
        return;
      }
      if (attempts < maxAttempts) {
        pollTimerRef.current = window.setTimeout(poll, intervalMs);
      } else {
        pollTimerRef.current = null;
      }
    };

    pollTimerRef.current = window.setTimeout(poll, intervalMs);
  }, [reloadSubscriptionSelf, stopSubscriptionRefreshPolling]);

  // 登录态或表格可用性变化时清理旧数据；登录后静默预加载，失败不打断详情浏览。
  useEffect(() => {
    userIdRef.current = userId;
    setPurchaseData(null);
    setOpen(false);
    setSelectedPlan(null);
    setPaying(false);
    setSelectedEpayMethod('');
    setOpeningId(null);
    setCryptoDrawerVisible(false);
    stopSubscriptionRefreshPolling();

    if (userId == null || !enabled) return;
    loadPurchaseData().catch((error) => {
      // 后台预加载失败不弹错；若当前会话已失效则静默清理本地登录态。
      clearExpiredAuthIfCurrent(error);
    });
  }, [
    userId,
    enabled,
    loadPurchaseData,
    clearExpiredAuthIfCurrent,
    stopSubscriptionRefreshPolling,
  ]);

  const closeBuy = useCallback(() => {
    setOpen(false);
    setSelectedPlan(null);
    setPaying(false);
  }, []);

  const showPaymentError = (res) => {
    const errorMessage =
      typeof res?.data?.data === 'string'
        ? res.data.data
        : res?.data?.message || t('支付失败');
    showError(errorMessage);
  };

  // 点击购买：未登录先去登录；已登录则等待本轮数据并按最新套餐打开同一个弹窗。
  const openPurchase = async (line) => {
    const requestUserId = getStoredUserId();
    if (requestUserId == null) {
      userDispatch({ type: 'logout' });
      navigate('/login', { state: { from: location } });
      return;
    }

    setOpeningId(line?.id ?? null);
    try {
      let data = activeData;
      if (!data || data.userId !== requestUserId) {
        data = await loadPurchaseData();
      }
      if (
        !mountedRef.current ||
        !data ||
        data.userId !== requestUserId ||
        userIdRef.current !== requestUserId ||
        getStoredUserId() !== requestUserId
      ) {
        return;
      }

      const planEntry =
        data.plans.find(
          (item) => Number(item?.plan?.id) === Number(line?.id),
        ) || null;
      if (!planEntry?.plan) {
        showError(t('该套餐暂不允许订阅'));
        return;
      }

      const helpers = createPurchaseLimitHelpers(
        data.plans,
        data.allSubscriptions,
        data.pendingOrders,
      );
      const state = getPurchaseState(planEntry.plan, helpers, t);
      if (state.disabled) {
        showError(state.tip || t('该套餐暂不允许订阅'));
        return;
      }

      setSelectedPlan(planEntry);
      setSelectedEpayMethod(data.epayMethods?.[0]?.type || '');
      setOpen(true);
    } catch (error) {
      if (!mountedRef.current) return;
      if (error?.response?.status === 401) {
        const action = clearExpiredAuthIfCurrent(error);
        if (action === 'expire' || action === 'no-current-user') {
          navigate('/login', { state: { from: location }, replace: true });
        }
        return;
      }
      if (getStoredUserId() !== requestUserId) return;
      showError(t('获取充值配置失败'));
    } finally {
      if (mountedRef.current) setOpeningId(null);
    }
  };

  const getButtonState = (line) => {
    if (userId == null || !activeData || !purchaseLimitHelpers) {
      return {
        disabled: false,
        label: t('立即订阅'),
        tip: '',
        limit: 0,
        count: 0,
      };
    }
    const planEntry =
      activeData.plans.find(
        (item) => Number(item?.plan?.id) === Number(line?.id),
      ) || null;
    return getPurchaseState(planEntry?.plan, purchaseLimitHelpers, t);
  };

  const payStripe = async () => {
    const stripePriceId = getStripePriceIdForDisplayCurrency(
      selectedPlan?.plan,
      normalizedDisplayCurrency,
    );
    if (!stripePriceId) {
      showError(t('该套餐未配置 Stripe'));
      return;
    }
    setPaying(true);
    try {
      const res = await API.post('/api/subscription/stripe/pay', {
        plan_id: selectedPlan.plan.id,
        display_currency: normalizedDisplayCurrency.currency,
      });
      if (isPaymentResponseSuccessful(res)) {
        window.open(res.data.data?.pay_link, '_blank');
        startSubscriptionRefreshPolling();
        showSuccess(t('已打开支付页面'));
        closeBuy();
      } else {
        showPaymentError(res);
      }
    } catch (error) {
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
        showPaymentError(res);
      }
    } catch (error) {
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
        const checkoutUrl = res.data.data?.checkout_url;
        if (checkoutUrl) {
          window.open(checkoutUrl, '_blank');
        }
        startSubscriptionRefreshPolling();
        showSuccess(t('已打开支付页面'));
        closeBuy();
      } else {
        showPaymentError(res);
      }
    } catch (error) {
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
        if (isLakalaQRCodePayment(res.data.url, res.data.data)) {
          // 拉卡拉二维码页会回到发起购买的模型广场，而不是充值页。
          const tradeNo = saveLakalaQRCodePayment(res.data.data, {
            returnTo: '/pricing',
            successPath: '/pricing',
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
        submitEpayForm({ url: res.data.url, params: res.data.data });
        startSubscriptionRefreshPolling();
        showSuccess(t('已发起支付'));
        closeBuy();
      } else {
        showPaymentError(res);
      }
    } catch (error) {
      showError(t('支付请求失败'));
    } finally {
      setPaying(false);
    }
  };

  const payCrypto = () => {
    setCryptoDrawerVisible(true);
  };

  // Crypto 订单必须带 credentials，且新建和确认接口与充值接口不同。
  const createSubscriptionCryptoOrder = async (networkName) => {
    const planId = selectedPlan?.plan?.id;
    if (!planId) throw new Error('No plan selected');
    const requestUserId = getStoredUserId();
    const resp = await fetch('/api/subscription/crypto/pay', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'New-Api-User': requestUserId == null ? '-1' : String(requestUserId),
      },
      credentials: 'include',
      body: JSON.stringify({ plan_id: planId, network: networkName }),
    });
    if (resp.status === 401) {
      const action = handleRawUnauthorized(requestUserId);
      throw new Error(
        action === 'expire' || action === 'no-current-user'
          ? t('登录已过期，请重新登录')
          : t('支付请求失败'),
      );
    }
    const data = await resp.json();
    if (!isPaymentResponseSuccessful(data)) {
      throw new Error(data.message || '支付请求失败');
    }
    return data.data;
  };

  const confirmSubscriptionCryptoOrder = async (tradeNo, txHash) => {
    const requestUserId = getStoredUserId();
    const resp = await fetch('/api/subscription/crypto/confirm', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'New-Api-User': requestUserId == null ? '-1' : String(requestUserId),
      },
      credentials: 'include',
      body: JSON.stringify({ trade_no: tradeNo, tx_hash: txHash }),
    });
    if (resp.status === 401) {
      const action = handleRawUnauthorized(requestUserId);
      throw new Error(
        action === 'expire' || action === 'no-current-user'
          ? t('登录已过期，请重新登录')
          : t('支付请求失败'),
      );
    }
    const data = await resp.json();
    if (!isPaymentResponseSuccessful(data)) {
      throw new Error(data.message || '支付请求失败');
    }
    return data.data;
  };

  const handleCryptoPaySuccess = () => {
    setCryptoDrawerVisible(false);
    closeBuy();
    startSubscriptionRefreshPolling();
  };

  const selectedPlanState =
    selectedPlan?.plan && purchaseLimitHelpers
      ? getPurchaseState(selectedPlan.plan, purchaseLimitHelpers, t)
      : null;

  // 弹窗金额沿用充值页的展示币种，不使用模型广场自己的币种切换。
  const selectedPlanAmount = Number(selectedPlan?.plan?.price_amount || 0);
  const cryptoAmount =
    normalizedDisplayCurrency.currency === 'CNY'
      ? selectedPlanAmount * normalizedDisplayCurrency.unitPrice
      : selectedPlanAmount;

  const overlays = (
    <>
      <SubscriptionPurchaseModal
        t={t}
        visible={open}
        onCancel={closeBuy}
        selectedPlan={selectedPlan}
        paying={paying}
        selectedEpayMethod={selectedEpayMethod}
        setSelectedEpayMethod={setSelectedEpayMethod}
        epayMethods={activeData?.epayMethods || []}
        displayCurrency={normalizedDisplayCurrency}
        enableOnlineTopUp={activeData?.enableOnlineTopUp || false}
        enableStripeTopUp={activeData?.enableStripeTopUp || false}
        enableCreemTopUp={activeData?.enableCreemTopUp || false}
        enableWaffoPancakeSubscription={
          activeData?.enableWaffoPancakeSubscription || false
        }
        purchaseLimitInfo={
          selectedPlanState
            ? { limit: selectedPlanState.limit, count: selectedPlanState.count }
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
        onClose={() => setCryptoDrawerVisible(false)}
        amount={cryptoAmount}
        currency={normalizedDisplayCurrency.currency || 'USD'}
        t={t}
        onSuccess={handleCryptoPaySuccess}
        initialOrder={null}
        createOrder={createSubscriptionCryptoOrder}
        confirmOrder={confirmSubscriptionCryptoOrder}
      />
    </>
  );

  return {
    getButtonState,
    openPurchase,
    openingId,
    overlays,
  };
}
