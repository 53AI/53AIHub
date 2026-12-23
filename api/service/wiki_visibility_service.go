package service

import (
	"context"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

// wikiVisibilityFileSnapshotMaxFiles 单库文件骨架快照阈值：超过则跳过文件快照，
// 该库回退既有批处理路径，避免超大库 JSON 反序列化比逐页查询更贵。
const wikiVisibilityFileSnapshotMaxFiles = 200000

// wikiSpaceVisibility 一次遍历产出的可见性聚合结果（分类/统计共用）。
type wikiSpaceVisibility struct {
	TypeCounts     map[string]int64
	CategoryCounts map[int64]int64
	OtherCount     int64
}

type wikiVisibilityPage struct {
	ID        int64
	LibraryID int64
	PageType  string
}

// resolveWikiSpaceVisibility 计算空间内当前用户可见页面的类型/分类计数。
// 只取轻列，权限解析走按库快照（内存），不再对全量 page ID 发 IN，也不再逐页打 SQL。
func resolveWikiSpaceVisibility(ctx context.Context, db *gorm.DB, eid, spaceID, libraryID, userID int64) (*wikiSpaceVisibility, error) {
	result := &wikiSpaceVisibility{
		TypeCounts:     make(map[string]int64),
		CategoryCounts: make(map[int64]int64),
	}
	if eid <= 0 || spaceID <= 0 || db == nil {
		return result, nil
	}

	pageQuery := db.WithContext(ctx).Model(&model.WikiPage{}).
		Select("id, library_id, page_type").
		Where("eid = ? AND space_id = ? AND status = ?", eid, spaceID, model.WikiPageStatusActive)
	if libraryID > 0 {
		pageQuery = pageQuery.Where("library_id = ?", libraryID)
	}
	var pages []wikiVisibilityPage
	if err := pageQuery.Find(&pages).Error; err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return result, nil
	}

	visible := make(map[int64]bool, len(pages))
	if userID <= 0 {
		for _, page := range pages {
			visible[page.ID] = true
		}
	} else {
		var err error
		visible, err = resolveVisibleWikiPages(ctx, db, eid, userID, pages)
		if err != nil {
			return nil, err
		}
	}

	mappedPages := make(map[int64]bool, len(pages))
	var mappings []struct {
		PageID     int64
		CategoryID int64
	}
	if err := db.WithContext(ctx).Model(&model.WikiPageCategory{}).
		Select("page_id, category_id").
		Where("eid = ? AND space_id = ?", eid, spaceID).
		Find(&mappings).Error; err != nil {
		return nil, err
	}
	for _, mapping := range mappings {
		if !visible[mapping.PageID] {
			continue
		}
		result.CategoryCounts[mapping.CategoryID]++
		mappedPages[mapping.PageID] = true
	}

	for _, page := range pages {
		if !visible[page.ID] {
			continue
		}
		result.TypeCounts[page.PageType]++
		if mappedPages[page.ID] {
			continue
		}
		if page.PageType == model.WikiPageTypeEntity || page.PageType == model.WikiPageTypeConcept {
			result.OtherCount++
		}
	}
	return result, nil
}

// resolveVisibleWikiPages 按库加载 wiki/文件快照后内存解析页面权限；
// 快照不可用、加载失败或文件数超阈值时回退既有 DB 批处理路径（语义不变）。
func resolveVisibleWikiPages(ctx context.Context, db *gorm.DB, eid, userID int64, pages []wikiVisibilityPage) (map[int64]bool, error) {
	visible := make(map[int64]bool, len(pages))
	pageIDsByLibrary := make(map[int64][]int64)
	for _, page := range pages {
		pageIDsByLibrary[page.LibraryID] = append(pageIDsByLibrary[page.LibraryID], page.ID)
	}

	resolver, err := common.NewWikiPermissionResolver(eid, userID, ctx)
	if err != nil {
		return nil, err
	}
	for libraryID, pageIDs := range pageIDsByLibrary {
		if libraryID > 0 && wikiLibraryFilesWithinSnapshotThreshold(ctx, db, eid, libraryID) {
			wiki, wikiPerms, wikiErr := loadCapabilityWiki(ctx, eid, libraryID)
			if wikiErr != nil {
				logger.SysWarnf("【Wiki可见性】知识库%d页面快照加载失败，回退DB批量路径：%v", libraryID, wikiErr)
			} else {
				tree, filePerms, fileErr := loadCapabilitySnapshots(ctx, eid, libraryID)
				if fileErr != nil {
					logger.SysWarnf("【Wiki可见性】知识库%d文件快照加载失败，回退DB批量路径：%v", libraryID, fileErr)
				} else {
					resolver.UseLibrarySnapshots(wiki, wikiPerms, tree, filePerms)
					permissions, permErr := resolver.BatchGetPagePermissions(pageIDs)
					if permErr != nil {
						logger.SysWarnf("【Wiki可见性】知识库%d快照解析失败，回退DB批量路径：%v", libraryID, permErr)
					} else {
						for _, pageID := range pageIDs {
							if permissions[pageID] >= model.PERMISSION_VIEW_ONLY {
								visible[pageID] = true
							}
						}
						continue
					}
				}
			}
		}
		permissions, err := batchGetWikiPermissions(eid, model.RESOURCE_TYPE_WIKI_PAGE, pageIDs, userID, ctx)
		if err != nil {
			return nil, err
		}
		for _, pageID := range pageIDs {
			if permissions[pageID] >= model.PERMISSION_VIEW_ONLY {
				visible[pageID] = true
			}
		}
	}
	return visible, nil
}

// wikiLibraryFilesWithinSnapshotThreshold 先按库统计文件数，超大库不再加载/解析全量文件快照。
// 可见性聚合与文档队列共用：都是「一批资源 × 单库快照」的解析模式。
func wikiLibraryFilesWithinSnapshotThreshold(ctx context.Context, db *gorm.DB, eid, libraryID int64) bool {
	var count int64
	if err := db.WithContext(ctx).Model(&model.File{}).
		Where("eid = ? AND library_id = ?", eid, libraryID).Count(&count).Error; err != nil {
		logger.SysWarnf("【Wiki权限快照】知识库%d文件数统计失败，回退DB批量路径：%v", libraryID, err)
		return false
	}
	if count > wikiVisibilityFileSnapshotMaxFiles {
		logger.SysWarnf("【Wiki权限快照】知识库%d文件数%d超过快照阈值%d，回退DB批量路径",
			libraryID, count, wikiVisibilityFileSnapshotMaxFiles)
		return false
	}
	return true
}
