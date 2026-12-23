package service

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	saas_model "github.com/53AI/53AIHub/saas/model"
	saas_service "github.com/53AI/53AIHub/saas/service"
)

// storageQuotaLocks 按企业串行化「查用量 → 校验 → 落库」，消除 TOCTOU 竞态。
// 进程内锁：单实例部署可完全阻断并发超额；多实例需后续替换为 DB  advisory lock。
var storageQuotaLocks sync.Map // map[int64]*sync.Mutex

// enterpriseQuotaResolver 是可替换的企业额度读取器，生产为真实实现，单测可注入固定额度。
var enterpriseQuotaResolver = enterpriseStorageQuotaByEID

func storageQuotaLockFor(eid int64) *sync.Mutex {
	actual, _ := storageQuotaLocks.LoadOrStore(eid, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// WithStorageQuotaLock 在同一企业的额度校验与写库之间持锁，保证提交点串行。
func WithStorageQuotaLock(eid int64, fn func() error) error {
	mu := storageQuotaLockFor(eid)
	mu.Lock()
	defer mu.Unlock()
	return fn()
}

// enterpriseStorageQuotaByEID 按 eid 读取企业有效存储额度，不依赖 gin.Context。
// 非 SaaS 返回 unlimited（本地观测模式不拦截）；SaaS 取值规则与
// controller.currentEnterpriseStorageQuota 一致：企业覆盖 > 版本默认，失败 fail-open。
func enterpriseStorageQuotaByEID(eid int64) StorageQuota {
	if !config.IS_SAAS {
		return NewEnterpriseStorageQuota(-1)
	}
	version, overrides := saas_service.GetSessionEnvVersionByEID(eid)
	product, err := saas_service.GetProductByVersion(version, false)
	if err != nil {
		return NewEnterpriseStorageQuota(-1)
	}
	var disabled saas_model.DisabledFeaturesMap
	if err = json.Unmarshal([]byte(product.DisabledFeatures), &disabled); err != nil {
		return NewEnterpriseStorageQuota(-1)
	}
	mb := getFeatureMaxValue(saas_model.FeatureStorageCapacity, overrides, disabled)
	return NewEnterpriseStorageQuota(mb)
}

// CheckStorageQuotaAtCommit 在真正写 File 前复查额度，必须在 WithStorageQuotaLock 内调用。
// requestBytes 是本文件将新增的字节数；库额度复用 ResolveLibraryQuota 的优先级规则。
func CheckStorageQuotaAtCommit(ctx context.Context, eid, libraryID int64, isPersonal bool, requestBytes int64) error {
	quota := enterpriseQuotaResolver(eid)
	if !storageEnforcementEnabledForQuota(quota) {
		return nil
	}
	if !quota.Unlimited {
		used, err := GetStorageUsage(ctx, eid)
		if err != nil {
			return err
		}
		if used.UsedBytes+requestBytes > quota.Bytes {
			return quotaExceeded("enterprise")
		}
	}
	libraryQuota, err := ResolveLibraryQuota(ctx, eid, libraryID, isPersonal)
	if err != nil {
		return err
	}
	if libraryQuota.Unlimited {
		return nil
	}
	used, err := GetLibraryStorageUsage(ctx, eid, libraryID)
	if err != nil {
		return err
	}
	if used.UsedBytes+requestBytes > libraryQuota.Bytes {
		return quotaExceeded("rule")
	}
	return nil
}

// libraryPersonalFlag 读取库是否个人库，供没有 library 对象的提交点使用。
func libraryPersonalFlag(ctx context.Context, eid, libraryID int64) bool {
	library, err := model.GetLibraryByID(eid, libraryID, ctx)
	if err != nil || library == nil {
		return false
	}
	return library.IsPersonalLibrary()
}

// uploadFileSizeForQuota 读取 UploadFile 的实际字节数；不存在或 id<=0 视为 0。
func uploadFileSizeForQuota(uploadFileID int64) (int64, error) {
	if uploadFileID <= 0 {
		return 0, nil
	}
	uf, err := model.GetUploadFileByID(uploadFileID)
	if err != nil || uf == nil {
		return 0, err
	}
	return uf.Size, nil
}
