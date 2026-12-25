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

import React, { useContext, useEffect, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Col,
  Form,
  Row,
  Modal,
  Space,
  Card,
  Upload,
  Table,
  Tag,
  Input,
  TextArea,
} from '@douyinfe/semi-ui';
import { IconUpload, IconPlus } from '@douyinfe/semi-icons';
import {
  API,
  applyThemeColors,
  extractThemeColors,
  showError,
  showSuccess,
  timestamp2string,
  SUPPORT_QRCODE_MAX_COUNT,
} from '../../helpers';
import { marked } from 'marked';
import { useTranslation } from 'react-i18next';
import { StatusContext } from '../../context/Status';
import Text from '@douyinfe/semi-ui/lib/es/typography/text';

const LEGAL_USER_AGREEMENT_KEY = 'legal.user_agreement';
const LEGAL_PRIVACY_POLICY_KEY = 'legal.privacy_policy';
const NOTICE_CHINESE_KEY = 'Notice'; // 中文公告配置项 key（与后端 model.NoticeOptionKey 对应）
const NOTICE_ENGLISH_KEY = 'NoticeEn'; // 英文公告配置项 key（与后端 model.NoticeEnglishOptionKey 对应）
const NOTICE_SHOW_TO_PROVIDERS_KEY = 'NoticeShowToProviders';
const HOME_PAGE_THEME_OPTIONS = [
  { label: '默认', value: 'default' },
  { label: '风格一', value: 'style_a' },
  { label: '风格二', value: 'style_c' },
  { label: '风格四', value: 'style_easyinfer' },

];

// 解析单个渠道的二维码列表：qrcodeValue 为后端存储原值
// （新格式 JSON 数组字符串，或旧格式单 URL——旧格式仅保留图片，描述已废弃）。
export const parseSupportQrcodeList = (qrcodeValue) => {
  const trimmed = String(qrcodeValue || '').trim();
  if (!trimmed) return [];
  if (trimmed.startsWith('[')) {
    try {
      const parsed = JSON.parse(trimmed);
      if (Array.isArray(parsed)) {
        return parsed
          .filter((item) => item && (item.url || item.desc))
          .slice(0, SUPPORT_QRCODE_MAX_COUNT);
      }
    } catch {
      // 损坏数据：回退旧格式处理
    }
  }
  return [{ url: trimmed, desc: '' }];
};

