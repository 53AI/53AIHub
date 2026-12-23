package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

type WikiDocumentQueueRequest struct {
	Eid, UserID, SpaceID, LibraryID int64
	Status, Keyword                 string
	Page, Size                      int
	IsAdmin                         bool
	sharedStats                     bool
}

type WikiDocumentPageCounts struct {
	Total       int `json:"total"`
	Success     int `json:"success"`
	Failed      int `json:"failed"`
	Processing  int `json:"processing"`
	Pending     int `json:"pending"`
	Waiting     int `json:"waiting"`
	NotRequired int `json:"not_required"`
}

type WikiDocumentQueueItem struct {
	FileID           int64                  `json:"file_id"`
	Title            string                 `json:"title"`
	LibraryID        int64                  `json:"library_id"`
	LibraryName      string                 `json:"library_name"`
	Status           string                 `json:"status"`
	GenerationStatus string                 `json:"generation_status"`
	FailureCode      string                 `json:"failure_code,omitempty"`
	GenerationTaskID *int64                 `json:"generation_task_id,omitempty"`
	PageCounts       WikiDocumentPageCounts `json:"page_counts"`
	FailureSummary   string                 `json:"failure_summary"`
	UpdatedTime      int64                  `json:"updated_time"`
	RetryEligible    bool                   `json:"retry_eligible"`
	RetryTaskIDs     []int64                `json:"retry_task_ids"`
}

type WikiDocumentQueuePage struct {
	PageID              int64  `json:"page_id"`
	PageSlug            string `json:"page_slug"`
	Title               string `json:"title"`
	PageType            string `json:"page_type"`
	PageStatus          string `json:"page_status"`
	CurrentVersionID    *int64 `json:"current_version_id,omitempty"`
	VectorizationStatus string `json:"vectorization_status"`
	FailureCode         string `json:"failure_code,omitempty"`
	VectorizationTaskID *int64 `json:"vectorization_task_id,omitempty"`
	FailureSummary      string `json:"failure_summary"`
	RetryCount          int    `json:"retry_count"`
	RetryEligible       bool   `json:"retry_eligible"`
	UpdatedTime         int64  `json:"updated_time"`
}

type WikiDocumentQueueResponse struct {
	Items []WikiDocumentQueueItem `json:"items"`
	Page  int                     `json:"page"`
	Size  int                     `json:"size"`
}

type WikiDocumentQueueCountResponse struct {
	Total        int64            `json:"total"`
	StatusCounts map[string]int64 `json:"status_counts"`
}

type WikiDocumentQueuePagesResponse struct {
	Document WikiDocumentQueueItem   `json:"document"`
	Items    []WikiDocumentQueuePage `json:"items"`
	Total    int64                   `json:"total"`
	Page     int                     `json:"page"`
	Size     int                     `json:"size"`
}

type WikiDocumentQueueService struct{ db *gorm.DB }

func NewWikiDocumentQueueService(db *gorm.DB) *WikiDocumentQueueService {
	return &WikiDocumentQueueService{db: db}
}

type wikiDocumentFile struct {
	ID          int64
	LibraryID   int64
	LibraryName string
	Path        string
	UpdatedTime int64
	// QueueUpdatedTime 是 files.wiki_queue_updated_time，队列排序与游标分页都用它。
	QueueUpdatedTime int64
	// Status 是 files.wiki_queue_status，统计接口直接按它累加，列表也必须采信它，
	// 否则同一份数据在两侧会给出不同状态。
	Status string
}

type wikiDocumentProjection struct {
	document   WikiDocumentQueueItem
	pages      []WikiDocumentQueuePage
	searchable string
}

const wikiDocumentIDBatchSize = 400

// 队列查询统一列集合：queue_updated_time 用于游标分页，title 优先取上传文件名。
const wikiDocumentQueueFileColumns = "files.id, files.library_id, files.path, files.updated_time, files.wiki_queue_status AS status, files.wiki_queue_updated_time AS queue_updated_time, libraries.name AS library_name"

// 每轮窗口大小：SQL 过滤后仍需投影判定权限/关键字，窗口越大轮数越少但单轮越重。
const (
	wikiDocumentQueueWindowFactor = 4
	wikiDocumentQueueMinWindow    = 40
	wikiDocumentQueueMaxWindow    = 200
)

