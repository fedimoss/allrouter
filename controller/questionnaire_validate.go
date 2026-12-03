package controller

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/model"
)

// 问卷字段长度上限（按 Unicode 码点计数，中文/emoji 均算 1 个字符）。
// 与前端 Semi 组件的 getValueLength=Array.from(value).length 口径一致。
const (
	// 用户反馈问卷字段上限。
	maxFeedbackNameRunes        = 50  // 姓名
	maxFeedbackContactRunes     = 100 // 联系方式（邮箱或电话）
	maxFeedbackDescriptionRunes = 500 // 问题描述
	maxFeedbackOtherRunes       = 200 // 其他补充

	// 合作申请问卷字段上限。
	maxCoopCompanyRunes       = 100 // 公司或机构名称
	maxCoopContactRunes       = 50  // 联系人
	maxCoopTitleRunes         = 50  // 职务
	maxCoopEmailRunes         = 100 // 邮箱
	maxCoopPhoneRunes         = 30  // 电话
	maxCoopWechatRunes        = 50  // 微信
	maxCoopConcurrencyRunes   = 50  // 并发目标
	maxCoopContextLengthRunes = 50  // 上下文长度
	maxCoopModelsRunes        = 100 // 目标模型
	maxCoopRequirementRunes   = 500 // 业务场景与需求
	maxCoopRemarkRunes        = 200 // 其他补充

	// 附件相关上限。
	maxAttachmentNameRunes = 255      // 附件显示名称
	maxAttachmentSizeBytes = 10 << 20 // 单个附件 10MB

	// 与前端 3 张截图 / 3 份资料的约束一致，防绕过前端塞超长数组
	maxSurveyAttachmentCount = 3
)

// 附件 URL 形状校验：只接受本地上传接口产出的
// /static/questionnaire/{providerId}/{userId}/{sha256}.{ext}，拒绝外链与伪扩展名。
// 扩展名 alternation 与 service/questionnaire_image_gc.go 的白名单保持一致。
var (
	// 问题截图只允许图片扩展名。
	surveyScreenshotURLPattern = regexp.MustCompile(
		`^/static/questionnaire/\d+/\d+/[0-9a-f]{64}\.(jpe?g|png|gif|webp)$`)
	// 合作申请资料允许文档和图片扩展名，长扩展名写在前面。
	surveyAttachmentURLPattern = regexp.MustCompile(
		`^/static/questionnaire/\d+/\d+/[0-9a-f]{64}\.(jpeg|jpg|png|gif|webp|pdf|docx|doc|xlsx|xls|pptx|ppt|txt|md|csv|json|zip)$`)
	// 邮箱格式：与前端保持同一套简单规则。
	surveyEmailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	// 反馈联系方式：邮箱或电话二选一。
	surveyContactPattern = regexp.MustCompile(`^([^\s@]+@[^\s@]+\.[^\s@]+|\+?[0-9][0-9\s-]{5,19})$`)
	// 电话格式：允许可选 +、数字、空格和短横线。
	surveyPhonePattern = regexp.MustCompile(`^\+?[0-9][0-9\s-]{5,19}$`)
)

// surveyFieldKind 字段类型，决定具体走哪个校验函数。
type surveyFieldKind int

const (
	surveyFieldString         surveyFieldKind = iota // 普通字符串
	surveyFieldEnum                                  // 枚举值
	surveyFieldEmail                                 // 邮箱
	surveyFieldEmailOrPhone                          // 邮箱或电话
	surveyFieldPhone                                 // 电话
	surveyFieldDate                                  // yyyy-MM-dd 日期
	surveyFieldConsent                               // 同意勾选（布尔）
	surveyFieldScreenshotURLs                        // 问题截图 URL 数组
	surveyFieldFileRefs                              // 合作资料对象数组
)

// surveyFieldRule 单个 survey_data 字段的校验规则。
// required 字段缺失/空白会被拒绝；选填字段缺失或空串放行。
type surveyFieldRule struct {
	field    string          // survey_data 里的字段名
	label    string          // 错误提示里展示的中文字段名
	kind     surveyFieldKind // 字段类型
	required bool            // 是否必填
	maxRunes int             // 最大码点数，0 表示不限制
	enum     []string        // 枚举字段允许的取值
}

// requiredMessage 生成字段缺失时的提示。
// 枚举用“请选择”，同意勾选用固定文案，其余用“请填写”。
func (r surveyFieldRule) requiredMessage() string {
	switch r.kind {
	case surveyFieldEnum:
		return "请选择" + r.label
	case surveyFieldConsent:
		return "请确认同意后继续"
	default:
		return "请填写" + r.label
	}
}