const OtherSetting = () => {
  const { t } = useTranslation();
  let [inputs, setInputs] = useState({
    [NOTICE_CHINESE_KEY]: '',
    [NOTICE_ENGLISH_KEY]: '',
    [NOTICE_SHOW_TO_PROVIDERS_KEY]: true,
    [LEGAL_USER_AGREEMENT_KEY]: '',
    [LEGAL_PRIVACY_POLICY_KEY]: '',
    SystemName: '',
    Logo: '',
    WebPrimaryColor: '#09FEF7',
    WebSecondaryColor: '#BAFF29',
    WebButtonTextColor: '#FFFFFF',
    Footer: '',
    About: '',
    HomePageTheme: 'default',
    HomePageContent: '',
    // 客服二维码存储原值（JSON 数组或旧格式单 URL），仅用于解析出 supportLists
    WechatSupport: '',
    QQSupportQrcode: '',
    TelegramSupport: '',
  });
  let [loading, setLoading] = useState(false);
  const [showUpdateModal, setShowUpdateModal] = useState(false);
  const [statusState, statusDispatch] = useContext(StatusContext);
  const [updateData, setUpdateData] = useState({
    tag_name: '',
    content: '',
  });

  const updateOption = async (key, value) => {
    setLoading(true);
    const res = await API.put('/api/option/', {
      key,
      value,
    });
    const { success, message } = res.data;
    if (success) {
      setInputs((inputs) => ({ ...inputs, [key]: value }));
    } else {
      showError(message);
    }
    setLoading(false);
  };

  const [loadingInput, setLoadingInput] = useState({
    [NOTICE_CHINESE_KEY]: false,
    [NOTICE_SHOW_TO_PROVIDERS_KEY]: false,
    [LEGAL_USER_AGREEMENT_KEY]: false,
    [LEGAL_PRIVACY_POLICY_KEY]: false,
    SystemName: false,
    Logo: false,
    WebColors: false,
    HomePageTheme: false,
    HomePageContent: false,
    About: false,
    Footer: false,
    CheckUpdate: false,
    LogoUpload: false,
    WeChatQRCodeUpload: false,
    TelegramQRCodeUpload: false,
    QQQRCodeUpload: false,
    WebSupport: false,
  });
  const [versionLogs, setVersionLogs] = useState([]);
  const [versionLogModalVisible, setVersionLogModalVisible] = useState(false);
  const [editingVersionLog, setEditingVersionLog] = useState(null);
  const [versionLogForm, setVersionLogForm] = useState({
    version: '',
    log: '',
  });
  const [versionLogLoading, setVersionLogLoading] = useState(false);
  const [versionLogSubmitting, setVersionLogSubmitting] = useState(false);

  // 客服三渠道多二维码列表：{ wechat: [{url,desc}], telegram: [...], qq: [...] }
  const [supportLists, setSupportLists] = useState({
    wechat: [],
    telegram: [],
    qq: [],
  });
  // 每渠道每个上传位的上传中状态：{ wechat: [bool,bool,bool,bool], ... }
  const [supportUploading, setSupportUploading] = useState({
    wechat: [false, false, false, false],
    telegram: [false, false, false, false],
    qq: [false, false, false, false],
  });

  const fetchVersionLogs = async () => {
    setVersionLogLoading(true);
    try {
      const res = await API.get('/api/option/get_version_log');
      const { success, message, data } = res.data;
      if (success) {
        setVersionLogs(data || []);
      } else {
        showError(message || t('获取版本日志失败'));
      }
    } catch (error) {
      showError(t('获取版本日志失败'));
    } finally {
      setVersionLogLoading(false);
    }
  };

  const handleAddVersionLog = () => {
    setEditingVersionLog(null);
    setVersionLogForm({ version: '', log: '' });
    setVersionLogModalVisible(true);
  };

  const handleEditVersionLog = async (record) => {
    try {
      const res = await API.get(`/api/option/get_version_log/${record.id}`);
      const { success, message, data } = res.data;
      if (success && data) {
        setEditingVersionLog(data);
        setVersionLogForm({ version: data.version, log: data.log });
        setVersionLogModalVisible(true);
      } else {
        showError(message || t('获取版本日志失败'));
      }
    } catch (error) {
      showError(t('获取版本日志失败'));
    }
  };

  const handleDeleteVersionLog = async (id) => {
    try {
      const res = await API.delete(`/api/option/delete_version_log/${id}`);
      const { success, message } = res.data;
      if (success) {
        showSuccess(t('删除成功'));
        fetchVersionLogs();
      } else {
        showError(message || t('删除失败'));
      }
    } catch (error) {
      showError(t('删除失败'));
    }
  };

  const handleSubmitVersionLog = async () => {
    if (!versionLogForm.version.trim()) {
      showError(t('请输入版本号'));
      return;
    }
    setVersionLogSubmitting(true);
    try {
      let res;
      if (editingVersionLog) {
        res = await API.put(
          `/api/option/update_version_log/${editingVersionLog.id}`,
          versionLogForm,
        );
      } else {
        res = await API.post('/api/option/add_version_log', versionLogForm);
      }
      const { success, message } = res.data;
      if (success) {
        showSuccess(editingVersionLog ? t('更新成功') : t('添加成功'));
        setVersionLogModalVisible(false);
        fetchVersionLogs();
      } else {
        showError(message || t('操作失败'));
      }
    } catch (error) {
      showError(t('操作失败'));
    } finally {
      setVersionLogSubmitting(false);
    }
  };

  const handleInputChange = async (value, e) => {
    const name = e.target.id;
    setInputs((inputs) => ({ ...inputs, [name]: value }));
  };

  const getColorInputValue = (value) => {
    if (typeof value !== 'string') {
      return '#000000';
    }
    const color = value.trim();
    if (/^#[0-9a-fA-F]{6}$/.test(color)) {
      return color;
    }
    if (/^#[0-9a-fA-F]{3}$/.test(color)) {
      return `#${color
        .slice(1)
        .split('')
        .map((char) => char + char)
        .join('')}`;
    }
    return '#000000';
  };

  const handleColorPickerChange = (key, value) => {
    setInputs((inputs) => ({ ...inputs, [key]: value }));
    formAPIPersonalization.current?.setValue?.(key, value);
  };

  const getLogoUploadPath = (data) => {
    let path = '';
    if (typeof data === 'string') {
      path = data;
    } else {
      path =
        data?.url ||
        data?.path ||
        data?.logo ||
        data?.file_path ||
        data?.filePath ||
        '';
    }
    if (!path || /^https?:\/\//i.test(path)) {
      return path;
    }
    return `${window.location.origin}${path.startsWith('/') ? path : `/${path}`}`;
  };

  const handleLogoUpload = async ({
    file,
    fileInstance,
    onSuccess,
    onError,
  }) => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        LogoUpload: true,
      }));
      const uploadFile = fileInstance || file?.fileInstance;
      if (!uploadFile) {
        throw new Error(t('请选择图片'));
      }
      const formData = new FormData();
      formData.append('logo', uploadFile);
      const res = await API.post('/api/option/web_logo', formData, {
        headers: {
          'Content-Type': 'multipart/form-data',
        },
      });
      const { success, message, data } = res.data || {};
      if (!success) {
        throw new Error(message || t('Logo 上传失败'));
      }
      const logoPath = getLogoUploadPath(data);
      if (!logoPath) {
        throw new Error(t('Logo 上传返回地址无效'));
      }
      setInputs((inputs) => ({ ...inputs, Logo: logoPath }));
      formAPIPersonalization.current?.setValue?.('Logo', logoPath);
      showSuccess(t('Logo 上传成功'));
      onSuccess?.(data || {});
    } catch (error) {
      showError(error?.message || t('Logo 上传失败'));
      onError?.({ status: 500 }, error);
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        LogoUpload: false,
      }));
    }
  };

  // 通用设置
  const formAPISettingGeneral = useRef();
  // 通用设置 - 公告：一次性并发提交中文与英文两份公告
  const submitNotice = async () => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        [NOTICE_CHINESE_KEY]: true,
      }));
      // 并发保存中文、英文公告；任一请求失败则整体抛错并提示失败
      const results = await Promise.all([
        API.put('/api/option/', {
          key: NOTICE_CHINESE_KEY,
          value: inputs[NOTICE_CHINESE_KEY],
        }),
        API.put('/api/option/', {
          key: NOTICE_ENGLISH_KEY,
          value: inputs[NOTICE_ENGLISH_KEY],
        }),
      ]);
      const failedResult = results.find((res) => !res.data.success);
      if (failedResult) {
        throw new Error(failedResult.data.message || t('公告更新失败'));
      }
      showSuccess(t('公告已更新'));
    } catch (error) {
      console.error(t('公告更新失败'), error);
      showError(error.message || t('公告更新失败'));
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        [NOTICE_CHINESE_KEY]: false,
      }));
    }
  };

  const updateNoticeProviderVisibility = async (checked) => {
    const previousValue = inputs[NOTICE_SHOW_TO_PROVIDERS_KEY];
    setLoadingInput((loadingInput) => ({
      ...loadingInput,
      [NOTICE_SHOW_TO_PROVIDERS_KEY]: true,
    }));

    try {
      const res = await API.put('/api/option/', {
        key: NOTICE_SHOW_TO_PROVIDERS_KEY,
        value: checked,
      });
      const { success, message } = res.data;
      if (!success) {
        showError(message);
        formAPISettingGeneral.current?.setValue(
          NOTICE_SHOW_TO_PROVIDERS_KEY,
          previousValue,
        );
        return;
      }

      setInputs((inputs) => ({
        ...inputs,
        [NOTICE_SHOW_TO_PROVIDERS_KEY]: checked,
      }));
      showSuccess(t('设置已保存'));
    } catch (error) {
      formAPISettingGeneral.current?.setValue(
        NOTICE_SHOW_TO_PROVIDERS_KEY,
        previousValue,
      );
      showError(error.message || t('公告更新失败'));
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        [NOTICE_SHOW_TO_PROVIDERS_KEY]: false,
      }));
    }
  };

  // 通用设置 - UserAgreement
  const submitUserAgreement = async () => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        [LEGAL_USER_AGREEMENT_KEY]: true,
      }));
      await updateOption(
        LEGAL_USER_AGREEMENT_KEY,
        inputs[LEGAL_USER_AGREEMENT_KEY],
      );
      showSuccess(t('用户协议已更新'));
    } catch (error) {
      console.error(t('用户协议更新失败'), error);
      showError(t('用户协议更新失败'));
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        [LEGAL_USER_AGREEMENT_KEY]: false,
      }));
    }
  };
  // 通用设置 - PrivacyPolicy
  const submitPrivacyPolicy = async () => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        [LEGAL_PRIVACY_POLICY_KEY]: true,
      }));
      await updateOption(
        LEGAL_PRIVACY_POLICY_KEY,
        inputs[LEGAL_PRIVACY_POLICY_KEY],
      );
      showSuccess(t('隐私政策已更新'));
    } catch (error) {
      console.error(t('隐私政策更新失败'), error);
      showError(t('隐私政策更新失败'));
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        [LEGAL_PRIVACY_POLICY_KEY]: false,
      }));
    }
  };
  // 个性化设置
  const formAPIPersonalization = useRef();
  // 客服设置
  const formAPIWebSupport = useRef();
  //  个性化设置 - SystemName
  const submitSystemName = async () => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        SystemName: true,
      }));
      await updateOption('SystemName', inputs.SystemName);
      showSuccess(t('系统名称已更新'));
    } catch (error) {
      console.error(t('系统名称更新失败'), error);
      showError(t('系统名称更新失败'));
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        SystemName: false,
      }));
    }
  };

  // 个性化设置 - Logo
  const submitLogo = async () => {
    try {
      setLoadingInput((loadingInput) => ({ ...loadingInput, Logo: true }));
      await updateOption('Logo', inputs.Logo);
      showSuccess('Logo 已更新');
    } catch (error) {
      console.error('Logo 更新失败', error);
      showError('Logo 更新失败');
    } finally {
      setLoadingInput((loadingInput) => ({ ...loadingInput, Logo: false }));
    }
  };
  // 个性化设置 - 主题色
  const submitWebColors = async () => {
    try {
      setLoadingInput((loadingInput) => ({ ...loadingInput, WebColors: true }));
      const res = await API.post('/api/option/web_colors', {
        primary_color: inputs.WebPrimaryColor || '',
        secondary_color: inputs.WebSecondaryColor || '',
        button_text_color: inputs.WebButtonTextColor || '',
      });
      const { success, message } = res.data || {};
      if (success) {
        applyThemeColors(
          inputs.WebPrimaryColor,
          inputs.WebSecondaryColor,
          inputs.WebButtonTextColor,
        );
        showSuccess(t('主题色设置已更新'));
      } else {
        showError(message || t('主题色设置更新失败'));
      }
    } catch (error) {
      console.error(t('主题色设置更新失败'), error);
      showError(t('主题色设置更新失败'));
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        WebColors: false,
      }));
    }
  };
  // 个性化设置 - 首页主题
  const submitHomePageTheme = async () => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        HomePageTheme: true,
      }));
      await updateOption('HomePageTheme', inputs.HomePageTheme || 'default');
      showSuccess(t('首页主题已更新'));
    } catch (error) {
      console.error(t('首页主题更新失败'), error);
      showError(t('首页主题更新失败'));
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        HomePageTheme: false,
      }));
    }
  };

  // 个性化设置 - 首页内容
  const submitOption = async (key) => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        HomePageContent: true,
      }));
      await updateOption(key, inputs[key]);
      showSuccess('首页内容已更新');
    } catch (error) {
      console.error('首页内容更新失败', error);
      showError('首页内容更新失败');
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        HomePageContent: false,
      }));
    }
  };
  // 个性化设置 - 关于
  const submitAbout = async () => {
    try {
      setLoadingInput((loadingInput) => ({ ...loadingInput, About: true }));
      await updateOption('About', inputs.About);
      showSuccess('关于内容已更新');
    } catch (error) {
      console.error('关于内容更新失败', error);
      showError('关于内容更新失败');
    } finally {
      setLoadingInput((loadingInput) => ({ ...loadingInput, About: false }));
    }
  };
  // 个性化设置 - 页脚
  const submitFooter = async () => {
    try {
      setLoadingInput((loadingInput) => ({ ...loadingInput, Footer: true }));
      await updateOption('Footer', inputs.Footer);
      showSuccess('页脚内容已更新');
    } catch (error) {
      console.error('页脚内容更新失败', error);
      showError('页脚内容更新失败');
    } finally {
      setLoadingInput((loadingInput) => ({ ...loadingInput, Footer: false }));
    }
  };

  // 客服二维码上传（通用）：channel 为 supportChannels 配置，index 为该渠道的上传位序号。
  // 上传成功后回写 supportLists 对应槽位的 url。
  const handleSupportQrcodeUpload =
    (channel, index) =>
    async ({ file, fileInstance, onSuccess, onError }) => {
      try {
        setSupportUploading((prev) => ({
          ...prev,
          [channel.key]: prev[channel.key].map((v, i) =>
            i === index ? true : v,
          ),
        }));
        const uploadFile = fileInstance || file?.fileInstance;
        if (!uploadFile) {
          throw new Error(t('请选择图片'));
        }
        const formData = new FormData();
        formData.append(channel.formDataName, uploadFile);
        const res = await API.post(channel.endpoint, formData, {
          headers: {
            'Content-Type': 'multipart/form-data',
          },
        });
        const { success, message, data } = res.data || {};
        if (!success) {
          throw new Error(message || t(channel.errorKey));
        }
        const qrcodePath = getLogoUploadPath(data);
        if (!qrcodePath) {
          throw new Error(t(channel.invalidKey));
        }
        setSupportLists((prev) => {
          const list = [...prev[channel.key]];
          const current = list[index] || { url: '', desc: '' };
          list[index] = { ...current, url: qrcodePath };
          return { ...prev, [channel.key]: list };
        });
        showSuccess(t(channel.successKey));
        onSuccess?.(data || {});
      } catch (error) {
        showError(error?.message || t(channel.errorKey));
        onError?.({ status: 500 }, error);
      } finally {
        setSupportUploading((prev) => ({
          ...prev,
          [channel.key]: prev[channel.key].map((v, i) =>
            i === index ? false : v,
          ),
        }));
      }
    };

  // 更新某渠道某槽位的描述文本
  const handleSupportDescChange = (channelKey, index, desc) => {
    setSupportLists((prev) => {
      const list = [...prev[channelKey]];
      const current = list[index] || { url: '', desc: '' };
      list[index] = { ...current, desc };
      return { ...prev, [channelKey]: list };
    });
  };

  // 清空某渠道某槽位（删除二维码 + 描述）
  const clearSupportSlot = (channelKey, index) => {
    setSupportLists((prev) => {
      const list = [...prev[channelKey]];
      list[index] = { url: '', desc: '' };
      // 全空时重置为空数组，避免残留空槽位被保存
      if (list.every((item) => !item || (!item.url && !item.desc))) {
        return { ...prev, [channelKey]: [] };
      }
      return { ...prev, [channelKey]: list };
    });
  };

  const submitWebSupport = async () => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        WebSupport: true,
      }));
      // 统一清洗：过滤空槽位、截断至最大数量
      const cleanList = (list) =>
        (list || [])
          .filter((item) => item && (item.url || item.desc))
          .slice(0, SUPPORT_QRCODE_MAX_COUNT);
      const res = await API.post('/api/option/web_support', {
        wechat_support_list: cleanList(supportLists.wechat),
        qq_support_list: cleanList(supportLists.qq),
        telegram_support_list: cleanList(supportLists.telegram),
      });
      const { success, message } = res.data || {};
      if (success) {
        showSuccess(t('客服设置已更新'));
      } else {
        showError(message || t('客服设置更新失败'));
      }
    } catch (error) {
      console.error(t('客服设置更新失败'), error);
      showError(error?.message || t('客服设置更新失败'));
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        WebSupport: false,
      }));
    }
  };

  const checkUpdate = async () => {
    try {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        CheckUpdate: true,
      }));
      // Use a CORS proxy to avoid direct cross-origin requests to GitHub API
      // Option 1: Use a public CORS proxy service
      // const proxyUrl = 'https://cors-anywhere.herokuapp.com/';
      // const res = await API.get(
      //   `${proxyUrl}https://api.github.com/repos/Calcium-Ion/new-api/releases/latest`,
      // );

      // Option 2: Use the JSON proxy approach which often works better with GitHub API
      const res = await fetch(
        'https://api.github.com/repos/Calcium-Ion/new-api/releases/latest',
        {
          headers: {
            Accept: 'application/json',
            'Content-Type': 'application/json',
            // Adding User-Agent which is often required by GitHub API
            'User-Agent': 'new-api-update-checker',
          },
        },
      ).then((response) => response.json());

      // Option 3: Use a local proxy endpoint
      // Create a cached version of the response to avoid frequent GitHub API calls
      // const res = await API.get('/api/status/github-latest-release');

      const { tag_name, body } = res;
      if (tag_name === statusState?.status?.version) {
        showSuccess(`已是最新版本：${tag_name}`);
      } else {
        setUpdateData({
          tag_name: tag_name,
          content: marked.parse(body),
        });
        setShowUpdateModal(true);
      }
    } catch (error) {
      console.error('Failed to check for updates:', error);
      showError('检查更新失败，请稍后再试');
    } finally {
      setLoadingInput((loadingInput) => ({
        ...loadingInput,
        CheckUpdate: false,
      }));
    }
  };
  const getOptions = async () => {
    const [optionResult, webColorsResult] = await Promise.allSettled([
      API.get('/api/option/'),
      API.get('/api/web_colors'),
    ]);
    if (optionResult.status !== 'fulfilled') {
      showError(t('获取设置失败'));
      return;
    }
    const { success, message, data } = optionResult.value.data;
    if (success) {
      let newInputs = { ...inputs };
      data.forEach((item) => {
        if (item.key in inputs) {
          newInputs[item.key] =
            item.key === NOTICE_SHOW_TO_PROVIDERS_KEY
              ? item.value === 'true'
              : item.value;
        }
      });
      if (webColorsResult.status === 'fulfilled') {
        const { primaryColor, secondaryColor, buttonTextColor } =
          extractThemeColors(webColorsResult.value);
        if (primaryColor) {
          newInputs.WebPrimaryColor = primaryColor;
        }
        if (secondaryColor) {
          newInputs.WebSecondaryColor = secondaryColor;
        }
        if (buttonTextColor) {
          newInputs.WebButtonTextColor = buttonTextColor;
        }
        if (primaryColor || secondaryColor || buttonTextColor) {
          applyThemeColors(
            newInputs.WebPrimaryColor,
            newInputs.WebSecondaryColor,
            newInputs.WebButtonTextColor,
          );
        }
      }
      setInputs(newInputs);
      formAPISettingGeneral.current.setValues(newInputs);
      formAPIPersonalization.current.setValues(newInputs);
      formAPIWebSupport.current?.setValues(newInputs);
      // 解析三渠道多二维码列表（新格式 JSON 数组 / 旧格式单 URL 兼容）
      setSupportLists({
        wechat: parseSupportQrcodeList(newInputs.WechatSupport),
        telegram: parseSupportQrcodeList(newInputs.TelegramSupport),
        qq: parseSupportQrcodeList(newInputs.QQSupportQrcode),
      });
    } else {
      showError(message);
    }
  };

  useEffect(() => {
    getOptions();
    fetchVersionLogs();
  }, []);

  // Function to open GitHub release page
  const openGitHubRelease = () => {
    window.open(
      `https://github.com/Calcium-Ion/new-api/releases/tag/${updateData.tag_name}`,
      '_blank',
    );
  };

  const getStartTimeString = () => {
    const timestamp = statusState?.status?.start_time;
    return statusState.status ? timestamp2string(timestamp) : '';
  };

  // 客服渠道多二维码槽位渲染：每渠道最多 4 位，一行并排 4 个竖单元——
  // 「二维码 N + 删除」标签行 + 118px 上传/预览方块 + 下方窄描述输入。
  // 空槽位虚线占位，中间删除产生的洞也渲染，保持位次稳定。
  const renderQrcodeDropzone = (channel) => {
    const list = supportLists[channel.key] || [];
    const slots = Array.from(
      { length: SUPPORT_QRCODE_MAX_COUNT },
      (_, i) => list[i] || { url: '', desc: '' },
    );
    return (
      <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap' }}>
        {slots.map((slot, index) => {
          const uploading = supportUploading[channel.key]?.[index];
          const hasContent = !!(slot.url || slot.desc);
          return (
            <div
              key={`${channel.key}-${index}`}
              style={{
                width: 118,
                display: 'flex',
                flexDirection: 'column',
                gap: 6,
              }}
            >
              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                }}
              >
                <span
                  style={{ fontSize: 12, color: 'var(--semi-color-text-2)' }}
                >
                  {t('二维码 {{index}}', { index: index + 1 })}
                </span>
                {hasContent ? (
                  <button
                    onClick={() => clearSupportSlot(channel.key, index)}
                    style={{
                      border: 'none',
                      background: 'transparent',
                      color: 'var(--semi-color-danger)',
                      fontSize: 12,
                      cursor: 'pointer',
                      padding: 0,
                    }}
                  >
                    {t('删除')}
                  </button>
                ) : null}
              </div>
              <Upload
                action='/'
                accept='image/*'
                showUploadList={false}
                uploadTrigger='auto'
                customRequest={handleSupportQrcodeUpload(channel, index)}
              >
                <div
                  style={{
                    position: 'relative',
                    width: 118,
                    height: 118,
                    display: 'flex',
                    flexDirection: 'column',
                    alignItems: 'center',
                    justifyContent: 'center',
                    gap: 6,
                    border: `1px dashed ${uploading ? 'var(--semi-color-primary)' : 'var(--semi-color-border)'}`,
                    borderRadius: 6,
                    cursor: 'pointer',
                    overflow: 'hidden',
                    color: 'var(--semi-color-text-2)',
                    transition: 'border-color 0.18s ease',
                  }}
                >
                  {uploading ? (
                    <span style={{ fontSize: 12 }}>{t('上传中...')}</span>
                  ) : slot.url ? (
                    <img
                      src={slot.url}
                      alt={t(channel.altKey)}
                      style={{
                        width: '100%',
                        height: '100%',
                        objectFit: 'contain',
                        display: 'block',
                      }}
                    />
                  ) : (
                    <>
                      <IconUpload style={{ fontSize: 20 }} />
                      <span style={{ fontSize: 12 }}>{t('上传二维码')}</span>
                    </>
                  )}
                </div>
              </Upload>
              <Input
                placeholder={t('描述（可选）')}
                value={slot.desc}
                onChange={(value) =>
                  handleSupportDescChange(channel.key, index, value)
                }
                size='small'
                style={{ width: '100%' }}
              />
            </div>
          );
        })}
      </div>
    );
  };

  // 客服渠道配置：驱动“客服设置”卡片的统一渲染。
  // 每渠道最多上传 SUPPORT_QRCODE_MAX_COUNT 张二维码，各自带独立描述。
  const supportChannels = [
    {
      key: 'wechat',
      icon: 'fab fa-weixin',
      color: '#07c160',
      titleKey: '微信客服',
      altKey: '微信二维码',
      endpoint: '/api/option/wechat_qrcode',
      formDataName: 'wechat_qrcode',
      errorKey: '微信二维码上传失败',
      invalidKey: '微信二维码上传返回地址无效',
      successKey: '微信二维码上传成功',
    },
    {
      key: 'telegram',
      icon: 'fab fa-telegram',
      color: '#229ed9',
      titleKey: 'Telegram客服',
      altKey: 'Telegram二维码',
      endpoint: '/api/option/telegram_qrcode',
      formDataName: 'telegram_qrcode',
      errorKey: 'Telegram二维码上传失败',
      invalidKey: 'Telegram二维码上传返回地址无效',
      successKey: 'Telegram二维码上传成功',
    },
    {
      key: 'qq',
      icon: 'fab fa-qq',
      color: '#12b7f5',
      titleKey: 'QQ客服',
      altKey: 'QQ二维码',
      endpoint: '/api/option/qq_qrcode',
      formDataName: 'qq_qrcode',
      errorKey: 'QQ二维码上传失败',
      invalidKey: 'QQ二维码上传返回地址无效',
      successKey: 'QQ二维码上传成功',
    },
  ];

  return (
    <Row>
      <Col
        span={24}
        style={{
          marginTop: '10px',
          display: 'flex',
          flexDirection: 'column',
          gap: '10px',
        }}
      >
        {/* 版本信息 */}
        <Form>
          <Card>
            <Form.Section text={t('系统信息')}>
              <Row>
                <Col span={16}>
                  <Space>
                    <Text>
                      {t('当前版本')}：
                      {typeof statusState?.status?.version === 'object'
                        ? statusState?.status?.version?.version
                        : statusState?.status?.version || t('未知')}
                    </Text>
                    <Button
                      type='primary'
                      onClick={checkUpdate}
                      loading={loadingInput['CheckUpdate']}
                    >
                      {t('检查更新')}
                    </Button>
                  </Space>
                </Col>
              </Row>
              <Row>
                <Col span={16}>
                  <Text>
                    {t('启动时间')}：{getStartTimeString()}
                  </Text>
                </Col>
              </Row>
            </Form.Section>
          </Card>
        </Form>

        {/* 更新版本日志 */}
        <Card>
          <div className='flex items-center justify-between mb-4'>
            <Text style={{ fontWeight: 600, fontSize: 18 }}>
              {t('更新版本日志')}
            </Text>
            <Button
              theme='solid'
              icon={<IconPlus />}
              onClick={handleAddVersionLog}
            >
              {t('新增版本日志')}
            </Button>
          </div>
          <Table
            dataSource={versionLogs}
            loading={versionLogLoading}
            rowKey='id'
            pagination={{ pageSize: 10 }}
            columns={[
              {
                title: t('版本号'),
                dataIndex: 'version',
                width: 140,
                render: (text) => <Tag>{text}</Tag>,
              },
              {
                title: t('更新内容'),
                dataIndex: 'log',
              },
              {
                title: t('创建时间'),
                dataIndex: 'created_at',
                width: 180,
                render: (text) =>
                  text
                    ? typeof text === 'number'
                      ? timestamp2string(text)
                      : text
                    : '-',
              },
              {
                title: t('操作'),
                width: 140,
                fixed: 'right',
                render: (_, record) => (
                  <Space>
                    <Button
                      size='small'
                      onClick={() => handleEditVersionLog(record)}
                    >
                      {t('编辑')}
                    </Button>
                    <Button
                      size='small'
                      type='danger'
                      onClick={() => {
                        Modal.error({
                          title: t('确认删除'),
                          content: t('确认删除该版本日志？'),
                          okText: t('确定'),
                          cancelText: t('取消'),
                          onOk: () => handleDeleteVersionLog(record.id),
                        });
                      }}
                    >
                      {t('删除')}
                    </Button>
                  </Space>
                ),
              },
            ]}
            empty={
              <div
                style={{
                  padding: '24px 0',
                  textAlign: 'center',
                  color: 'var(--semi-color-text-2)',
                }}
              >
                {t('暂无版本日志')}
              </div>
            }
          />
        </Card>

        <Modal
          title={editingVersionLog ? t('编辑版本日志') : t('新增版本日志')}
          visible={versionLogModalVisible}
          onCancel={() => setVersionLogModalVisible(false)}
          onOk={handleSubmitVersionLog}
          confirmLoading={versionLogSubmitting}
          okText={t('确定')}
          cancelText={t('取消')}
        >
          <div style={{ marginBottom: 12 }}>
            <div style={{ marginBottom: 4, fontWeight: 500 }}>
              {t('版本号')}
            </div>
            <Input
              placeholder={t('例如：v1.0.0')}
              value={versionLogForm.version}
              onChange={(value) =>
                setVersionLogForm((f) => ({ ...f, version: value }))
              }
            />
          </div>
          <div>
            <div style={{ marginBottom: 4, fontWeight: 500 }}>
              {t('更新内容')}
            </div>
            <TextArea
              placeholder={t('请输入更新内容')}
              value={versionLogForm.log}
              onChange={(value) =>
                setVersionLogForm((f) => ({ ...f, log: value }))
              }
              autosize
            />
          </div>
        </Modal>

        {/* 通用设置 */}
        <Form
          values={inputs}
          getFormApi={(formAPI) => (formAPISettingGeneral.current = formAPI)}
        >
          <Card>
            <Form.Section text={t('通用设置')}>
              {/* 中文公告输入框，与下方英文公告一同保存，后端按用户语言择一展示 */}
              <Form.TextArea
                label={t('公告（中文）')}
                placeholder={t(
                  '在此输入新的公告内容，支持 Markdown & HTML 代码',
                )}
                field={NOTICE_CHINESE_KEY}
                onChange={handleInputChange}
                style={{ fontFamily: 'JetBrains Mono, Consolas' }}
                autosize={{ minRows: 6, maxRows: 12 }}
              />
              <Form.TextArea
                label={t('公告（英文）')}
                placeholder={t(
                  '在此输入新的公告内容，支持 Markdown & HTML 代码',
                )}
                field={NOTICE_ENGLISH_KEY}
                onChange={handleInputChange}
                style={{ fontFamily: 'JetBrains Mono, Consolas' }}
                autosize={{ minRows: 6, maxRows: 12 }}
              />
              <Form.Switch
                field={NOTICE_SHOW_TO_PROVIDERS_KEY}
                label={t('在服务商站点显示')}
                loading={loadingInput[NOTICE_SHOW_TO_PROVIDERS_KEY]}
                onChange={updateNoticeProviderVisibility}
              />
              <Button
                onClick={submitNotice}
                loading={loadingInput[NOTICE_CHINESE_KEY]}
              >
                {t('设置公告')}
              </Button>
              <Form.TextArea
                label={t('用户协议')}
                placeholder={t(
                  '在此输入用户协议内容，支持 Markdown & HTML 代码',
                )}
                field={LEGAL_USER_AGREEMENT_KEY}
                onChange={handleInputChange}
                style={{ fontFamily: 'JetBrains Mono, Consolas' }}
                autosize={{ minRows: 6, maxRows: 12 }}
                helpText={t(
                  '填写用户协议内容后，用户注册时将被要求勾选已阅读用户协议',
                )}
              />
              <Button
                onClick={submitUserAgreement}
                loading={loadingInput[LEGAL_USER_AGREEMENT_KEY]}
              >
                {t('设置用户协议')}
              </Button>
              <Form.TextArea
                label={t('隐私政策')}
                placeholder={t(
                  '在此输入隐私政策内容，支持 Markdown & HTML 代码',
                )}
                field={LEGAL_PRIVACY_POLICY_KEY}
                onChange={handleInputChange}
                style={{ fontFamily: 'JetBrains Mono, Consolas' }}
                autosize={{ minRows: 6, maxRows: 12 }}
                helpText={t(
                  '填写隐私政策内容后，用户注册时将被要求勾选已阅读隐私政策',
                )}
              />
              <Button
                onClick={submitPrivacyPolicy}
                loading={loadingInput[LEGAL_PRIVACY_POLICY_KEY]}
              >
                {t('设置隐私政策')}
              </Button>
            </Form.Section>
          </Card>
        </Form>
        {/* 个性化设置 */}
        <Form
          values={inputs}
          getFormApi={(formAPI) => (formAPIPersonalization.current = formAPI)}
        >
          <Card>
            <Form.Section text={t('个性化设置')}>
              <Form.Input
                label={t('系统名称')}
                placeholder={t('在此输入系统名称')}
                field={'SystemName'}
                onChange={handleInputChange}
              />
              <Button
                onClick={submitSystemName}
                loading={loadingInput['SystemName']}
              >
                {t('设置系统名称')}
              </Button>
              <div className='flex items-end gap-2'>
                <div className='flex-1'>
                  <Form.Input
                    label={t('Logo 图片地址')}
                    placeholder={t('在此输入 Logo 图片地址')}
                    field={'Logo'}
                    onChange={handleInputChange}
                  />
                </div>
                <Upload
                  action='/'
                  accept='image/*'
                  showUploadList={false}
                  uploadTrigger='auto'
                  customRequest={handleLogoUpload}
                >
                  <Button
                    icon={<IconUpload />}
                    loading={loadingInput['LogoUpload']}
                    style={{ marginBottom: 12 }}
                  >
                    {t('上传图片')}
                  </Button>
                </Upload>
              </div>
              <Button onClick={submitLogo} loading={loadingInput['Logo']}>
                {t('设置 Logo')}
              </Button>
              <div
                style={{
                  marginTop: 16,
                  marginBottom: 8,
                  fontWeight: 600,
                }}
              >
                {t('主题色设置')}
              </div>
              <div className='flex flex-wrap gap-10'>
                <div className='flex-1 min-w-[220px]'>
                  <div className='flex items-end gap-2'>
                    <input
                      aria-label={t('选择主色')}
                      type='color'
                      value={getColorInputValue(inputs.WebPrimaryColor)}
                      onChange={(event) =>
                        handleColorPickerChange(
                          'WebPrimaryColor',
                          event.target.value,
                        )
                      }
                      style={{
                        width: 30,
                        height: 32,
                        padding: 0,
                        border: 0,
                        background: 'transparent',
                        cursor: 'pointer',
                        marginBottom: 12,
                      }}
                    />
                    <div className='flex-1'>
                      <Form.Input
                        label={t('主色')}
                        placeholder='#0031B5'
                        field={'WebPrimaryColor'}
                        onChange={handleInputChange}
                      />
                    </div>
                  </div>
                </div>
                <div className='flex-1 min-w-[220px]'>
                  <div className='flex items-end gap-2'>
                    <input
                      aria-label={t('选择辅助色')}
                      type='color'
                      value={getColorInputValue(inputs.WebSecondaryColor)}
                      onChange={(event) =>
                        handleColorPickerChange(
                          'WebSecondaryColor',
                          event.target.value,
                        )
                      }
                      style={{
                        width: 30,
                        height: 32,
                        padding: 0,
                        border: 0,
                        background: 'transparent',
                        cursor: 'pointer',
                        marginBottom: 12,
                      }}
                    />
                    <div className='flex-1'>
                      <Form.Input
                        label={t('辅助色')}
                        placeholder='#B7F400'
                        field={'WebSecondaryColor'}
                        onChange={handleInputChange}
                      />
                    </div>
                  </div>
                </div>
                <div className='flex-1 min-w-[220px]'>
                  <div className='flex items-end gap-2'>
                    <input
                      aria-label={t('选择按钮字体颜色')}
                      type='color'
                      value={getColorInputValue(inputs.WebButtonTextColor)}
                      onChange={(event) =>
                        handleColorPickerChange(
                          'WebButtonTextColor',
                          event.target.value,
                        )
                      }
                      style={{
                        width: 30,
                        height: 32,
                        padding: 0,
                        border: 0,
                        background: 'transparent',
                        cursor: 'pointer',
                        marginBottom: 12,
                      }}
                    />
                    <div className='flex-1'>
                      <Form.Input
                        label={t('按钮字体颜色')}
                        placeholder='#FFFFFF'
                        field={'WebButtonTextColor'}
                        onChange={handleInputChange}
                      />
                    </div>
                  </div>
                </div>
              </div>
              <Button
                onClick={submitWebColors}
                loading={loadingInput['WebColors']}
              >
                {t('确定设置')}
              </Button>
              <Form.Select
                label={t('首页主题')}
                field={'HomePageTheme'}
                optionList={HOME_PAGE_THEME_OPTIONS.map((option) => ({
                  ...option,
                  label: t(option.label),
                }))}
                onChange={(value) =>
                  setInputs((inputs) => ({
                    ...inputs,
                    HomePageTheme: value || 'default',
                  }))
                }
              />
              <Button
                onClick={submitHomePageTheme}
                loading={loadingInput['HomePageTheme']}
              >
                {t('设置首页主题')}
              </Button>
              <Form.TextArea
                label={t('首页内容')}
                placeholder={t(
                  '在此输入首页内容，支持 Markdown & HTML 代码，设置后首页的状态信息将不再显示。如果输入的是一个链接，则会使用该链接作为 iframe 的 src 属性，这允许你设置任意网页作为首页',
                )}
                field={'HomePageContent'}
                onChange={handleInputChange}
                style={{ fontFamily: 'JetBrains Mono, Consolas' }}
                autosize={{ minRows: 6, maxRows: 12 }}
              />
              <Button
                onClick={() => submitOption('HomePageContent')}
                loading={loadingInput['HomePageContent']}
              >
                {t('设置首页内容')}
              </Button>
              <Form.TextArea
                label={t('关于')}
                placeholder={t(
                  '在此输入新的关于内容，支持 Markdown & HTML 代码。如果输入的是一个链接，则会使用该链接作为 iframe 的 src 属性，这允许你设置任意网页作为关于页面',
                )}
                field={'About'}
                onChange={handleInputChange}
                style={{ fontFamily: 'JetBrains Mono, Consolas' }}
                autosize={{ minRows: 6, maxRows: 12 }}
              />
              <Button onClick={submitAbout} loading={loadingInput['About']}>
                {t('设置关于')}
              </Button>
              {/*  */}
              <Banner
                fullMode={false}
                type='info'
                description={t(
                  '移除 One API 的版权标识必须首先获得授权，项目维护需要花费大量精力，如果本项目对你有意义，请主动支持本项目',
                )}
                closeIcon={null}
                style={{ marginTop: 15 }}
              />
              <Form.Input
                label={t('页脚')}
                placeholder={t(
                  '在此输入新的页脚，留空则使用默认页脚，支持 HTML 代码',
                )}
                field={'Footer'}
                onChange={handleInputChange}
              />
              <Button onClick={submitFooter} loading={loadingInput['Footer']}>
                {t('设置页脚')}
              </Button>
            </Form.Section>
          </Card>
        </Form>
        {/* 客服设置 */}
        <Form
          values={inputs}
          getFormApi={(formAPI) => (formAPIWebSupport.current = formAPI)}
        >
          <Card>
            <Form.Section text={t('客服设置')}>
              {supportChannels.map((channel) => (
                <div
                  key={channel.key}
                  style={{
                    border: '1px solid var(--semi-color-border)',
                    borderRadius: 8,
                    padding: '14px 16px',
                    marginBottom: 12,
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 8,
                      marginBottom: 12,
                    }}
                  >
                    <i
                      className={channel.icon}
                      style={{ color: channel.color, fontSize: 18 }}
                    />
                    <span style={{ fontWeight: 600, fontSize: 14 }}>
                      {t(channel.titleKey)}
                    </span>
                    <span
                      style={{
                        fontSize: 12,
                        color: 'var(--semi-color-text-2)',
                        marginLeft: 'auto',
                      }}
                    >
                      {t(
                        '最多上传 {{count}} 张二维码，每张可填写独立描述，空位不展示',
                        { count: SUPPORT_QRCODE_MAX_COUNT },
                      )}
                    </span>
                  </div>
                  {renderQrcodeDropzone(channel)}
                </div>
              ))}
              <Button
                onClick={submitWebSupport}
                loading={loadingInput['WebSupport']}
              >
                {t('保存设置')}
              </Button>
            </Form.Section>
          </Card>
        </Form>
      </Col>
      <Modal
        title={t('新版本') + '：' + updateData.tag_name}
        visible={showUpdateModal}
        onCancel={() => setShowUpdateModal(false)}
        footer={[
          <Button
            key='details'
            type='primary'
            onClick={() => {
              setShowUpdateModal(false);
              openGitHubRelease();
            }}
          >
            {t('详情')}
          </Button>,
        ]}
      >
        <div dangerouslySetInnerHTML={{ __html: updateData.content }}></div>
      </Modal>
    </Row>
  );
};

export default OtherSetting;