func (s *WikiDocumentQueueService) List(ctx context.Context, req WikiDocumentQueueRequest) (*WikiDocumentQueueResponse, error) {
	req.Page, req.Size = wikiDocumentPagination(req.Page, req.Size, 10)
	result := &WikiDocumentQueueResponse{Items: []WikiDocumentQueueItem{}, Page: req.Page, Size: req.Size}
	keyword := strings.ToLower(strings.TrimSpace(req.Keyword))
	offset, matched := (req.Page-1)*req.Size, 0
	window := req.Size * wikiDocumentQueueWindowFactor
	if window < wikiDocumentQueueMinWindow {
		window = wikiDocumentQueueMinWindow
	}
	if window > wikiDocumentQueueMaxWindow {
		window = wikiDocumentQueueMaxWindow
	}
	var cursor wikiDocumentFile
	for {
		files, err := s.queueWindow(ctx, req, cursor, window)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return result, nil
		}
		cursor = files[len(files)-1]
		projections, err := s.project(ctx, req, files)
		if err != nil {
			return nil, err
		}
		for _, projection := range projections {
			// 状态现在与 SQL 同源（files.wiki_queue_status），这里仅防御投影异常。
			if req.Status != "" && req.Status != projection.document.Status {
				continue
			}
			if keyword != "" && !strings.Contains(projection.searchable, keyword) {
				continue
			}
			if matched >= offset {
				result.Items = append(result.Items, projection.document)
			}
			matched++
			if len(result.Items) == req.Size {
				return result, nil
			}
		}
		if len(files) < window {
			return result, nil
		}
	}
}

// InitWikiDocumentQueueStatsCache 注册统计缓存失效钩子，main.go 调用。
// 队列状态列每次被重算就推进版本号，统计缓存 key 带版本，旧缓存自然过期，无需 SCAN。
func InitWikiDocumentQueueStatsCache() {
	model.SetWikiQueueStatsInvalidator(invalidateWikiDocumentQueueStats)
}

const wikiDocumentQueueStatsVersionKey = "wiki:document_queue:count_ver:%d"

func invalidateWikiDocumentQueueStats(eid int64) {
	if !common.RedisEnabled || eid <= 0 {
		return
	}
	if _, err := common.RedisIncr(fmt.Sprintf(wikiDocumentQueueStatsVersionKey, eid)); err != nil {
		logger.SysWarnf("【Wiki文档队列】租户%d统计缓存版本推进失败：%v", eid, err)
	}
}

func wikiDocumentQueueStatsVersion(eid int64) int64 {
	if !common.RedisEnabled || eid <= 0 {
		return 0
	}
	version, err := common.RedisGetInt64(fmt.Sprintf(wikiDocumentQueueStatsVersionKey, eid))
	if err != nil {
		return 0
	}
	return version
}

type wikiDocumentCountFlight struct {
	done    chan struct{}
	refresh bool
	result  *WikiDocumentQueueCountResponse
	err     error
}

var wikiDocumentCountFlights = struct {
	sync.Mutex
	active map[string]*wikiDocumentCountFlight
}{active: make(map[string]*wikiDocumentCountFlight)}

