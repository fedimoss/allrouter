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

import React, { lazy, Suspense, useContext, useMemo } from 'react';
import {
  Route,
  Routes,
  useLocation,
  useParams,
  useSearchParams,
} from 'react-router-dom';
import Loading from './components/common/ui/Loading';
import User from './pages/User';
import {
  AuthRedirect,
  PrivateRoute,
  ProviderPermissionRoute,
  AdminRoute,
  AdminOrPermissionRoute,
  isAdmin,
  hasUserPermission,
  getProviderId,
} from './helpers';
import LoginPage from './pages/Login';
import RegisterPage from './pages/Login/register';
import NotFound from './pages/NotFound';
import Forbidden from './pages/Forbidden';
import Setting from './pages/Setting';
import { StatusContext } from './context/Status';

import PasswordResetForm from './components/auth/PasswordResetForm';
import PasswordResetConfirm from './components/auth/PasswordResetConfirm';
import Channel from './pages/Channel';
import ChannelMonitor from './pages/ChannelMonitor';
import DouyinCard from './pages/DouyinCard';
import Token from './pages/Token';
import Redemption from './pages/Redemption';
import TopUp from './pages/TopUp';
import LakalaQRCode from './pages/LakalaQRCode';
import Log from './pages/Log';
import CallLog from './pages/CallLog';
import Chat from './pages/Chat';
import Chat2Link from './pages/Chat2Link';
import Midjourney from './pages/Midjourney';
import Pricing from './pages/Pricing';
import Task from './pages/Task';
import ModelPage from './pages/Model';
import ModelDeploymentPage from './pages/ModelDeployment';
import Provider from './pages/Provider';
import Playground from './pages/Playground';
import Subscription from './pages/Subscription';
import Oauth from './pages/Oauth';
import Invitation from './pages/Invitation';
import Exchange from './pages/Exchange';
import Billing from './pages/Billing';
import Operational from './pages/OperationalData';
import Reconciliation from './pages/Reconciliation';
import QuestionSurvey from './pages/QuestionSurvey';
import UserQuestion from './pages/QuestionSurvey/userQuestion';
import CooperationApplication from './pages/CooperationApplication';
import CertificationDocument from './pages/CertificationDocument';
import ProviderRewardPage from './pages/Provider/Reward';
import ProviderRewardReportPage from './pages/Provider/RewardReport';
import ProviderRedemptionPage from './pages/Provider/Redemption';
import ProviderProfitsPage from './pages/Provider/Profits';
import AdminProviderProfitsPage from './pages/Provider/AdminProfits';
import ProviderLogsPage from './pages/Provider/Logs';
import ProviderUsersPage from './pages/Provider/Users';
import ProviderWithdrawPage from './pages/Provider/Withdraw';
import ProviderSettingPage from './pages/Provider/Setting';
import LandingPage from './pages/LandingPage';
import CodePlan from './pages/CodePlan';
import CodePlanRules from './pages/CodePlan/RulesPage';
import WechatScan from './pages/WechatScan';
import WechatLoginConfirm from './pages/WechatLoginConfirm';
// 服务商私有订阅管理页（复用主站订阅组件，注入服务商接口）。
import ProviderSubscriptionPage from './pages/Provider/Subscription';
import OAuth2Callback from './components/auth/OAuth2Callback';
import PersonalSetting from './components/settings/PersonalSetting';
import Setup from './pages/Setup';
import SetupCheck from './components/layout/SetupCheck';

const HomeThemes = {
  default: lazy(() => import('./pages/Home')),
  style_a: lazy(() => import('./pages/Home/theme/pageTheme1')),
  style_b: lazy(() => import('./pages/Home/theme/pageTheme2')),
  style_c: lazy(() => import('./pages/Home/theme/pageTheme3')),
  style_easyinfer: lazy(() => import('./pages/Home/theme/pageTheme4')), // 针对easyinfer 的定制主题（不显示国外模型文案）
};

