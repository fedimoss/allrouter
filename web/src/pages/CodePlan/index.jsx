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
import { useTranslation } from 'react-i18next';
import { Link, useLocation, useNavigate } from 'react-router-dom';
import { StatusContext } from '../../context/Status';
import { getLogo, getSystemName, withBrowserBaseUrl } from '../../helpers';
import Theme3Header from '../Home/theme/pageTheme3/Theme3Header';
import { CODE_PLAN_RULES_PATH } from '../../constants/navigation';
import { RULES } from './rulesData';
import './index.css';

const PRODUCT_NAME = 'Code Plan';

const DOCS_GUIDE_PATH =
  '/zh/doc/Common_AI_Programming_Tools_Configuration_Guide';

// 首页工具矩阵：每个条目链接到文档站对应的配置手册。
const TOOL_ITEMS = [
  {
    name: 'Claude Code',
    icon: '/code-plan-assets/tools/claude-code.png',
    guide: `${DOCS_GUIDE_PATH}#3ClaudeCode配置`,
  },
  {
    name: 'Codex',
    icon: '/code-plan-assets/tools/codex.png',
    guide: `${DOCS_GUIDE_PATH}#4CodexCLI配置`,
  },
  {
    name: 'WorkBuddy',
    icon: '/code-plan-assets/tools/workbuddy.png',
    guide: '/zh/doc/WorkBuddy_Configuration_Guide',
  },
  {
    name: 'Trae Work',
    icon: '/code-plan-assets/tools/traework.png',
    guide: '/zh/doc/Trae-Work-Configuration-Guide',
  },
  {
    name: 'ZCode',
    icon: '/code-plan-assets/tools/zcode.png',
    darkIcon: true,
    guide: '/zh/doc/ZCode-Configuratione-Guide',
  },
  {
    name: 'DeepSeek Harness',
    icon: '/code-plan-assets/tools/deepseek-harness.svg',
    guide: '/zh/doc/DeepSeek-Harness-Configuratione-Guide',
  },
  {
    name: 'Cursor',
    icon: '/code-plan-assets/tools/cursor.png',
    guide: DOCS_GUIDE_PATH,
  },
  {
    name: 'Qoder',
    icon: '/code-plan-assets/tools/qoder.svg',
    guide: DOCS_GUIDE_PATH,
  },
  {
    name: '千问办公',
    icon: '/code-plan-assets/tools/qwen-office.svg',
    guide: DOCS_GUIDE_PATH,
  },
];

const MODEL_PILLS = [
  'GPT',
  'Claude',
  'GLM',
  'Gemini',
  'DeepSeek',
  'Kimi',
  'Qwen',
  'Grok',
  'MiniMax',
];

// 成本控制幻灯片里各档位的相对折扣条。
const COST_ROWS = [
  { name: '轻享版', width: '22%', discount: '4 折' },
  { name: '标准版', width: '52%', discount: '3.5 折' },
  { name: '专业版', width: '100%', discount: '3 折' },
];

// 三档月卡。价格为人民币元/月，用量为按整档额度用于单一模型的参考值。
const PLAN_TIERS = [
  {
    key: 'lite',
    name: '轻享版',
    stage: '适合 2 至 4 个轻量项目，做开发、研究或客户 Demo',
    price: 299,
    officialDiscount: '4 折',
    usage: [
      { label: 'DeepSeek 参考用量', value: '14.59', unit: '亿 Token' },
      { label: 'Kimi K3.1 Pro 参考用量', value: '3.66', unit: '亿 Token' },
    ],
    features: [
      '10 个模型系列均可使用',
      '不同模型按实际单价扣减额度',
      '额度按周发放，当周未用完不累计',
    ],
    modelScope: 'default 默认分组',
  },
  {
    key: 'standard',
    name: '标准版',
    recommended: true,
    stage: '适合 5 至 9 个项目，每月持续开发、出方案或做内容',
    price: 999,
    officialDiscount: '3.5 折',
    usage: [
      { label: 'DeepSeek 参考用量', value: '55.70', unit: '亿 Token' },
      { label: 'Kimi K3.1 Pro 参考用量', value: '13.99', unit: '亿 Token' },
    ],
    features: ['高频开发与 Agent', '长上下文与复杂推理', '中文知识与咨询'],
    modelScope: 'default 默认分组',
  },
  {
    key: 'pro',
    name: '专业版',
    stage: '适合已有自有工具、稳定客户或小团队',
    price: 2999,
    officialDiscount: '3 折',
    usage: [
      { label: 'DeepSeek 参考用量', value: '195.06', unit: '亿 Token' },
      { label: 'Kimi K3.1 Pro 参考用量', value: '49.00', unit: '亿 Token' },
    ],
    features: [
      '可用于本人承接的客户项目',
      '额度用尽后可再次购买同档或其他档位',
      '密钥不得转让或拆分转售',
    ],
    modelScope: 'default 默认分组',
  },
];

