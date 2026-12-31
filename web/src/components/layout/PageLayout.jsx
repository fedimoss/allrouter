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

import HeaderBar from './headerbar';
import { Layout } from '@douyinfe/semi-ui';
import SiderBar from './SiderBar';
import App from '../../App';
import FooterBar from './Footer';
import SupportFab from '../common/SupportFab';
import { ToastContainer } from 'react-toastify';
import React, { useContext, useEffect, useState } from 'react';
import { useIsMobile } from '../../hooks/common/useIsMobile';
import { useSidebarCollapsed } from '../../hooks/common/useSidebarCollapsed';
import { useTranslation } from 'react-i18next';
import {
  API,
  applyBranding,
  showError,
  setStatusData,
  applyThemeColors,
  extractThemeColors,
  parseStoredUser,
} from '../../helpers';
import { UserContext } from '../../context/User';
import { StatusContext } from '../../context/Status';
import { useLocation } from 'react-router-dom';
const { Sider, Content, Header } = Layout;

const PageLayout = () => {
  const [, userDispatch] = useContext(UserContext);
  const [, statusDispatch] = useContext(StatusContext);
  const isMobile = useIsMobile();
  const [collapsed, , setCollapsed] = useSidebarCollapsed();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const { i18n } = useTranslation();
  const location = useLocation();

  const cardProPages = [
    '/',
    '/console/channel',
    '/console/channel-monitor',
    // 问卷管理使用定高表格卡片，登记后不渲染页脚，与渠道页保持一致
    '/console/questionSurvey',
    '/console/provider/questionSurvey',
    // 抖音私信卡片管理页：定高表格卡片，登记后不渲染页脚，避免页面出现外层滚动
    '/console/douyinCard',
    '/console/log',
    '/console/redemption',
    '/console/user',
    '/console/token',
    '/console/midjourney',
    '/console/task',
    '/console/models',
    '/console/provider',
    '/console/provider/reward',
    '/console/provider/reward-report',
    '/console/provider/redemption',
    '/console/provider/users',
    // 服务商订阅管理页纳入布局白名单（决定是否渲染完整 PageLayout 框架），新增特性页需在此登记。
    '/console/provider/subscription',
    '/console/provider/profits',
    '/console/provider/logs',
    '/pricing',
    '/login',
    '/register',
    '/reset',
    '/user/reset',
  ];

  // 自带整屏布局的页面：不渲染顶栏与页脚。
  // 微信相关页面由手机扫码打开，本身就是一整屏的卡片，套上站点头尾会把
  // 页面撑得比 100dvh 更高，从而出现多余的页面滚动条。
  const selfContainedPages = [
    '/agent-partner',
    '/code-plan',
    '/code-plan/rules',
    '/about',
    '/landing',
    '/payment/lakala/qrcode',
    '/userQuestion',
    '/cooperationApplication',
    '/wechat/login/confirm',
  ];
  // 操练场使用整屏 flex 布局，不能渲染页脚或外层滚动。
  // 否则打开文件选择框或滚动设置面板时，页面会被外层滚动带出空白。
  const isPlaygroundRoute = location.pathname === '/console/playground';
  const shouldHideFooter =
    cardProPages.includes(location.pathname) ||
    selfContainedPages.includes(location.pathname) ||
    isPlaygroundRoute;

  const shouldInnerPadding =
    location.pathname.includes('/console') &&
    !location.pathname.startsWith('/console/chat') &&
    location.pathname !== '/console/playground';

  const isConsoleRoute = location.pathname.startsWith('/console');
  const isDocsRoute =
    location.pathname === '/docs' || location.pathname.startsWith('/docs/');
  const showSider = isConsoleRoute && (!isMobile || drawerOpen);
  const authRoutesWithoutHeader = [
    '/login',
    '/register',
    '/reset',
    '/user/reset',
  ];
  const shouldShowHeader =
    location.pathname !== '/' &&
    !authRoutesWithoutHeader.includes(location.pathname) &&
    !selfContainedPages.includes(location.pathname);
  const shouldSplitConsoleLayout = isConsoleRoute && !isMobile;

  useEffect(() => {
    if (isMobile && drawerOpen && collapsed) {
      setCollapsed(false);
    }
  }, [isMobile, drawerOpen, collapsed, setCollapsed]);

  const loadUser = () => {
    const data = parseStoredUser(localStorage.getItem('user'));
    if (data) {
      userDispatch({ type: 'login', payload: data });
    }
  };

  const loadStatus = async () => {
    try {
      const [statusRes, webColorsRes] = await Promise.allSettled([
        API.get('/api/status'),
        API.get('/api/web_colors'),
      ]);
      if (webColorsRes.status === 'fulfilled') {
        const { primaryColor, secondaryColor, buttonTextColor } =
          extractThemeColors(webColorsRes.value);
        if (primaryColor || secondaryColor || buttonTextColor) {
          applyThemeColors(primaryColor, secondaryColor, buttonTextColor);
        }
      }
      if (statusRes.status !== 'fulfilled') {
        throw statusRes.reason;
      }
      const { success, data } = statusRes.value.data;
      if (success) {
        statusDispatch({ type: 'set', payload: data });
        setStatusData(data);
      } else {
        showError('Unable to connect to server');
      }
    } catch (error) {
      showError('Failed to load status');
    }
  };

  useEffect(() => {
    applyBranding();
    loadUser();
    loadStatus()
      .then(() => applyBranding())
      .catch(console.error);
    const savedLang = localStorage.getItem('i18nextLng');
    if (savedLang) {
      i18n.changeLanguage(savedLang);
    }
  }, [i18n]);

  if (shouldSplitConsoleLayout) {
    return (
      <Layout
        className='app-layout'
        style={{
          display: 'flex',
          flexDirection: 'row',
          overflow: 'hidden',
        }}
      >
        {showSider && (
          <Sider
            className='app-sider'
            style={{
              position: 'relative',
              left: 'auto',
              top: 0,
              zIndex: 2,
              border: 'none',
              paddingRight: '0',
              width: 'var(--sidebar-current-width)',
              flex: '0 0 var(--sidebar-current-width)',
              height: '100vh',
            }}
          >
            <SiderBar onNavigate={() => {}} />
          </Sider>
        )}
        <Layout
          style={{
            minWidth: 0,
            flex: '1 1 auto',
            display: 'flex',
            flexDirection: 'column',
            overflow: 'hidden',
          }}
        >
          {shouldShowHeader && (
            <Header
              style={{
                padding: 0,
                height: 'auto',
                lineHeight: 'normal',
                position: 'relative',
                width: '100%',
                top: 'auto',
                zIndex: 3,
                flex: '0 0 auto',
              }}
            >
              <HeaderBar
                onMobileMenuToggle={() => setDrawerOpen((prev) => !prev)}
                drawerOpen={drawerOpen}
              />
            </Header>
          )}
          <Content
            style={{
              flex: '1 1 auto',
              // 操练场内部自己滚动，外层必须隐藏 overflow。
              overflowY: isPlaygroundRoute
                ? 'hidden'
                : isDocsRoute
                  ? 'visible'
                  : 'auto',
              WebkitOverflowScrolling: 'touch',
              padding: shouldInnerPadding ? '24px' : '0',
              position: 'relative',
              minWidth: 0,
            }}
          >
            <div
              style={{
                minHeight: isPlaygroundRoute ? undefined : '100%',
                height: isPlaygroundRoute ? '100%' : undefined,
                overflow: isPlaygroundRoute ? 'hidden' : undefined,
                display: 'flex',
                flexDirection: 'column',
              }}
            >
              <div
                style={{
                  // 操练场撑满剩余高度；普通页面保持内容自然高度。
                  flex: isPlaygroundRoute ? '1 1 auto' : '1 0 auto',
                  height: isPlaygroundRoute ? '100%' : undefined,
                  // minHeight:0 允许子级滚动容器在 flex 中收缩。
                  // 去掉它会让设置面板把外层 main 撑高，重新出现底部空白。
                  minHeight: isPlaygroundRoute ? 0 : undefined,
                  overflow: isPlaygroundRoute ? 'hidden' : undefined,
                }}
              >
                <App />
              </div>
              {!shouldHideFooter && (
                <div
                  style={{
                    width: '100%',
                    marginTop: 'auto',
                  }}
                >
                  <FooterBar />
                </div>
              )}
            </div>
          </Content>
        </Layout>
        <ToastContainer />
        <SupportFab />
      </Layout>
    );
  }

  return (
    <Layout
      className='app-layout'
      style={{
        display: 'flex',
        flexDirection: 'column',
        overflow: isMobile ? 'visible' : 'hidden',
      }}
    >
      {shouldShowHeader && (
        <Header
          style={{
            padding: 0,
            height: 'auto',
            lineHeight: 'normal',
            position: 'fixed',
            width: '100%',
            left: 0,
            top: 0,
            zIndex: 100,
          }}
        >
          <HeaderBar
            onMobileMenuToggle={() => setDrawerOpen((prev) => !prev)}
            drawerOpen={drawerOpen}
          />
        </Header>
      )}
      <Layout
        style={{
          overflow: isMobile ? 'visible' : 'auto',
          display: 'flex',
          flexDirection: 'column',
        }}
      >
        {showSider && (
          <Sider
            className='app-sider'
            style={{
              position: 'fixed',
              left: 0,
              top: '64px',
              zIndex: 99,
              border: 'none',
              paddingRight: '0',
              width: 'var(--sidebar-current-width)',
            }}
          >
            <SiderBar
              onNavigate={() => {
                if (isMobile) setDrawerOpen(false);
              }}
            />
          </Sider>
        )}
        <Layout
          style={{
            marginLeft: isMobile
              ? '0'
              : showSider
                ? 'var(--sidebar-current-width)'
                : '0',
            flex: '1 1 auto',
            display: 'flex',
            flexDirection: 'column',
          }}
        >
          <Content
            style={{
              // 非分栏布局同样让操练场占满视口剩余高度。
              flex: isPlaygroundRoute ? '1 1 auto' : '1 0 auto',
              // 屏蔽外层滚动，避免打开文件选择框时页面被滚动。
              overflowY: isPlaygroundRoute
                ? 'hidden'
                : isMobile || isDocsRoute
                  ? 'visible'
                  : 'hidden',
              WebkitOverflowScrolling: 'touch',
              padding: shouldInnerPadding ? (isMobile ? '5px' : '24px') : '0',
              position: 'relative',
            }}
          >
            <div
              style={{
                minHeight: isPlaygroundRoute ? undefined : '100%',
                height: isPlaygroundRoute ? '100%' : undefined,
                overflow: isPlaygroundRoute ? 'hidden' : undefined,
                display: 'flex',
                flexDirection: 'column',
              }}
            >
              <div
                style={{
                  // 与分栏布局保持一致的高度约束。
                  flex: isPlaygroundRoute ? '1 1 auto' : '1 0 auto',
                  height: isPlaygroundRoute ? '100%' : undefined,
                  // 必须允许收缩，否则设置面板会把外层撑高。
                  minHeight: isPlaygroundRoute ? 0 : undefined,
                  overflow: isPlaygroundRoute ? 'hidden' : undefined,
                }}
              >
                <App />
              </div>
              {!shouldHideFooter && (
                <div
                  style={{
                    width: '100%',
                    marginTop: 'auto',
                  }}
                >
                  <FooterBar />
                </div>
              )}
            </div>
          </Content>
        </Layout>
      </Layout>
      <ToastContainer />
      <SupportFab />
    </Layout>
  );
};

export default PageLayout;
