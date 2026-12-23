package service

import saas_model "github.com/53AI/53AIHub/saas/model"

// GetSessionEnvVersionByEID 开源版不启用 SaaS，按 eid 查询版本与功能覆盖无实际意义。
// 仅用于满足服务端存储额度校验的编译依赖；非 SaaS 分支在调用方已直接返回无限额。
func GetSessionEnvVersionByEID(eid int64) (string, map[string]saas_model.FeatureLimit) {
	return "local", nil
}