const FINE_PRINT =
  '参考用量按整档额度用于单一模型、输入缓存命中率 96%、输出占比 5% 测算，实际以调用记录与账单为准。官方价格指模型方公开的 API 标价。';

// 常见问题。
const FAQ_ITEMS = [
  {
    question: 'Code Plan 月卡支持哪些模型？如何切换模型？',
    answer: [
      'Code Plan 月卡适用于 default 分组下的 GPT、Claude、DeepSeek、Gemini、GLM、Grok、Kimi、MiniMax 和 Qwen 等模型系列。',
      '使用时，在接入的工具或 API 请求中选择对应的模型 ID，即可切换模型。具体可用模型以账户中的 default 分组列表为准。',
      '生图模型和视频模型暂不包含在月卡额度范围内。不同模型会按照实际调用单价扣减额度。',
    ],
  },
  {
    question: '如何查看 Code Plan 月卡用量？',
    answer: [
      '登录控制台后，进入「钱包」，选择「订阅套餐」，在「我的订阅」中查看当前月卡。',
      '月卡详情页会展示套餐有效期、剩余天数、每周和每月的已用额度、总额度、剩余额度及下次重置时间。',
    ],
  },
  {
    question: '额度用完后怎么办？',
    answer: [
      'Code Plan 月卡不限制购买次数。',
      '当前额度使用完后，你可以再次购买同档月卡或充值，也可以升级至额度更高的月卡套餐。具体可购买的套餐以订阅页面显示为准。',
    ],
  },
  {
    question: '订阅 Key 可以在哪些工具中使用？',
    answer: [
      '订阅 Key 可用于支持对应 API 协议的开发工具、AI 客户端和 CLI 工具。',
      '常见工具包括 WorkBuddy、Zcode、Trae、DeepSeek Harness、ChatGPT、Claude Code，以及其他兼容对应 API 协议的工具。具体配置方式请参考各工具的接入说明。',
    ],
  },
  {
    question: 'Code Plan 月卡额度有效期多久？',
    answer: [
      'Code Plan 月卡额度有效期为一个月。月卡到期后，套餐额度将失效，无法继续使用。',
    ],
  },
  {
    question: '月卡用户使用小提醒',
    answer: [
      '使用前请确认账户处于有效订阅期',
      '请根据任务需求选择合适的模型',
      '请关注账户中的每周和每月用量变化',
      '生图模型和视频模型不在月卡额度适用范围内',
      '额度、有效期和重置时间以控制台显示为准',
    ],
    list: true,
  },
];

const ICON_PATHS = {
  check: <path d='m5 12 4 4L19 6' />,
  arrowRight: <path d='M5 12h14m-6-6 6 6-6 6' />,
  chevronLeft: <path d='m15 18-6-6 6-6' />,
  chevronRight: <path d='m9 18 6-6-6-6' />,
  close: <path d='M6 6l12 12M18 6 6 18' />,
  calendar: (
    <>
      <rect x='3' y='5' width='18' height='16' rx='2' />
      <path d='M16 3v4M8 3v4M3 10h18' />
    </>
  ),
  info: (
    <>
      <circle cx='12' cy='12' r='9' />
      <path d='M12 11v5m0-8v.01' />
    </>
  ),
  upgrade: <path d='M12 5v14m-7-7 7-7 7 7' />,
  stack: (
    <>
      <rect x='4' y='4' width='10' height='10' rx='2' />
      <rect x='10' y='10' width='10' height='10' rx='2' />
    </>
  ),
  chart: <path d='M4 20V10m5 10V4m5 16v-7m5 7V7' />,
  key: (
    <>
      <circle cx='16' cy='8' r='4' />
      <path d='m13 11-9 9m3-3 2 2m-5-5 2 2' />
    </>
  ),
};

function Icon({ name, strokeWidth = 2 }) {
  return (
    <svg
      viewBox='0 0 24 24'
      fill='none'
      stroke='currentColor'
      strokeWidth={strokeWidth}
      strokeLinecap='round'
      strokeLinejoin='round'
      aria-hidden='true'
    >
      {ICON_PATHS[name]}
    </svg>
  );
}

