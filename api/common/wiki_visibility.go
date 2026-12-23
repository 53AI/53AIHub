package common

import (
	"context"

	"github.com/53AI/53AIHub/common/utils/helper"
	"github.com/53AI/53AIHub/model"
)

// WikiPermissionResolver 复用单个 permissionResolver（用户/群组/空间/库结论请求内缓存），
// 按库切换 wiki + 文件快照后批量解析 WIKI_PAGE 权限。
// 供分类/统计等聚合路径使用：避免每个页面、每个来源文件各打一轮 DB。
type WikiPermissionResolver struct {
	resolver *permissionResolver
}

// NewWikiPermissionResolver 构造一次解析器；eid/userID 校验与 GetUserPermission 同口径。
func NewWikiPermissionResolver(eid, userID int64, ctxs ...context.Context) (*WikiPermissionResolver, error) {
	resolver, err := NewPermissionResolver(eid, userID, ctxs...)
	if err != nil {
		return nil, err
	}
	return &WikiPermissionResolver{resolver: resolver}, nil
}

// UseLibrarySnapshots 注入单库 wiki 页面/ACL 与文件树/文件权限快照。
// 调用方按库顺序解析：切换前应已解析完该库页面。
func (w *WikiPermissionResolver) UseLibrarySnapshots(
	wiki *model.CapabilityWikiPages,
	wikiPerms *model.CapabilityWikiPerms,
	tree *model.CapabilityFiletree,
	filePerms *model.CapabilityLibraryPerms,
) {
	w.resolver.wikiPages = wiki
	w.resolver.wikiPerms = wikiPerms
	w.resolver.setFileSnapshots(tree, filePerms)
}

// BatchGetPagePermissions 批量解析页面权限：快照未覆盖的页面/文件回退 DB 路径。
func (w *WikiPermissionResolver) BatchGetPagePermissions(pageIDs []int64) (map[int64]int, error) {
	return w.resolver.resolveWikiPagePermissions(pageIDs)
}

// BatchGetFilePermissions 批量解析文件权限：注入文件快照后在内存走父链判定，
// 快照未覆盖的文件回退 DB 路径（与 BatchGetPermissions 同一缓存/回退语义）。
func (w *WikiPermissionResolver) BatchGetFilePermissions(fileIDs []int64) (map[int64]int, error) {
	return w.resolver.BatchGetPermissions(model.RESOURCE_TYPE_FILE, fileIDs)
}

// setFileSnapshots 注入单库文件快照并重建内存索引（nil 表示不启用快照）。
func (r *permissionResolver) setFileSnapshots(tree *model.CapabilityFiletree, perms *model.CapabilityLibraryPerms) {
	r.fileTree = tree
	r.filePerms = perms
	r.filePathIndex = nil
	r.fileNodeIndex = nil
	r.filePermsByID = nil
	if tree == nil || perms == nil {
		return
	}
	r.filePathIndex = make(map[string]*model.CapabilityFileNode, len(tree.Files))
	r.fileNodeIndex = make(map[int64]*model.CapabilityFileNode, len(tree.Files))
	for i := range tree.Files {
		node := &tree.Files[i]
		r.filePathIndex[node.Path] = node
		r.fileNodeIndex[node.ID] = node
	}
	r.filePermsByID = make(map[int64][]model.CapabilityPermRow, len(perms.FilePerms))
	for _, row := range perms.FilePerms {
		r.filePermsByID[row.ResourceID] = append(r.filePermsByID[row.ResourceID], row)
	}
}

