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

import React, { useContext, useEffect } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { StatusContext } from '../../context/Status';
import { getLogo, getSystemName } from '../../helpers';
import { CODE_PLAN_PATH } from '../../constants/navigation';
import { RULES } from './rulesData';
import './rules.css';

export default function CodePlanRules() {
  const { t } = useTranslation();
  const location = useLocation();
  const [statusState] = useContext(StatusContext);
  const systemName =
    getSystemName() || statusState?.status?.system_name || 'AllRouter.AI';
  const logo = getLogo() || statusState?.status?.logo || '/logo.png';

  useEffect(() => {
    if (!location.hash) return undefined;
    const frame = window.requestAnimationFrame(() => {
      document.getElementById(location.hash.slice(1))?.scrollIntoView();
    });
    return () => window.cancelAnimationFrame(frame);
  }, [location.hash]);

  return (
    <div className='cpr-root'>
      <header className='cpr-header'>
        <div className='cpr-header-inner'>
          <Link
            className='cpr-brand'
            to={CODE_PLAN_PATH}
            aria-label={t('返回 Code Plan 首页')}
          >
            <img src={logo} alt={systemName} />
            <strong>{systemName}</strong>
            <span>Code Plan</span>
          </Link>
          <Link className='cpr-back-link' to={`${CODE_PLAN_PATH}#rules`}>
            ← {t('返回 Code Plan')}
          </Link>
        </div>
      </header>

      <main className='cpr-main'>
        <section className='cpr-rule-hero'>
          <p className='cpr-eyebrow'>Code Plan</p>
          <h1>{t('订阅与使用规则')}</h1>
          <p>{t('集中说明套餐购买与叠加、用量额度与 Key 使用范围。')}</p>
          <span className='cpr-demo-badge'>
            {t('演示规则 · 待最终确认')}
          </span>
        </section>

        <nav className='cpr-rule-nav' aria-label={t('规则章节')}>
          {RULES.map((rule) => (
            <a key={rule.key} href={`#${rule.key}`}>
              {t(rule.title)}
            </a>
          ))}
        </nav>

        {RULES.map((rule, index) => (
          <section className='cpr-rule-section' id={rule.key} key={rule.key}>
            <div className='cpr-rule-title'>
              <span className='cpr-rule-index'>
                {String(index + 1).padStart(2, '0')}
              </span>
              <h2>{t(rule.title)}</h2>
            </div>
            <ul>
              {rule.body.map((line) => (
                <li key={line}>{t(line)}</li>
              ))}
            </ul>
            {rule.note && (
              <div className='cpr-placeholder'>{t(rule.note)}</div>
            )}
          </section>
        ))}
      </main>

      <footer className='cpr-footer'>
        <span>{t('规则内容待最终确认')}</span>
        <Link to={`${CODE_PLAN_PATH}#plans`}>{t('返回三档月卡 →')}</Link>
      </footer>
    </div>
  );
}