// surveyFieldRules 按问卷类型定义字段规则，切片顺序就是报错顺序。
var surveyFieldRules = map[int][]surveyFieldRule{
	// 用户反馈问卷（/userQuestion）。
	model.SurveyTypeFeedback: {
		{field: "name", label: "姓名", kind: surveyFieldString, required: true, maxRunes: maxFeedbackNameRunes},
		{field: "contact", label: "联系方式", kind: surveyFieldEmailOrPhone, required: true, maxRunes: maxFeedbackContactRunes},
		{field: "issueType", label: "问题类型", kind: surveyFieldEnum, required: true, enum: []string{"1", "2", "3", "4", "5"}},
		{field: "urgency", label: "紧急程度", kind: surveyFieldEnum, required: true, enum: []string{"normal", "urgent", "critical"}},
		{field: "description", label: "问题描述", kind: surveyFieldString, required: true, maxRunes: maxFeedbackDescriptionRunes},
		{field: "screenshots", label: "问题截图", kind: surveyFieldScreenshotURLs},
		{field: "other", label: "其他", kind: surveyFieldString, maxRunes: maxFeedbackOtherRunes},
		{field: "consent", label: "同意", kind: surveyFieldConsent, required: true},
	},
	// 合作申请问卷（/cooperationApplication）。
	model.SurveyTypeCooperation: {
		{field: "company", label: "公司或机构名称", kind: surveyFieldString, required: true, maxRunes: maxCoopCompanyRunes},
		{field: "contact", label: "联系人", kind: surveyFieldString, required: true, maxRunes: maxCoopContactRunes},
		{field: "title", label: "职务", kind: surveyFieldString, maxRunes: maxCoopTitleRunes},
		{field: "email", label: "邮箱", kind: surveyFieldEmail, required: true, maxRunes: maxCoopEmailRunes},
		{field: "phone", label: "电话", kind: surveyFieldPhone, maxRunes: maxCoopPhoneRunes},
		{field: "wechat", label: "微信", kind: surveyFieldString, maxRunes: maxCoopWechatRunes},
		{field: "cooperationType", label: "合作方向", kind: surveyFieldEnum, required: true, enum: []string{"算力机", "企业 API"}},
		{field: "concurrency", label: "并发目标", kind: surveyFieldString, maxRunes: maxCoopConcurrencyRunes},
		{field: "contextLength", label: "上下文长度", kind: surveyFieldString, maxRunes: maxCoopContextLengthRunes},
		{field: "models", label: "目标模型", kind: surveyFieldString, maxRunes: maxCoopModelsRunes},
		{field: "timeline", label: "期望时间", kind: surveyFieldEnum, enum: []string{"", "asap", "1m", "3m", "eval"}},
		{field: "testPackage", label: "测试包", kind: surveyFieldEnum, enum: []string{"", "standard", "gray", "consult"}},
		{field: "testAck", label: "测试安排确认", kind: surveyFieldConsent},
		{field: "windowPreference", label: "期望窗口", kind: surveyFieldEnum, enum: []string{"", "weekday", "weekend"}},
		{field: "windowDate", label: "期望日期", kind: surveyFieldDate},
		{field: "requirement", label: "业务场景与需求", kind: surveyFieldString, required: true, maxRunes: maxCoopRequirementRunes},
		{field: "remark", label: "其他补充", kind: surveyFieldString, maxRunes: maxCoopRemarkRunes},
		{field: "files", label: "上传资料", kind: surveyFieldFileRefs},
		{field: "consent", label: "同意", kind: surveyFieldConsent, required: true},
	},
}

// validateAndSanitizeSurveyData 按 survey_type 校验 survey_data 的每个已知字段，
// 并返回只含已知字段的 sanitized map（未知 key 丢弃，避免垃圾数据入库）。
// 字段缺失或非字符串时按规则报错；历史数据不再重新校验。
func validateAndSanitizeSurveyData(surveyType int, surveyData map[string]interface{}) (map[string]interface{}, error) {
	// 取出该问卷类型的字段规则；未知类型直接拒绝。
	rules, ok := surveyFieldRules[surveyType]
	if !ok {
		return nil, errors.New("不支持的问卷类型")
	}

	// 只保存白名单字段，未知字段不会进入落库 JSON。
	sanitized := make(map[string]interface{}, len(rules))
	for _, rule := range rules {
		// 读取原始值；字段缺失或显式 null 都按“未填写”处理。
		raw, exists := surveyData[rule.field]
		if !exists || raw == nil {
			// 必填字段缺失时立刻返回该字段的必填提示。
			if rule.required {
				return nil, errors.New(rule.requiredMessage())
			}
			// 选填字段缺失则跳过。
			continue
		}

		// 按字段类型执行字符串/枚举/格式/长度/数组校验。
		value, err := validateSurveyField(rule, raw)
		if err != nil {
			return nil, err
		}
		// 校验通过的值才写入 sanitized。
		sanitized[rule.field] = value
	}

	// 条件校验：选择标准/灰度测试时必须确认测试安排。
	if surveyType == model.SurveyTypeCooperation {
		if err := validateTestAcknowledgement(sanitized); err != nil {
			return nil, err
		}
	}
	return sanitized, nil
}