// resolveFilePermissionFromSnapshots 用文件快照解析单个文件权限。
// decided=false 表示快照未覆盖该文件（或未启用），调用方回退 DB。
func (r *permissionResolver) resolveFilePermissionFromSnapshots(fileID int64) (int, bool, error) {
	if r.fileTree == nil || r.filePerms == nil || r.fileNodeIndex == nil {
		return 0, false, nil
	}
	node, ok := r.fileNodeIndex[fileID]
	if !ok {
		return 0, false, nil
	}
	decision, ok := r.decideFilePermissionFromChain(r.fileChainIDsFromSnapshot(node.Path), r.filePermsByID)
	if ok {
		return decision.Permission, true, nil
	}
	permission, err := r.resolveLibraryPermission(r.fileTree.LibraryID)
	if err != nil {
		return 0, false, err
	}
	return permission, true, nil
}

// fileChainIDsFromSnapshot 由 path 推导父链，返回「当前文件 → 根」顺序，
// 与 GetFileWithParentsByID 的链顺序一致（近级优先）。
func (r *permissionResolver) fileChainIDsFromSnapshot(filePath string) []int64 {
	levels := splitCapabilityPathLevels(filePath)
	ids := make([]int64, 0, len(levels))
	for i := len(levels) - 1; i >= 0; i-- {
		if node, ok := r.filePathIndex[levels[i]]; ok {
			ids = append(ids, node.ID)
		}
	}
	return ids
}

// filePermissionDecision 单条链判定结果：权限值 + 命中来源（日志用）+ 命中的文件路径。
type filePermissionDecision struct {
	Permission int
	Via        string
	Path       string
}

// decideFilePermissionFromChain 与 DB 路径共用的文件权限判定核心：
// chainIDs 按「当前文件 → 根」排序；同一层内 user > group > library_user > company。
// 返回 ok=false 表示链上没有任何匹配行（调用方走库级 fallback）。
func (r *permissionResolver) decideFilePermissionFromChain(chainIDs []int64, rowsByID map[int64][]model.CapabilityPermRow) (filePermissionDecision, bool) {
	for _, fileID := range chainIDs {
		if decision, ok := r.decideFilePermissionFromRows(fileID, rowsByID[fileID]); ok {
			return decision, true
		}
	}
	return filePermissionDecision{}, false
}

func (r *permissionResolver) decideFilePermissionFromRows(fileID int64, rows []model.CapabilityPermRow) (filePermissionDecision, bool) {
	var userPermission *int
	var groupPermission *int
	var libraryUserPermission *int
	var companyPermission *int
	for _, row := range rows {
		switch {
		case row.SubjectType == model.SUBJECT_TYPE_USER && row.SubjectID == r.userID:
			if userPermission == nil {
				value := row.Permission
				userPermission = &value
			}
		case len(r.groupIDs) > 0 && row.SubjectType == model.SUBJECT_TYPE_GROUP &&
			helper.Int64InArray(row.SubjectID, r.groupIDs):
			if groupPermission == nil || row.Permission > *groupPermission {
				value := row.Permission
				groupPermission = &value
			}
		case row.SubjectType == model.SUBJECT_TYPE_LIBRARY_USER:
			if libraryUserPermission == nil {
				value := row.Permission
				libraryUserPermission = &value
			}
		case row.SubjectType == model.SUBJECT_TYPE_COMPANY_ALL:
			if companyPermission == nil {
				value := row.Permission
				companyPermission = &value
			}
		}
	}
	decision := filePermissionDecision{Path: r.filePath(fileID)}
	switch {
	case userPermission != nil:
		decision.Permission, decision.Via = *userPermission, "user"
	case groupPermission != nil:
		decision.Permission, decision.Via = *groupPermission, "group"
	case libraryUserPermission != nil:
		decision.Permission, decision.Via = *libraryUserPermission, "library_role"
	case companyPermission != nil:
		decision.Permission, decision.Via = *companyPermission, "company"
	default:
		return filePermissionDecision{}, false
	}
	return decision, true
}

// filePath 返回快照内的文件路径（仅日志用；DB 路径无快照时返回空）。
func (r *permissionResolver) filePath(fileID int64) string {
	if r.fileNodeIndex == nil {
		return ""
	}
	if node, ok := r.fileNodeIndex[fileID]; ok {
		return node.Path
	}
	return ""
}
