package service

import (
	"strings"

	"github.com/53AI/53AIHub/model"
)

func wikiFailureDisplay(jobType, status, reason string) (string, string) {
	if status == model.RagJobStatusCancelled {
		return "WIKI_TASK_CANCELLED", "任务已取消。"
	}
	if status != model.RagJobStatusFailed {
		return "", ""
	}

	reason = strings.ToLower(strings.TrimSpace(reason))
	vectorization := jobType == "wiki_page_vectorization"
	if strings.Contains(reason, "record not found") && (strings.Contains(reason, "获取文件内容") || strings.Contains(reason, "获取文件信息")) {
		return "WIKI_SOURCE_FILE_MISSING", "源文件已不存在，无法生成词条。请确认文件仍在知识库中；如已删除，请重新上传。"
	}
	if vectorization {
		switch {
		case strings.Contains(reason, "version is not published"):
			return "WIKI_VECTOR_VERSION_UNPUBLISHED", "页面当前版本尚未发布，暂时无法建立索引。请先发布页面后重试。"
		case strings.Contains(reason, "no content to vectorize"):
			return "WIKI_VECTOR_EMPTY_CONTENT", "页面内容为空，无法建立索引。请补充内容后重试。"
		case strings.Contains(reason, "dimension mismatch"):
			return "WIKI_VECTOR_DIMENSION_MISMATCH", "向量模型配置与现有索引不匹配，请联系管理员处理。"
		case strings.Contains(reason, "vector collection"), strings.Contains(reason, "vector store"), strings.Contains(reason, "insert vectors"):
			return "WIKI_VECTOR_STORE_UNAVAILABLE", "向量索引服务暂时不可用，请稍后重试。"
		}
	}
	if strings.Contains(reason, "超时未完成") {
		if strings.Contains(reason, "无心跳") {
			return "WIKI_TASK_INTERRUPTED", "任务执行进程中断，未能完成。请重新发起；若多次出现，请联系管理员。"
		}
		if vectorization {
			return "WIKI_VECTORIZATION_TIMEOUT", "页面索引处理时间过长，任务未能完成。请稍后重试；若多次失败，请联系管理员。"
		}
		return "WIKI_GENERATION_TIMEOUT", "生成时间过长，任务未能完成。请稍后重试；若多次失败，请联系管理员。"
	}
	if strings.Contains(reason, "changed during compilation") {
		return "WIKI_PAGE_CHANGED", "词条内容在生成期间发生变化，本次生成未完成。请重新发起生成。"
	}
	if strings.Contains(reason, "duplicate key value violates unique constraint") || strings.Contains(reason, "(sqlstate 23505)") || strings.Contains(reason, "unique constraint failed") {
		return "WIKI_VECTOR_CHUNK_CONFLICT", "Wiki 页面索引写入冲突，请稍后重试；若持续出现，请联系管理员。"
	}
	if strings.Contains(reason, "deadlock") || strings.Contains(reason, "duplicate entry") || strings.Contains(reason, "transaction conflict") {
		return "WIKI_STORAGE_CONFLICT", "系统处理遇到临时问题，任务未能完成。请稍后重试。"
	}
	if strings.Contains(reason, "parse profile") || strings.Contains(reason, "parse knowledge extract json") || strings.Contains(reason, "invalid character") || strings.Contains(reason, "返回内容为空") {
		return "WIKI_GENERATION_OUTPUT_INVALID", "生成配置或模型返回内容异常，暂时无法生成。请稍后重试；若持续出现，请联系管理员。"
	}
	if strings.Contains(reason, "llm") || strings.Contains(reason, "embedding") || strings.Contains(reason, "api request failed") || strings.Contains(reason, "api调用失败") {
		return "WIKI_AI_SERVICE_UNAVAILABLE", "内容处理服务暂时不可用，请稍后重试。"
	}
	if strings.Contains(reason, "timeout") || strings.Contains(reason, "deadline exceeded") {
		if vectorization {
			return "WIKI_VECTORIZATION_TIMEOUT", "页面索引处理时间过长，任务未能完成。请稍后重试；若多次失败，请联系管理员。"
		}
		return "WIKI_GENERATION_TIMEOUT", "生成时间过长，任务未能完成。请稍后重试；若多次失败，请联系管理员。"
	}
	if vectorization {
		return "WIKI_VECTORIZATION_FAILED", "Wiki 页面索引失败，请稍后重试；若持续出现，请联系管理员。"
	}
	return "WIKI_GENERATION_FAILED", "词条生成失败，请稍后重试；若持续出现，请联系管理员。"
}