// validateSurveyField 根据字段类型分派到具体校验函数。
func validateSurveyField(rule surveyFieldRule, raw interface{}) (interface{}, error) {
	switch rule.kind {
	case surveyFieldString:
		return validateSurveyText(rule, raw)
	case surveyFieldEnum:
		return validateSurveyEnum(rule, raw)
	case surveyFieldEmail:
		return validateSurveyFormattedString(rule, raw, surveyEmailPattern)
	case surveyFieldEmailOrPhone:
		return validateSurveyFormattedString(rule, raw, surveyContactPattern)
	case surveyFieldPhone:
		return validateSurveyFormattedString(rule, raw, surveyPhonePattern)
	case surveyFieldDate:
		return validateSurveyDate(rule, raw)
	case surveyFieldConsent:
		return validateSurveyConsent(rule, raw)
	case surveyFieldScreenshotURLs:
		return validateSurveyScreenshotURLs(raw)
	case surveyFieldFileRefs:
		return validateSurveyFileRefs(raw)
	default:
		return nil, fmt.Errorf("%s格式不正确", rule.label)
	}
}

// validateSurveyText 校验普通字符串：类型、必填、码点长度。
func validateSurveyText(rule surveyFieldRule, raw interface{}) (interface{}, error) {
	// JSON 中必须是字符串，数字/布尔/对象都拒绝。
	value, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s格式不正确", rule.label)
	}
	// 必填字段去掉首尾空白后不能为空。
	if rule.required && strings.TrimSpace(value) == "" {
		return nil, errors.New(rule.requiredMessage())
	}
	// 按码点计数，中文/emoji 都算 1 个字符。
	if rule.maxRunes > 0 && utf8.RuneCountInString(value) > rule.maxRunes {
		return nil, fmt.Errorf("%s不能超过 %d 个字符", rule.label, rule.maxRunes)
	}
	return value, nil
}

// validateSurveyEnum 校验枚举：必须是字符串且命中允许值。
func validateSurveyEnum(rule surveyFieldRule, raw interface{}) (interface{}, error) {
	// 枚举值必须是字符串。
	value, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s无效", rule.label)
	}
	// 必填枚举传空串时给出“请选择”提示。
	if value == "" && rule.required {
		return nil, errors.New(rule.requiredMessage())
	}
	// 逐个比对允许值；空串是否合法由 enum 列表决定。
	for _, allowed := range rule.enum {
		if value == allowed {
			return value, nil
		}
	}
	return nil, fmt.Errorf("%s无效", rule.label)
}

// validateSurveyFormattedString 校验带格式的字符串（邮箱/电话/邮箱或电话）。
func validateSurveyFormattedString(rule surveyFieldRule, raw interface{}, pattern *regexp.Regexp) (interface{}, error) {
	// 先确保是字符串。
	value, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s格式不正确", rule.label)
	}
	// 用去空白后的值做必填和格式判断。
	trimmed := strings.TrimSpace(value)
	if rule.required && trimmed == "" {
		return nil, errors.New(rule.requiredMessage())
	}
	// 长度按原值码点计数。
	if rule.maxRunes > 0 && utf8.RuneCountInString(value) > rule.maxRunes {
		return nil, fmt.Errorf("%s不能超过 %d 个字符", rule.label, rule.maxRunes)
	}
	// 选填字段为空时跳过格式校验。
	if trimmed != "" && !pattern.MatchString(trimmed) {
		return nil, fmt.Errorf("%s格式不正确", rule.label)
	}
	// 返回去空白后的值，避免把前后空格入库。
	return trimmed, nil
}

// validateSurveyDate 校验 yyyy-MM-dd 日期；选填字段允许空串。
func validateSurveyDate(rule surveyFieldRule, raw interface{}) (interface{}, error) {
	// 日期必须以字符串提交。
	value, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s格式不正确", rule.label)
	}
	trimmed := strings.TrimSpace(value)
	// 空串视为未填写。
	if trimmed == "" {
		return "", nil
	}
	// time.Parse 同时校验格式和真实日期（如 2 月 30 日会被拒绝）。
	if _, err := time.Parse("2006-01-02", trimmed); err != nil {
		return nil, fmt.Errorf("%s格式不正确", rule.label)
	}
	return trimmed, nil
}