export default function CodePlan() {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const location = useLocation();
  const [statusState] = useContext(StatusContext);
  const systemName = getSystemName() || statusState?.status?.system_name || '';
  const docsLink = statusState?.status?.docs_link;
  const docsLangPrefix = i18n.language.startsWith('zh') ? 'zh' : 'en';
  const docsHref = docsLink || withBrowserBaseUrl(`/${docsLangPrefix}/docs`);
  const toolDocsBaseUrl = new URL(
    docsLink || withBrowserBaseUrl('/docs'),
    window.location.origin,
  )
    .toString()
    .replace(/\/+$/, '');

  const logo = getLogo() || statusState?.status?.logo || '/logo.png';

  useEffect(() => {
    if (!location.hash) return undefined;
    const frame = window.requestAnimationFrame(() => {
      document.getElementById(location.hash.slice(1))?.scrollIntoView();
    });
    return () => window.cancelAnimationFrame(frame);
  }, [location.hash]);

  // 轮播
  const carouselRef = useRef(null);
  const trackRef = useRef(null);
  const [current, setCurrent] = useState(0);
  const timerRef = useRef(null);
  const reduceMotion = useMemo(
    () =>
      typeof window !== 'undefined' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches,
    [],
  );
  const slideCount = 3;

  const syncSlideHeight = useCallback(() => {
    const track = trackRef.current;
    if (!track) return;
    const slides = Array.from(track.children);
    const prev = track.style.height;
    track.style.height = '';
    const max = slides.reduce((m, s) => Math.max(m, s.scrollHeight), 0);
    track.style.height = prev;
    track.style.height = `${max}px`;
  }, []);

  const showSlide = useCallback(
    (index) => {
      const next = ((index % slideCount) + slideCount) % slideCount;
      setCurrent(next);
      window.requestAnimationFrame(syncSlideHeight);
    },
    [slideCount, syncSlideHeight],
  );

  const stopAuto = useCallback(() => {
    if (timerRef.current) {
      clearInterval(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const startAuto = useCallback(() => {
    stopAuto();
    if (!reduceMotion && !document.hidden) {
      timerRef.current = setInterval(() => {
        setCurrent((prev) => (prev + 1) % slideCount);
      }, 6500);
    }
  }, [reduceMotion, slideCount, stopAuto]);

  useEffect(() => {
    syncSlideHeight();
    startAuto();
    window.addEventListener('resize', syncSlideHeight);
    window.addEventListener('load', syncSlideHeight);
    return () => {
      stopAuto();
      window.removeEventListener('resize', syncSlideHeight);
      window.removeEventListener('load', syncSlideHeight);
    };
  }, [startAuto, stopAuto, syncSlideHeight]);

  useEffect(() => {
    const onVisibility = () => {
      if (document.hidden) stopAuto();
      else startAuto();
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () =>
      document.removeEventListener('visibilitychange', onVisibility);
  }, [startAuto, stopAuto]);

  const go = useCallback(
    (delta) => {
      showSlide(current + delta);
      startAuto();
    },
    [current, showSlide, startAuto],
  );

  const touchStartRef = useRef(null);
  const onTouchStart = (e) => {
    touchStartRef.current = e.changedTouches[0].clientX;
    stopAuto();
  };
  const onTouchEnd = (e) => {
    if (touchStartRef.current !== null) {
      const delta = e.changedTouches[0].clientX - touchStartRef.current;
      if (Math.abs(delta) > 45) go(delta < 0 ? 1 : -1);
    }
    touchStartRef.current = null;
    startAuto();
  };

  const scrollToPlans = () => {
    document
      .getElementById('plans')
      ?.scrollIntoView({ behavior: reduceMotion ? 'auto' : 'smooth' });
  };

  // FAQ 折叠
  const [openFaq, setOpenFaq] = useState(null);

  // 规则弹层
  const [ruleModal, setRuleModal] = useState(null);
  const lastTriggerRef = useRef(null);

  const openRule = (rule) => (e) => {
    lastTriggerRef.current = e.currentTarget;
    setRuleModal(rule);
  };
  const closeRule = (restoreFocus) => {
    setRuleModal(null);
    if (restoreFocus && lastTriggerRef.current) {
      lastTriggerRef.current.focus({ preventScroll: true });
    }
    lastTriggerRef.current = null;
  };

  useEffect(() => {
    if (ruleModal) {
      document.body.style.overflow = 'hidden';
    } else {
      document.body.style.overflow = '';
    }
    return () => {
      document.body.style.overflow = '';
    };
  }, [ruleModal]);

  useEffect(() => {
    const onKey = (e) => {
      if (e.key === 'Escape' && ruleModal) closeRule(true);
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [ruleModal]);

  const [selectedPlan, setSelectedPlan] = useState(null);
  const [selectedModel, setSelectedModel] = useState(null);

  const handleSelectPlan = (plan) => {
    setSelectedPlan(plan.key);
    navigate('/console/topup?tab=subscription');
  };

  return (
    <div className='min-h-screen'>
      {/* 复用首页导航栏;Theme3Header 会按当前路径(/code-plan)在站名右侧注入 "Code Plan" */}
      <Theme3Header />
      <div className='cp-root'>
      <div className='cp-shell'>
        <main>
          <section
            className='cp-carousel'
            aria-roledescription='carousel'
            aria-label={t('套餐介绍')}
            ref={carouselRef}
            onMouseEnter={stopAuto}
            onMouseLeave={startAuto}
            onFocus={stopAuto}
            onBlur={(e) => {
              if (!carouselRef.current?.contains(e.relatedTarget)) startAuto();
            }}
            onTouchStart={onTouchStart}
            onTouchEnd={onTouchEnd}
          >
            <div
              className='cp-track'
              ref={trackRef}
              style={{ transform: `translateX(-${current * 100}%)` }}
            >
              <article className='cp-slide cp-slide--hero' aria-hidden={current !== 0}>
                <img
                  className='cp-hero-sticker cp-hero-sticker--left'
                  src='/code-plan-assets/decor/hero-sticker.png'
                  alt=''
                  aria-hidden='true'
                />
                <img
                  className='cp-hero-sticker cp-hero-sticker--right'
                  src='/code-plan-assets/decor/hero-sticker-2.png'
                  alt=''
                  aria-hidden='true'
                />
                <div className='cp-slide-content'>
                  <h1>{t('一人公司的模型算力')}</h1>
                  <p className='cp-hero-subtitle'>
                    {t('你的全能搭档，搞定复杂工作与编码')}
                  </p>
                  <p className='cp-slide-copy'>
                    {t('299 元 / 月起，最高折合官方价 3 折')}
                  </p>
                  <div className='cp-tool-support'>
                    <p>{t('一个套餐，畅用多种 Agent 工具')}</p>
                    <div className='cp-tool-list'>
                      {TOOL_ITEMS.map((tool) => (
                        <a
                          key={tool.name}
                          className='cp-tool-item'
                          href={`${toolDocsBaseUrl}${tool.guide}`}
                          target='_blank'
                          rel='noopener noreferrer'
                          aria-label={t('查看 {{name}} 配置手册', {
                            name: t(tool.name),
                          })}
                        >
                          <span
                            className={`cp-tool-icon${tool.darkIcon ? ' cp-tool-icon--dark' : ''}`}
                          >
                            <img src={tool.icon} alt='' width='24' height='24' />
                          </span>
                          <span>{t(tool.name)}</span>
                        </a>
                      ))}
                    </div>
                    <a
                      className='cp-tool-guide'
                      href={docsHref}
                      target='_blank'
                      rel='noopener noreferrer'
                    >
                      {t('接入指南')}
                    </a>
                  </div>
                </div>
              </article>

              <article
                className='cp-slide cp-slide--models'
                aria-hidden={current !== 1}
              >
                <div className='cp-slide-content'>
                  <div className='cp-eyebrow'>ONE PLAN. MORE POSSIBILITIES.</div>
                  <h2>
                    {t('不必二选一，')}
                    <br />
                    {t('适合的模型都用上。')}
                  </h2>
                  <p className='cp-slide-copy'>
                    {t(
                      '日常问答、代码生成、复杂推理，按任务选择合适的模型。你的工具链，不必围着单一模型转。',
                    )}
                  </p>
                  <div
                    className='cp-pill-cloud'
                    role='group'
                    aria-label={t('选择模型')}
                  >
                    {MODEL_PILLS.map((pill) => {
                      const selected = selectedModel === pill;
                      return (
                        <button
                          key={pill}
                          type='button'
                          className={`cp-pill${selected ? ' cp-pill--accent' : ''}`}
                          aria-pressed={selected}
                          onClick={() => setSelectedModel(pill)}
                        >
                          {pill}
                        </button>
                      );
                    })}
                  </div>
                  <button
                    type='button'
                    className='cp-hero-action'
                    onClick={scrollToPlans}
                  >
                    {t('查看三档月卡')}
                    <Icon name='arrowRight' />
                  </button>
                </div>
              </article>

              <article
                className='cp-slide cp-slide--cost'
                aria-hidden={current !== 2}
              >
                <div className='cp-slide-content'>
                  <div className='cp-eyebrow'>COST CONTROL</div>
                  <h2>{t('成本控制方法')}</h2>
                  <p className='cp-slide-copy'>
                    {t('日常任务使用 DeepSeek，关键交付切换至 Kimi 或 Claude。')}
                  </p>
                  <div className='cp-cost-visual' aria-hidden='true'>
                    {COST_ROWS.map((row) => (
                      <div className='cp-cost-row' key={row.name}>
                        <span>{t(row.name)}</span>
                        <i style={{ '--w': row.width }} />
                        <b>{t(row.discount)}</b>
                      </div>
                    ))}
                  </div>
                  <button
                    type='button'
                    className='cp-hero-action'
                    onClick={scrollToPlans}
                  >
                    {t('对比三档方案')}
                    <Icon name='arrowRight' />
                  </button>
                </div>
              </article>
            </div>

            <div className='cp-carousel-controls'>
              <div className='cp-dots' role='tablist' aria-label={t('选择活动页')}>
                {Array.from({ length: slideCount }).map((_, i) => (
                  <button
                    key={i}
                    type='button'
                    role='tab'
                    className='cp-dot'
                    aria-label={t('第 {{index}} 张', { index: i + 1 })}
                    aria-selected={i === current}
                    onClick={() => {
                      showSlide(i);
                      startAuto();
                    }}
                  />
                ))}
              </div>
            </div>
            <button
              type='button'
              className='cp-arrow-btn cp-arrow-btn--prev'
              aria-label={t('上一张')}
              onClick={() => go(-1)}
            >
              <Icon name='chevronLeft' />
            </button>
            <button
              type='button'
              className='cp-arrow-btn cp-arrow-btn--next'
              aria-label={t('下一张')}
              onClick={() => go(1)}
            >
              <Icon name='chevronRight' />
            </button>
          </section>

          <section
            className='cp-plans'
            id='plans'
            aria-labelledby='cp-plans-title'
          >
            <div className='cp-section-heading'>
              <div>
                <div className='cp-section-kicker'>{t('月卡套餐')}</div>
                <h2 id='cp-plans-title'>{t('按业务阶段选择')}</h2>
                <p>{t('国内外主流模型 · 开源模型自有部署 · 可用于客户项目')}</p>
              </div>
              <div className='cp-monthly-label'>
                <Icon name='calendar' strokeWidth={1.7} />
                {t('按月订阅 · 灵活选择')}
              </div>
            </div>

            <div className='cp-plan-grid'>
              {PLAN_TIERS.map((plan) => {
                const selected = selectedPlan === plan.key;
                return (
                  <article
                    key={plan.key}
                    className={`cp-plan-card${selected ? ' cp-plan-card--selected' : ''}`}
                    onClick={() => setSelectedPlan(plan.key)}
                  >
                    {plan.recommended && (
                      <span className='cp-recommended'>{t('推荐')}</span>
                    )}
                    <h3 className='cp-plan-name'>{t(plan.name)}</h3>
                    <p className='cp-plan-stage'>{t(plan.stage)}</p>
                    <div className='cp-price'>
                      <strong>{plan.price}</strong>
                      <span className='cp-unit'>{t('元 / 月')}</span>
                    </div>
                    <p className='cp-official'>
                      {t('折合官方价')} <b>{t(plan.officialDiscount)}</b>
                    </p>
                    <div className='cp-usage-list'>
                      {plan.usage.map((u) => (
                        <div className='cp-usage-row' key={u.label}>
                          <span>{t(u.label)}</span>
                          <span className='cp-usage-value'>
                            {u.value}
                            <small>{t(u.unit)}</small>
                          </span>
                        </div>
                      ))}
                    </div>
                    <div className='cp-features'>
                      {plan.features.map((f) => (
                        <div className='cp-feature' key={f}>
                          <Icon name='check' />
                          <span>{t(f)}</span>
                        </div>
                      ))}
                    </div>
                    <div className='cp-model-scope'>
                      <span>{t('适用模型范围')}</span>
                      <span>{t(plan.modelScope)}</span>
                    </div>
                    <button
                      type='button'
                      className='cp-choose-btn'
                      onClick={() => handleSelectPlan(plan)}
                    >
                      {selected
                        ? t('前往钱包页完成购买')
                        : t('选择{{name}}', { name: t(plan.name) })}
                    </button>
                    {selected && (
                      <div className='cp-selection-note' aria-live='polite'>
                        {t('已选择 {{name}}，前往钱包页完成购买', {
                          name: t(plan.name),
                        })}
                      </div>
                    )}
                  </article>
                );
              })}
            </div>
            <p className='cp-fine-print'>
              <Icon name='info' strokeWidth={1.7} />
              <span>{t(FINE_PRINT)}</span>
            </p>
          </section>

          <section className='cp-rules' id='rules' aria-labelledby='cp-rules-title'>
            <div className='cp-section-heading'>
              <h2 id='cp-rules-title'>{t('规则细则')}</h2>
              <p>
                {t('套餐购买、叠加消耗、用量和 Key 使用范围，点击查看对应说明。')}
              </p>
            </div>
            <div className='cp-rule-grid'>
              {RULES.map((rule) => (
                <button
                  key={rule.key}
                  type='button'
                  className='cp-rule-card'
                  onClick={openRule(rule)}
                >
                  <span className='cp-rule-icon'>
                    <Icon name={rule.icon} strokeWidth={1.7} />
                  </span>
                  <h3>{t(rule.title)}</h3>
                  <p>{t(rule.summary)}</p>
                </button>
              ))}
            </div>
          </section>

          <section className='cp-faq' id='faq' aria-labelledby='cp-faq-title'>
            <div className='cp-faq-heading'>
              <img className='cp-faq-mascot' src={logo} alt='' aria-hidden='true' />
              <h2 id='cp-faq-title'>{t('常见问答')}</h2>
            </div>
            <div className='cp-faq-list'>
              {FAQ_ITEMS.map((item, idx) => {
                const open = openFaq === idx;
                return (
                  <article className='cp-faq-item' key={item.question}>
                    <button
                      type='button'
                      className='cp-faq-question'
                      aria-expanded={open}
                      aria-controls={`cp-faq-answer-${idx}`}
                      onClick={() => setOpenFaq(open ? null : idx)}
                    >
                      <span>{t(item.question)}</span>
                      <span className='cp-faq-plus' aria-hidden='true' />
                    </button>
                    <div
                      className='cp-faq-answer'
                      id={`cp-faq-answer-${idx}`}
                      hidden={!open}
                    >
                      {item.list ? (
                        <ul>
                          {item.answer.map((line) => (
                            <li key={line}>{t(line)}</li>
                          ))}
                        </ul>
                      ) : (
                        item.answer.map((line) => <p key={line}>{t(line)}</p>)
                      )}
                    </div>
                  </article>
                );
              })}
            </div>
          </section>
        </main>

        <footer className='cp-footer'>
          <span className='cp-footer-brand'>
            {systemName} {PRODUCT_NAME}
          </span>
          <a
            className='cp-text-link'
            href={docsHref}
            target='_blank'
            rel='noopener noreferrer'
          >
            {t('接入指南')}
          </a>
        </footer>
      </div>

      {ruleModal && (
        <div
          className='cp-modal'
          role='presentation'
          onClick={(e) => {
            if (e.target === e.currentTarget) closeRule(false);
          }}
        >
          <div className='cp-modal-backdrop' />
          <div
            className='cp-modal-dialog cp-modal-dialog--open'
            role='dialog'
            aria-modal='true'
            aria-labelledby='cp-modal-title'
          >
            <button
              type='button'
              className='cp-modal-close'
              aria-label={t('关闭')}
              onClick={() => closeRule(true)}
            >
              <Icon name='close' />
            </button>
            <div className='cp-modal-eyebrow'>{PRODUCT_NAME} · {t('规则说明')}</div>
            <h3 id='cp-modal-title'>{t(ruleModal.title)}</h3>
            <div className='cp-modal-body'>
              {ruleModal.body.map((line) => (
                <p key={line}>{t(line)}</p>
              ))}
            </div>
            <a
              className='cp-text-link cp-modal-link'
              href={`${CODE_PLAN_RULES_PATH}#${ruleModal.key}`}
              target='_blank'
              rel='noopener noreferrer'
            >
              {t('查看完整规则页')}
            </a>
            <p className='cp-modal-note'>
              {t('正式说明以官方解释为准')}
            </p>
          </div>
        </div>
      )}
      </div>
    </div>
  );
}