func (s *WikiDocumentQueueService) Count(ctx context.Context, req WikiDocumentQueueRequest, refresh bool) (*WikiDocumentQueueCountResponse, error) {
	allowed, _, err := WikiSpaceStatsAccess(ctx, s.db, req.Eid, req.SpaceID, req.UserID, req.IsAdmin)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrWikiSpaceForbidden
	}
	req.sharedStats = true
	req.Keyword = strings.ToLower(strings.TrimSpace(req.Keyword))
	// 统计返回全部状态的分项，状态筛选只影响列表；与缓存 key 口径保持一致。
	req.Status = ""
	// 管理整个空间所有知识库的用户共享相同统计口径，缓存按租户、空间、库筛选和关键字隔离。
	key := fmt.Sprintf("wiki:document_queue:count:%d:%d:%d:%x:%d", req.Eid, req.SpaceID, req.LibraryID, sha256.Sum256([]byte(req.Keyword)), wikiDocumentQueueStatsVersion(req.Eid))
	readCache := func() *WikiDocumentQueueCountResponse {
		payload, err := common.RedisGetWithCtx(ctx, key)
		if err != nil {
			return nil
		}
		var result WikiDocumentQueueCountResponse
		if json.Unmarshal([]byte(payload), &result) != nil || result.StatusCounts == nil {
			return nil
		}
		return &result
	}
	if !refresh {
		if cached := readCache(); cached != nil {
			return cached, nil
		}
	}
	compute := func() (*WikiDocumentQueueCountResponse, error) {
		if !refresh {
			if cached := readCache(); cached != nil {
				return cached, nil
			}
		}
		result, err := s.countVisibleDocuments(ctx, req)
		if err != nil {
			return nil, err
		}
		payload, _ := json.Marshal(result)
		_ = common.RedisSetWithCtx(ctx, key, string(payload), 30*time.Second)
		return result, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		wikiDocumentCountFlights.Lock()
		flight := wikiDocumentCountFlights.active[key]
		leader := flight == nil || (refresh && !flight.refresh)
		var previous *wikiDocumentCountFlight
		if leader {
			previous = flight
			flight = &wikiDocumentCountFlight{done: make(chan struct{}), refresh: refresh}
			wikiDocumentCountFlights.active[key] = flight
		}
		wikiDocumentCountFlights.Unlock()
		if !leader {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-flight.done:
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if errors.Is(flight.err, context.Canceled) || errors.Is(flight.err, context.DeadlineExceeded) {
				continue
			}
			return flight.result, flight.err
		}
		// Reserve refresh before waiting, so concurrent refresh requests share this fresh scan.
		if previous != nil {
			select {
			case <-previous.done:
			case <-ctx.Done():
			}
		}
		flight.err = ctx.Err()
		if flight.err == nil {
			flight.result, flight.err = compute()
		}
		wikiDocumentCountFlights.Lock()
		if wikiDocumentCountFlights.active[key] == flight {
			delete(wikiDocumentCountFlights.active, key)
			if previous != nil {
				select {
				case <-previous.done:
				default:
					// A cancelled queued refresh must leave the ordinary calculation registered.
					wikiDocumentCountFlights.active[key] = previous
				}
			}
		}
		close(flight.done)
		wikiDocumentCountFlights.Unlock()
		return flight.result, flight.err
	}
}

// wikiDocumentQueueCountRow 统计只需要文档 ID、所属知识库（权限快照分组）、状态与路径（关键字匹配）。
type wikiDocumentQueueCountRow struct {
	ID        int64
	LibraryID int64
	Path      string
	Status    string
}

// wikiQueuePageVisibility 描述某批文档关联页面在当前用户下的可见性。
type wikiQueuePageVisibility struct {
	visiblePages map[int64][]string // fileID -> 可见页面标题
}

// loadVisiblePageTitles 批量加载文档关联页面，返回每个文档下当前用户可见页面的标题。
// 与 project() 口径一致：页面 ACL 不足 VIEW_ONLY 的页面既不计入可见性，也不参与关键字匹配。
func (s *WikiDocumentQueueService) loadVisiblePageTitles(ctx context.Context, req WikiDocumentQueueRequest, fileIDs []int64) (*wikiQueuePageVisibility, error) {
	result := &wikiQueuePageVisibility{visiblePages: make(map[int64][]string, len(fileIDs))}
	if len(fileIDs) == 0 {
		return result, nil
	}
	db := s.db.WithContext(ctx)
	var sources []model.WikiPageSource
	if err := db.Select("source_file_id, page_id").
		Where("eid = ? AND source_file_id IN ?", req.Eid, fileIDs).
		Find(&sources).Error; err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return result, nil
	}
	pagesByFile := make(map[int64][]int64, len(sources))
	pageIDs := make([]int64, 0, len(sources))
	seenPage := make(map[int64]struct{}, len(sources))
	for _, source := range sources {
		pagesByFile[source.SourceFileID] = append(pagesByFile[source.SourceFileID], source.PageID)
		if _, ok := seenPage[source.PageID]; !ok {
			seenPage[source.PageID] = struct{}{}
			pageIDs = append(pageIDs, source.PageID)
		}
	}
	var pages []model.WikiPage
	if err := db.Select("id, eid, space_id, library_id, current_version_id, title, slug, page_type, status, updated_time").
		Where("eid = ? AND space_id = ? AND id IN ?", req.Eid, req.SpaceID, pageIDs).
		Find(&pages).Error; err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return result, nil
	}
	pagePermissions := make(map[int64]int, len(pages))
	if !req.sharedStats {
		permissions, err := batchGetWikiPermissionsWithPages(req.Eid, model.RESOURCE_TYPE_WIKI_PAGE, pages, req.UserID, ctx)
		if err != nil {
			return nil, err
		}
		pagePermissions = permissions
	} else {
		for _, page := range pages {
			pagePermissions[page.ID] = model.PERMISSION_MANAGE
		}
	}
	titles := make(map[int64]string, len(pages))
	for _, page := range pages {
		if pagePermissions[page.ID] >= model.PERMISSION_VIEW_ONLY {
			titles[page.ID] = page.Title
		}
	}
	for fileID, ids := range pagesByFile {
		for _, pageID := range ids {
			if title, ok := titles[pageID]; ok {
				result.visiblePages[fileID] = append(result.visiblePages[fileID], title)
			}
		}
	}
	return result, nil
}