// validateSurveyConsent 校验同意勾选：只接受 JSON 布尔值。
func validateSurveyConsent(rule surveyFieldRule, raw interface{}) (interface{}, error) {
	// surveyTruthy 会把非布尔类型判为格式错误。
	truthy, ok := surveyTruthy(raw)
	if !ok {
		return nil, fmt.Errorf("%s格式不正确", rule.label)
	}
	// 必填的同意项必须为 true。
	if rule.required && !truthy {
		return nil, errors.New(rule.requiredMessage())
	}
	return truthy, nil
}

// surveyTruthy 只接受 JSON 布尔值。字符串 "false"/"0"/"no" 曾被当成 true，
// 会把未同意的记录写成已同意，因此不再做非空字符串兜底。
func surveyTruthy(raw interface{}) (bool, bool) {
	value, ok := raw.(bool)
	return value, ok
}

// validateSurveyScreenshotURLs 校验问题截图数组：最多 3 个本地图片 URL。
func validateSurveyScreenshotURLs(raw interface{}) (interface{}, error) {
	// 截图必须是 JSON 数组。
	items, ok := raw.([]interface{})
	if !ok {
		return nil, errors.New("问题截图格式不正确")
	}
	// 数量上限与前端 3 个槽位一致。
	if len(items) > maxSurveyAttachmentCount {
		return nil, fmt.Errorf("附件数量不能超过 %d 个", maxSurveyAttachmentCount)
	}
	urls := make([]string, 0, len(items))
	for index, item := range items {
		// 每个元素必须是字符串且匹配本地上传 URL。
		url, ok := item.(string)
		if !ok || !surveyScreenshotURLPattern.MatchString(url) {
			return nil, fmt.Errorf("问题截图第 %d 项格式不正确", index+1)
		}
		urls = append(urls, url)
	}
	return urls, nil
}

// validateSurveyFileRefs 校验合作资料数组：每项包含 url/name/size。
func validateSurveyFileRefs(raw interface{}) (interface{}, error) {
	// 资料必须是 JSON 数组。
	items, ok := raw.([]interface{})
	if !ok {
		return nil, errors.New("上传资料格式不正确")
	}
	// 数量上限与前端 3 个文件一致。
	if len(items) > maxSurveyAttachmentCount {
		return nil, fmt.Errorf("附件数量不能超过 %d 个", maxSurveyAttachmentCount)
	}
	files := make([]map[string]interface{}, 0, len(items))
	for index, item := range items {
		// 每个元素必须是对象。
		obj, ok := item.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("上传资料第 %d 项格式不正确", index+1)
		}
		// url 必须是本地上传接口产出的地址。
		url, ok := obj["url"].(string)
		if !ok || !surveyAttachmentURLPattern.MatchString(url) {
			return nil, fmt.Errorf("上传资料第 %d 项地址无效", index+1)
		}
		// 名称必填，且不能超过 255 个字符。
		name, ok := obj["name"].(string)
		if !ok || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("上传资料第 %d 项名称不能为空", index+1)
		}
		if utf8.RuneCountInString(name) > maxAttachmentNameRunes {
			return nil, fmt.Errorf("上传资料第 %d 项名称不能超过 %d 个字符", index+1, maxAttachmentNameRunes)
		}
		// size 是 JSON 数字，解码后为 float64；必须大于 0 且不超过 10MB。
		size, ok := obj["size"].(float64)
		if !ok || size <= 0 || size > maxAttachmentSizeBytes {
			return nil, fmt.Errorf("上传资料第 %d 项大小不正确", index+1)
		}
		// 只保留白名单字段，丢弃客户端传入的其他键。
		files = append(files, map[string]interface{}{
			"url":  url,
			"name": name,
			"size": size,
		})
	}
	return files, nil
}

// validateTestAcknowledgement 校验测试安排确认：
// 只有选择标准/灰度测试时，testAck 才必须为 true。
func validateTestAcknowledgement(sanitized map[string]interface{}) error {
	testPackage, _ := sanitized["testPackage"].(string)
	// 未选择标准/灰度测试时不需要确认。
	if testPackage != "standard" && testPackage != "gray" {
		return nil
	}
	// 选择标准/灰度测试时必须勾选确认。
	if ack, _ := sanitized["testAck"].(bool); !ack {
		return errors.New("请确认测试安排后继续")
	}
	return nil
}