const getHomeThemeKey = (theme) => {
  if (theme && Object.prototype.hasOwnProperty.call(HomeThemes, theme)) {
    return theme;
  }
  return 'default';
};

const HomeRoute = () => {
  const [statusState] = useContext(StatusContext);
  const statusLoaded = statusState?.status !== undefined;
  const themeKey = getHomeThemeKey(
    statusState?.status?.provider_config?.home_page_theme ||
      statusState?.status?.home_page_theme,
  );
  console.log('Home theme key:', themeKey);
  const HomeComp = HomeThemes[themeKey];

  if (!statusLoaded) {
    return <Loading />;
  }

  return (
    <Suspense fallback={<Loading />}>
      <HomeComp />
    </Suspense>
  );
};

// 服务商利润路由：管理员查看全站汇总，服务商（或 URL 携带 provider_id 时）查看自己的利润明细
const ProviderProfitsRoute = () => {
  const [searchParams] = useSearchParams();
  const providerId = Number(searchParams.get('provider_id') || 0);
  // 被授予 providerProfits 模块权限的主站普通用户与管理员一样查看全站汇总
  const adminView =
    getProviderId() === 0 &&
    (isAdmin() || hasUserPermission('providerProfits')) &&
    providerId <= 0;
  return adminView ? <AdminProviderProfitsPage /> : <ProviderProfitsPage />;
};
const Dashboard = lazy(() => import('./pages/Dashboard'));
const About = lazy(() => import('./pages/About'));
const AgentPartner = lazy(() => import('./pages/AgentPartner'));
const UserAgreement = lazy(() => import('./pages/UserAgreement/index_new'));
const PrivacyPolicy = lazy(() => import('./pages/PrivacyPolicy/index_new'));
const ServiceClause = lazy(() => import('./pages/serviceClause'));
const Docs = lazy(() => import('./pages/Docs'));

function DynamicOAuth2Callback() {
  const { provider } = useParams();
  return <OAuth2Callback type={provider} />;
}