// countVisibleDocuments 统计当前用户可见的队列文档数。
// 只读取 files 的队列列并按库解析文件/页面权限快照，不再为每个文档做 project()
// （生成任务、版本、分片）投影，避免一次统计打出上千条 SQL。
func (s *WikiDocumentQueueService) countVisibleDocuments(ctx context.Context, req WikiDocumentQueueRequest) (*WikiDocumentQueueCountResponse, error) {
	result := &WikiDocumentQueueCountResponse{StatusCounts: map[string]int64{"failed": 0, "pending": 0, "processing": 0, "success": 0, "waiting": 0}}
	keyword := strings.ToLower(strings.TrimSpace(req.Keyword))
	var cursor int64
	for {
		var rows []wikiDocumentQueueCountRow
		if err := s.queueFiles(ctx, req).
			Select("files.id, files.library_id, files.path, files.wiki_queue_status AS status").
			Where("files.id > ?", cursor).Order("files.id ASC").
			Limit(wikiRetryQueueScanBatchSize).Find(&rows).Error; err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return result, nil
		}
		cursor = rows[len(rows)-1].ID
		files := make([]wikiDocumentFile, 0, len(rows))
		for _, row := range rows {
			files = append(files, wikiDocumentFile{ID: row.ID, LibraryID: row.LibraryID})
		}
		permissions := make(map[int64]int, len(files))
		if !req.sharedStats {
			filePermissions, err := s.filePermissions(ctx, req, files)
			if err != nil {
				return nil, err
			}
			permissions = filePermissions
		} else {
			for _, file := range files {
				permissions[file.ID] = model.PERMISSION_MANAGE
			}
		}
		visibleIDs := make([]int64, 0, len(rows))
		for _, row := range rows {
			if permissions[row.ID] >= model.PERMISSION_VIEW_ONLY {
				visibleIDs = append(visibleIDs, row.ID)
			}
		}
		if len(visibleIDs) == 0 {
			continue
		}
		// 可见性与关键字都要按“当前用户可见的页面”判定，和 List 的 project() 口径一致：
		// 有生成任务的文档直接可见；只有页面任务的文档要求至少一个可见关联页面。
		pages, err := s.loadVisiblePageTitles(ctx, req, visibleIDs)
		if err != nil {
			return nil, err
		}
		generated, err := s.generationTaskFiles(ctx, req, visibleIDs)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if permissions[row.ID] < model.PERMISSION_VIEW_ONLY {
				continue
			}
			visiblePages := pages.visiblePages[row.ID]
			if !generated[row.ID] && len(visiblePages) == 0 {
				continue
			}
			if keyword != "" && !strings.Contains(strings.ToLower(row.Path), keyword) && !wikiQueueTitlesMatch(visiblePages, keyword) {
				continue
			}
			result.Total++
			result.StatusCounts[row.Status]++
		}
	}
}

// generationTaskFiles 返回存在 Wiki 生成任务的文档集合。
func (s *WikiDocumentQueueService) generationTaskFiles(ctx context.Context, req WikiDocumentQueueRequest, fileIDs []int64) (map[int64]bool, error) {
	result := make(map[int64]bool, len(fileIDs))
	if len(fileIDs) == 0 {
		return result, nil
	}
	var ids []int64
	if err := s.db.WithContext(ctx).Table("rag_jobs").Distinct("related_id").
		Where("eid = ? AND type = ? AND related_id IN ?", req.Eid, model.WikiPageGenerationJobType, fileIDs).
		Pluck("related_id", &ids).Error; err != nil {
		return nil, err
	}
	for _, id := range ids {
		result[id] = true
	}
	return result, nil
}

// wikiQueueTitlesMatch 判断任一可见页面标题是否命中关键字（大小写不敏感）。
func wikiQueueTitlesMatch(titles []string, keyword string) bool {
	for _, title := range titles {
		if strings.Contains(strings.ToLower(title), keyword) {
			return true
		}
	}
	return false
}

