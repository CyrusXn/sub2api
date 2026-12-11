package support

import "strings"

func quickKnowledgeAnswer(query string) (string, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || strings.ContainsAny(q, "\n\r") {
		return "", false
	}
	// 仅匹配简短的站内通用问题，有工单、报错、进度或其他个案信息的交给 AI 或人工。
	for _, marker := range []string{"错误", "报错", "失败", "不对", "进度", "核查", "退款", "账单", "已经", "401", "403", "429", "timeout", "error", "failed", "status"} {
		if strings.Contains(q, marker) {
			return "", false
		}
	}
	if len([]rune(q)) > 100 {
		return "", false
	}
	switch {
	case strings.Contains(q, "价格") || strings.Contains(q, "倍率") || strings.Contains(q, "怎么扣费") || strings.Contains(q, "how is pricing"):
		return "请在「模型广场」查看公开分组、模型和站内价格。分组倍率会影响实际价格，表中站内价格已计入适用倍率；站内显示的 $、余额及用量扣费均按人民币金额理解，官方参考价仍为美元。", true
	case strings.Contains(q, "接入") || strings.Contains(q, "api密钥") || strings.Contains(q, "怎么调用") || strings.Contains(q, "使用手册") || strings.Contains(q, "how do i get started"):
		return "接入步骤请打开页面右上角「使用手册」，按对应 SDK 或 API 示例配置 Base URL、API Key 和模型名。公开模型及分组支持情况可在「模型广场」核对。", true
	case strings.Contains(q, "体验额度") || strings.Contains(q, "免费额度") || strings.Contains(q, "试用") || strings.Contains(q, "how do i apply for trial credit"):
		return "体验额度需要登录后通过「联系人工客服领取」单独申请，并填写可搜索到的 QQ 号或微信号供人工核实；每个符合条件的账号不需重复申请，额度由人工核验处理。", true
	}
	return "", false
}