function App() {
  const location = useLocation();
  const [statusState] = useContext(StatusContext);

  // 获取模型广场权限配置
  const pricingRequireAuth = useMemo(() => {
    const headerNavModulesConfig = statusState?.status?.HeaderNavModules;
    if (headerNavModulesConfig) {
      try {
        const modules = JSON.parse(headerNavModulesConfig);

        // 处理向后兼容性：如果pricing是boolean，默认不需要登录
        if (typeof modules.pricing === 'boolean') {
          return false; // 默认不需要登录鉴权
        }

        // 如果是对象格式，使用requireAuth配置
        return modules.pricing?.requireAuth === true;
      } catch (error) {
        console.error('解析顶栏模块配置失败:', error);
        return false; // 默认不需要登录
      }
    }
    return false; // 默认不需要登录
  }, [statusState?.status?.HeaderNavModules]);

  return (
    <SetupCheck>
      <Routes>
        <Route
          path='/docs'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <Docs />
            </Suspense>
          }
        />
        <Route path='/' element={<HomeRoute />} />
        <Route path='/userQuestion' element={<UserQuestion />} />
        <Route path='/cooperationApplication' element={<CooperationApplication />} />
        <Route
          path='/setup'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <Setup />
            </Suspense>
          }
        />
        <Route path='/forbidden' element={<Forbidden />} />
        <Route
          path='/console/models'
          element={
            <AdminOrPermissionRoute module='models'>
              <ModelPage />
            </AdminOrPermissionRoute>
          }
        />
        <Route
          path='/console/deployment'
          element={
            <AdminOrPermissionRoute module='deployment'>
              <ModelDeploymentPage />
            </AdminOrPermissionRoute>
          }
        />
        <Route
          path='/console/call-log'
          element={
            <AdminOrPermissionRoute module='callLog'>
              <CallLog />
            </AdminOrPermissionRoute>
          }
        />
        <Route
          path='/console/provider'
          element={
            <ProviderPermissionRoute module='provider'>
              <Provider />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/reward'
          element={
            <ProviderPermissionRoute module='providerReward' allowAdmin={false}>
              <ProviderRewardPage />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/reward-report'
          element={
            <ProviderPermissionRoute
              module='providerRewardReport'
              allowAdmin={false}
            >
              <ProviderRewardReportPage />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/redemption'
          element={
            <ProviderPermissionRoute
              module='providerRedemption'
              allowAdmin={false}
            >
              <ProviderRedemptionPage />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/logs'
          element={
            <ProviderPermissionRoute module='providerLogs' allowAdmin={false}>
              <ProviderLogsPage />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/profits'
          element={
            <ProviderPermissionRoute module='providerProfits'>
              <ProviderProfitsRoute />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/users'
          element={
            <ProviderPermissionRoute ownerOnly>
              <ProviderUsersPage />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/subscription'
          element={
            // 服务商控制台-订阅管理页路由，本次"服务商私有订阅"特性新增。
            // 复用主站 SubscriptionsPage，由 ProviderSubscriptionPage 注入服务商接口地址。
            <ProviderPermissionRoute
              module='providerSubscription'
              allowAdmin={false}
            >
              <ProviderSubscriptionPage />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/withdraw'
          element={
            <ProviderPermissionRoute module='providerWithdraw'>
              <ProviderWithdrawPage />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/questionSurvey'
          element={
            <ProviderPermissionRoute module='providerQuestionSurvey'>
              <QuestionSurvey />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/operational'
          element={
            <ProviderPermissionRoute module='providerOperational'>
              <Operational />
            </ProviderPermissionRoute>
          }
        />
        <Route
          path='/console/provider/billing'
          element={
            // 与运营数据同款模式：同一 Billing 组件，站长/分站被授权成员看本站账单
            <PrivateRoute>
              <Billing />
            </PrivateRoute>
          }
        />
        <Route
          path='/console/provider/setting'
          element={
            <ProviderPermissionRoute ownerOnly>
              <ProviderSettingPage />
            </ProviderPermissionRoute>
          }
        />
        <Route path='/landing' element={<LandingPage />} />
         <Route path='/wechat/scan' element={<WechatScan />} />
        <Route
          path='/wechat/login/confirm'
          element={<WechatLoginConfirm />}
        />
        <Route
          path='/console/subscription'
          element={
            <AdminOrPermissionRoute module='subscription'>
              <Subscription />
            </AdminOrPermissionRoute>
          }
        />
        <Route
          path='/console/channel'
          element={
            <AdminOrPermissionRoute module='channel'>
              <Channel />
            </AdminOrPermissionRoute>
          }
        />
        <Route
          path='/console/channel-monitor'
          element={
            <AdminRoute>
              <ChannelMonitor />
            </AdminRoute>
          }
        />
        <Route
          path='/console/douyinCard'
          element={
            <AdminRoute>
              <DouyinCard />
            </AdminRoute>
          }
        />
        <Route
          path='/console/token'
          element={
            <PrivateRoute>
              <Token />
            </PrivateRoute>
          }
        />
        <Route
          path='/console/playground'
          element={
            <PrivateRoute>
              <Playground />
            </PrivateRoute>
          }
        />
        <Route
          path='/console/redemption'
          element={
            <AdminOrPermissionRoute module='redemption'>
              <Redemption />
            </AdminOrPermissionRoute>
          }
        />
        <Route
          path='/console/questionSurvey'
          element={
            <AdminOrPermissionRoute module='questionSurvey'>
              <QuestionSurvey />
            </AdminOrPermissionRoute>
          }
        />
        <Route
          path='/console/billing'
          element={
            <PrivateRoute>
              <Billing />
            </PrivateRoute>
          }
        />
        <Route
          path='/console/operational'
          element={
            <PrivateRoute>
              <Operational />
            </PrivateRoute>
          }
        />
        <Route
          path='/console/reconciliation'
          element={
            <PrivateRoute>
              <Reconciliation />
            </PrivateRoute>
          }
        />
        <Route
          path='/console/user'
          element={
            <AdminOrPermissionRoute module='user'>
              <User />
            </AdminOrPermissionRoute>
          }
        />
        <Route
          path='/user/reset'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <PasswordResetConfirm />
            </Suspense>
          }
        />
        <Route
          path='/login'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <AuthRedirect>
                <LoginPage />
              </AuthRedirect>
            </Suspense>
          }
        />
        <Route
          path='/register'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <AuthRedirect>
                <RegisterPage />
              </AuthRedirect>
            </Suspense>
          }
        />
        <Route
          path='/reset'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <PasswordResetForm />
            </Suspense>
          }
        />
        <Route
          path='/oauth/github'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <OAuth2Callback type='github'></OAuth2Callback>
            </Suspense>
          }
        />
        <Route
          path='/oauth/discord'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <OAuth2Callback type='discord'></OAuth2Callback>
            </Suspense>
          }
        />
        <Route
          path='/console/oauth'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Oauth />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/console/invitation'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Invitation />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/console/exchange'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Exchange />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/oauth/oidc'
          element={
            <Suspense fallback={<Loading></Loading>}>
              <OAuth2Callback type='oidc'></OAuth2Callback>
            </Suspense>
          }
        />
        <Route
          path='/oauth/linuxdo'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <OAuth2Callback type='linuxdo'></OAuth2Callback>
            </Suspense>
          }
        />
        <Route
          path='/oauth/:provider'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <DynamicOAuth2Callback />
            </Suspense>
          }
        />
        <Route
          path='/console/certification'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <CertificationDocument />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/console/setting'
          element={
            <AdminRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Setting />
              </Suspense>
            </AdminRoute>
          }
        />
        <Route
          path='/console/personal'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <PersonalSetting />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/console/topup'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <TopUp />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/payment/lakala/qrcode'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <LakalaQRCode />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/console/log'
          element={
            <PrivateRoute>
              <Log />
            </PrivateRoute>
          }
        />
        <Route
          path='/console'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Dashboard />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/console/midjourney'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Midjourney />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/console/task'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Task />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route
          path='/pricing'
          element={
            pricingRequireAuth ? (
              <PrivateRoute>
                <Suspense
                  fallback={<Loading></Loading>}
                  key={location.pathname}
                >
                  <Pricing />
                </Suspense>
              </PrivateRoute>
            ) : (
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Pricing />
              </Suspense>
            )
          }
        />
        <Route
          path='/agent-partner'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <AgentPartner />
            </Suspense>
          }
        />
        <Route
          path='/about'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <About />
            </Suspense>
          }
        />
        <Route
          path='/code-plan/rules'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <CodePlanRules />
            </Suspense>
          }
        />
        <Route
          path='/code-plan'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <CodePlan />
            </Suspense>
          }
        />
        <Route
          path='/user-agreement'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <UserAgreement />
            </Suspense>
          }
        />
        <Route
          path='/privacy-policy'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <PrivacyPolicy />
            </Suspense>
          }
        />

        <Route
          path='/service-clause'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <ServiceClause />
            </Suspense>
          }
        />

        <Route
          path='/console/chat/:id?'
          element={
            <Suspense fallback={<Loading></Loading>} key={location.pathname}>
              <Chat />
            </Suspense>
          }
        />
        {/* 方便使用chat2link直接跳转聊天... */}
        <Route
          path='/chat2link'
          element={
            <PrivateRoute>
              <Suspense fallback={<Loading></Loading>} key={location.pathname}>
                <Chat2Link />
              </Suspense>
            </PrivateRoute>
          }
        />
        <Route path='*' element={<NotFound />} />
      </Routes>
    </SetupCheck>
  );
}

export default App;
