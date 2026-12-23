package research

import (
	"context"
	"strconv"
	"time"

	"github.com/53AI/53AIHub/common"
)

// chain_depth 传播：入站事件触发一次研究后按 task 记录深度+1，
// 出站邮件/Webhook 带上该深度，下次入站读到并继续递增，达 maxResearchChainDepth 熔断。
// 用 Redis 承载，避免给任务表再加列（Schema 门禁）。

const researchChainDepthTTL = 24 * time.Hour

func researchChainDepthKey(taskID string) string {
	return "research:chain-depth:" + taskID
}

var chainDepthGetFn = func(ctx context.Context, taskID string) int {
	val, err := common.RedisGetWithCtx(ctx, researchChainDepthKey(taskID))
	if err != nil || val == "" {
		return 0
	}
	n, err := strconv.Atoi(val)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

var chainDepthSetFn = func(ctx context.Context, taskID string, depth int) {
	_ = common.RedisSetWithCtx(ctx, researchChainDepthKey(taskID), strconv.Itoa(depth), researchChainDepthTTL)
}