func (s *WikiDocumentQueueService) Pages(ctx context.Context, req WikiDocumentQueueRequest, fileID int64) (*WikiDocumentQueuePagesResponse, error) {
	req.Page, req.Size = wikiDocumentPagination(req.Page, req.Size, 20)
	var files []wikiDocumentFile
	if err := s.queueFiles(ctx, req).Select(wikiDocumentQueueFileColumns).
		Where("files.id = ?", fileID).Find(&files).Error; err != nil {
		return nil, err
	}
	projections, err := s.project(ctx, req, files)
	if err != nil {
		return nil, err
	}
	if len(projections) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	p := projections[0]
	start, end := wikiDocumentRange(req.Page, req.Size, len(p.pages))
	return &WikiDocumentQueuePagesResponse{Document: p.document, Items: append([]WikiDocumentQueuePage{}, p.pages[start:end]...), Total: int64(len(p.pages)), Page: req.Page, Size: req.Size}, nil
}

// queueFiles 构造文档队列的基础查询。
// 队列成员、状态与排序时间都由 files.wiki_queue_status / wiki_queue_updated_time 直接给出
// （由 model.RefreshWikiQueueState 维护），因此这里不再做 rag_jobs 子查询与全量扫描。
func (s *WikiDocumentQueueService) queueFiles(ctx context.Context, req WikiDocumentQueueRequest) *gorm.DB {
	q := s.db.WithContext(ctx).Table("files").
		Joins("JOIN libraries ON libraries.id = files.library_id AND libraries.eid = files.eid").
		Where("files.eid = ? AND libraries.space_id = ? AND files.is_deleted = ? AND files.type = ?",
			req.Eid, req.SpaceID, false, model.FILE_TYPE_FILE).
		// wiki_queue_updated_time > 0 既排除不在队列的文档，又让 (eid, wiki_queue_updated_time)
		// 索引直接给出 ORDER BY 需要的顺序，避免对整库文件 filesort。
		Where("files.wiki_queue_updated_time > ?", 0)
	if req.LibraryID > 0 {
		q = q.Where("files.library_id = ?", req.LibraryID)
	}
	if status := strings.TrimSpace(req.Status); status != "" {
		q = q.Where("files.wiki_queue_status = ?", status)
	} else {
		// 未指定状态时才需要排除空状态；指定状态时等式已覆盖，避免与 > 0 条件重复。
		q = q.Where("files.wiki_queue_status <> ?", model.WikiQueueStatusNone)
	}
	if keyword := strings.ToLower(strings.TrimSpace(req.Keyword)); keyword != "" {
		pattern := "%" + keyword + "%"
		q = q.Where(
			"(LOWER(files.path) LIKE ? OR EXISTS (?))",
			pattern,
			s.db.WithContext(ctx).Table("wiki_page_sources").
				Select("1").
				Joins("JOIN wiki_pages ON wiki_pages.id = wiki_page_sources.page_id AND wiki_pages.eid = wiki_page_sources.eid").
				Where("wiki_page_sources.eid = ? AND wiki_page_sources.source_file_id = files.id", req.Eid).
				Where("LOWER(wiki_pages.title) LIKE ?", pattern),
		)
	}
	return q
}

// queueWindow 按队列时间倒序取一页窗口，使用 (wiki_queue_updated_time, id) 游标避免深分页重复扫描。
func (s *WikiDocumentQueueService) queueWindow(ctx context.Context, req WikiDocumentQueueRequest, cursor wikiDocumentFile, limit int) ([]wikiDocumentFile, error) {
	q := s.queueFiles(ctx, req).Select(wikiDocumentQueueFileColumns)
	if cursor.ID != 0 {
		q = q.Where("(files.wiki_queue_updated_time < ? OR (files.wiki_queue_updated_time = ? AND files.id < ?))",
			cursor.QueueUpdatedTime, cursor.QueueUpdatedTime, cursor.ID)
	}
	var files []wikiDocumentFile
	if err := q.Order("files.wiki_queue_updated_time DESC, files.id DESC").Limit(limit).Find(&files).Error; err != nil {
		return nil, err
	}
	return files, nil
}

