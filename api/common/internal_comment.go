package common

import "regexp"

// internalContactCommentPattern 匹配转写正文中内嵌的私有人员元信息注释。
// 形如 <!--contact:{"id":"pEr001"}-->，由「发言人绑定人员」写入 FileBody。
var (
	internalCommentPattern        = regexp.MustCompile(`<!--(?:contact|speaker):.*?-->`)
	internalContactCommentPattern = regexp.MustCompile(`<!--contact:.*?-->`)
)

// StripInternalComments 剥除转写/纪要正文中的私有隐藏注释（contact 与 speaker 锚点）。
// 仅用于「非转写展示」的下游消费：RAG 分块/向量化、文件预览、导出与匿名分享，
// 避免私有人员 ID 与服务端说话人锚点进入检索索引、模型上下文或对外可见内容。
// 转写展示接口需保留 contact 注释，请勿在此路径调用。
func StripInternalComments(text string) string {
	if text == "" {
		return ""
	}
	return internalCommentPattern.ReplaceAllString(text, "")
}

// StripInternalContactComments 仅剥除 contact 注释，保留 speaker 锚点（供转写展示路径使用）。
func StripInternalContactComments(text string) string {
	if text == "" {
		return ""
	}
	return internalContactCommentPattern.ReplaceAllString(text, "")
}