func (s *WikiDocumentQueueService) project(ctx context.Context, req WikiDocumentQueueRequest, files []wikiDocumentFile) ([]wikiDocumentProjection, error) {
	result := make([]wikiDocumentProjection, 0, len(files))
	if len(files) == 0 {
		return result, nil
	}
	fileIDs := make([]int64, 0, len(files))
	for _, f := range files {
		fileIDs = append(fileIDs, f.ID)
	}
	permissions, err := s.filePermissions(ctx, req, files)
	if err != nil {
		return nil, err
	}
	visible := files[:0]
	fileIDs = fileIDs[:0]
	for _, f := range files {
		if permissions[f.ID] >= model.PERMISSION_VIEW_ONLY {
			visible = append(visible, f)
			fileIDs = append(fileIDs, f.ID)
		}
	}
	files = visible
	if len(files) == 0 {
		return result, nil
	}
	db := s.db.WithContext(ctx)
	latestGenerationIDs := db.Model(&model.RagJob{}).Select("MAX(job_id)").Where("eid = ? AND type = ? AND related_id IN ?", req.Eid, model.WikiPageGenerationJobType, fileIDs).Group("related_id")
	var generationJobs []model.RagJob
	if err := db.Select("job_id, related_id, status, failure_reason, updated_time").Where("job_id IN (?)", latestGenerationIDs).Find(&generationJobs).Error; err != nil {
		return nil, err
	}
	generations := make(map[int64]model.RagJob, len(generationJobs))
	for _, j := range generationJobs {
		generations[j.RelatedId] = j
	}
	var sources []model.WikiPageSource
	if err := db.Select("source_file_id, page_id").Where("eid = ? AND source_file_id IN ?", req.Eid, fileIDs).Find(&sources).Error; err != nil {
		return nil, err
	}
	sourcePageIDs := make(map[int64]struct{})
	for _, src := range sources {
		sourcePageIDs[src.PageID] = struct{}{}
	}
	pageIDs := make([]int64, 0, len(sourcePageIDs))
	for id := range sourcePageIDs {
		pageIDs = append(pageIDs, id)
	}
	var pages []model.WikiPage
	if err := wikiDocumentIDBatches(pageIDs, func(ids []int64) error {
		var batch []model.WikiPage
		if err := db.Select("id, eid, space_id, library_id, current_version_id, title, slug, page_type, status, updated_time").Where("eid = ? AND space_id = ? AND id IN ?", req.Eid, req.SpaceID, ids).Find(&batch).Error; err != nil {
			return err
		}
		pages = append(pages, batch...)
		return nil
	}); err != nil {
		return nil, err
	}
	pagePerms := map[int64]int{}
	if err := wikiDocumentIDBatches(pages, func(batch []model.WikiPage) error {
		permissions, err := batchGetWikiPermissionsWithPages(req.Eid, model.RESOURCE_TYPE_WIKI_PAGE, batch, req.UserID, ctx)
		if err == nil {
			for id, permission := range permissions {
				pagePerms[id] = permission
			}
		}
		return err
	}); err != nil {
		return nil, err
	}
	var taskRows []wikiRetryQueueJobRow
	versionIDs := []int64{}
	for _, p := range pages {
		if pagePerms[p.ID] < model.PERMISSION_VIEW_ONLY {
			continue
		}
		taskRows = append(taskRows, wikiRetryQueueJobRow{Eid: req.Eid, RelatedID: p.ID, CurrentVersionID: p.CurrentVersionID})
		if p.CurrentVersionID > 0 {
			versionIDs = append(versionIDs, p.CurrentVersionID)
		}
	}
	tasks := map[int64]wikiRetryQueueJobRow{}
	pagesWithTasks := map[int64]bool{}
	if err := wikiDocumentIDBatches(taskRows, func(rows []wikiRetryQueueJobRow) error {
		visiblePageIDs := make([]int64, 0, len(rows))
		for _, row := range rows {
			visiblePageIDs = append(visiblePageIDs, row.RelatedID)
		}
		var historicalPageIDs []int64
		if err := db.Model(&model.RagJob{}).Distinct("related_id").Where("eid = ? AND type = ? AND related_id IN ?", req.Eid, wikiPageVectorizationJobType, visiblePageIDs).Pluck("related_id", &historicalPageIDs).Error; err != nil {
			return err
		}
		for _, id := range historicalPageIDs {
			pagesWithTasks[id] = true
		}
		current, err := loadCurrentWikiVectorizationJobs(ctx, s.db, rows)
		if err != nil {
			return err
		}
		current, err = (&wikiRetryQueueService{db: s.db}).markPartiallyFailedWikiJobs(ctx, current)
		if err != nil {
			return err
		}
		for _, j := range current {
			tasks[j.RelatedID] = j
		}
		return nil
	}); err != nil {
		return nil, err
	}
	var versions []model.WikiPageVersion
	if err := wikiDocumentIDBatches(versionIDs, func(ids []int64) error {
		var batch []model.WikiPageVersion
		if err := db.Select("id, page_id, is_published").Where("eid = ? AND id IN ?", req.Eid, ids).Find(&batch).Error; err != nil {
			return err
		}
		versions = append(versions, batch...)
		return nil
	}); err != nil {
		return nil, err
	}
	published := map[int64]int64{}
	for _, v := range versions {
		if v.IsPublished {
			published[v.ID] = v.PageID
		}
	}
	pageViews := map[int64]WikiDocumentQueuePage{}
	for _, p := range pages {
		if pagePerms[p.ID] < model.PERMISSION_VIEW_ONLY {
			continue
		}
		item := WikiDocumentQueuePage{PageID: p.ID, PageSlug: p.Slug, Title: p.Title, PageType: p.PageType, PageStatus: p.Status, UpdatedTime: p.UpdatedTime, VectorizationStatus: "not_required"}
		if p.CurrentVersionID > 0 {
			v := p.CurrentVersionID
			item.CurrentVersionID = &v
		}
		if published[p.CurrentVersionID] == p.ID {
			item.VectorizationStatus = "not_started"
			if job, ok := tasks[p.ID]; ok {
				item.VectorizationStatus = wikiDocumentStatus(job.Status)
				id := job.JobID
				item.VectorizationTaskID = &id
				item.UpdatedTime = job.UpdatedTime
				item.RetryCount = wikiManualRetryCount(job.StartParameters)
				if item.VectorizationStatus == "failed" {
					item.FailureCode, item.FailureSummary = wikiFailureDisplay(model.WikiPageVectorizationJobType, job.Status, job.FailureReason)
					item.RetryEligible = job.Status == model.RagJobStatusFailed && pagePerms[p.ID] >= model.PERMISSION_EDIT_KNOWLEDGE
				}
			}
		}
		pageViews[p.ID] = item
	}
	perFile := map[int64]map[int64]struct{}{}
	for _, src := range sources {
		if perFile[src.SourceFileID] == nil {
			perFile[src.SourceFileID] = map[int64]struct{}{}
		}
		perFile[src.SourceFileID][src.PageID] = struct{}{}
	}
	for _, f := range files {
		gen, hasGeneration := generations[f.ID]
		// 状态直接取 files.wiki_queue_status：Count 统计读的就是这一列，
		// 列表若改用实时重算的聚合状态，两侧就会给出不同数字（列表 0 行、统计仍有 1 条）。
		p := wikiDocumentProjection{document: WikiDocumentQueueItem{FileID: f.ID, Title: model.FileDisplayName(f.Path), LibraryID: f.LibraryID, LibraryName: f.LibraryName, GenerationStatus: "not_started", Status: f.Status, UpdatedTime: f.UpdatedTime, RetryTaskIDs: []int64{}}, pages: []WikiDocumentQueuePage{}}
		doc := &p.document
		hasVisibleTask := false
		if hasGeneration {
			id := gen.JobID
			doc.GenerationTaskID = &id
			doc.GenerationStatus = wikiDocumentStatus(gen.Status)
			doc.UpdatedTime = gen.UpdatedTime
			if doc.GenerationStatus == "failed" {
				doc.FailureCode, doc.FailureSummary = wikiFailureDisplay(model.WikiPageGenerationJobType, gen.Status, gen.FailureReason)
				if gen.Status == model.RagJobStatusFailed && permissions[f.ID] >= model.PERMISSION_EDIT_KNOWLEDGE {
					doc.RetryTaskIDs = append(doc.RetryTaskIDs, gen.JobID)
				}
			}
		}
		for pageID := range perFile[f.ID] {
			item, ok := pageViews[pageID]
			if !ok {
				continue
			}
			p.pages = append(p.pages, item)
			if pagesWithTasks[pageID] {
				hasVisibleTask = true
			}
		}
		sort.Slice(p.pages, func(i, j int) bool {
			if p.pages[i].UpdatedTime == p.pages[j].UpdatedTime {
				return p.pages[i].PageID > p.pages[j].PageID
			}
			return p.pages[i].UpdatedTime > p.pages[j].UpdatedTime
		})
		for _, item := range p.pages {
			switch item.VectorizationStatus {
			case "success":
				doc.PageCounts.Success++
			case "failed":
				doc.PageCounts.Failed++
			case "processing":
				doc.PageCounts.Processing++
			case "waiting":
				doc.PageCounts.Waiting++
			case "not_required":
				doc.PageCounts.NotRequired++
			default:
				doc.PageCounts.Pending++
			}
			if item.UpdatedTime > doc.UpdatedTime {
				doc.UpdatedTime = item.UpdatedTime
			}
			if doc.FailureSummary == "" && item.FailureSummary != "" {
				doc.FailureCode, doc.FailureSummary = item.FailureCode, item.FailureSummary
			}
			if doc.GenerationStatus != "failed" && item.RetryEligible {
				doc.RetryTaskIDs = append(doc.RetryTaskIDs, *item.VectorizationTaskID)
			}
		}
		if !hasGeneration && !hasVisibleTask {
			continue
		}
		doc.PageCounts.Total = len(p.pages)
		doc.RetryEligible = len(doc.RetryTaskIDs) > 0
		sort.Slice(doc.RetryTaskIDs, func(i, j int) bool { return doc.RetryTaskIDs[i] < doc.RetryTaskIDs[j] })
		search := []string{doc.Title, f.Path, doc.FailureSummary}
		for _, page := range p.pages {
			search = append(search, page.Title, page.FailureSummary)
		}
		p.searchable = strings.ToLower(strings.Join(search, "\n"))
		result = append(result, p)
	}
	return result, nil
}

// filePermissions 批量解析候选文件权限：按库加载 filetree/libperms 快照后在内存走父链判定，
// 避免逐文件 file+permissions 查询（每文件 2 条 SQL）。快照不可用时该库回退 DB 批量路径。
func (s *WikiDocumentQueueService) filePermissions(ctx context.Context, req WikiDocumentQueueRequest, files []wikiDocumentFile) (map[int64]int, error) {
	perLibrary := make(map[int64][]int64, 4)
	for _, f := range files {
		perLibrary[f.LibraryID] = append(perLibrary[f.LibraryID], f.ID)
	}
	result := make(map[int64]int, len(files))
	for libraryID, fileIDs := range perLibrary {
		permissions, ok, err := s.libraryFilePermissions(ctx, req, libraryID, fileIDs)
		if err != nil {
			return nil, err
		}
		if !ok {
			permissions, err = common.BatchGetUserPermissions(req.Eid, model.RESOURCE_TYPE_FILE, fileIDs, req.UserID, ctx)
			if err != nil {
				return nil, err
			}
		}
		for id, permission := range permissions {
			result[id] = permission
		}
	}
	return result, nil
}

// libraryFilePermissions 单库快照批量解析；ok=false 表示该库不可用快照，调用方回退 DB。
func (s *WikiDocumentQueueService) libraryFilePermissions(ctx context.Context, req WikiDocumentQueueRequest, libraryID int64, fileIDs []int64) (map[int64]int, bool, error) {
	if libraryID <= 0 || !wikiLibraryFilesWithinSnapshotThreshold(ctx, s.db, req.Eid, libraryID) {
		return nil, false, nil
	}
	tree, filePerms, err := loadCapabilitySnapshots(ctx, req.Eid, libraryID)
	if err != nil {
		logger.SysWarnf("【Wiki文档队列】知识库%d文件快照加载失败，回退DB批量路径：%v", libraryID, err)
		return nil, false, nil
	}
	resolver, err := common.NewWikiPermissionResolver(req.Eid, req.UserID, ctx)
	if err != nil {
		return nil, false, err
	}
	resolver.UseLibrarySnapshots(nil, nil, tree, filePerms)
	permissions, err := resolver.BatchGetFilePermissions(fileIDs)
	if err != nil {
		logger.SysWarnf("【Wiki文档队列】知识库%d文件快照解析失败，回退DB批量路径：%v", libraryID, err)
		return nil, false, nil
	}
	return permissions, true, nil
}

// wikiDocumentStatus 与 model.WikiQueueStatusFromJobStatus 同源，保证展示口径与队列状态列一致。
func wikiDocumentStatus(raw string) string {
	return model.WikiQueueStatusFromJobStatus(raw)
}

func wikiDocumentPagination(page, size, fallback int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = fallback
	}
	if size > 100 {
		size = 100
	}
	return page, size
}
func wikiDocumentRange(page, size, total int) (int, int) {
	start, end := wikiRetryQueuePageRange(page, size)
	if start > int64(total) {
		start = int64(total)
	}
	if end > int64(total) {
		end = int64(total)
	}
	return int(start), int(end)
}

func wikiDocumentIDBatches[T any](items []T, visit func([]T) error) error {
	for start := 0; start < len(items); start += wikiDocumentIDBatchSize {
		end := start + wikiDocumentIDBatchSize
		if end > len(items) {
			end = len(items)
		}
		if err := visit(items[start:end]); err != nil {
			return err
		}
	}
	return nil
}
