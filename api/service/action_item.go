package service

import (
	"context"
	"errors"
	"strings"

	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

// ActionItemView is one business identity across proposal -> action -> result.
// Plan/Run/Result remain technical/asset children and are navigated by their IDs.
type ActionItemView struct {
	ItemID          string                 `json:"item_id"`
	OpportunityID   string                 `json:"opportunity_id"`
	Title           string                 `json:"title"`
	Type            string                 `json:"type"`
	TypeLabel       string                 `json:"type_label"`
	Stage           string                 `json:"stage"`
	ProgressStatus  string                 `json:"progress_status"`
	IsRead          bool                   `json:"is_read"`
	IsTrashed       bool                   `json:"is_trashed"`
	IsStale         bool                   `json:"is_stale"`
	SourceType      string                 `json:"source_type"`
	SourceID        string                 `json:"source_id"`
	SourceInsightID string                 `json:"source_insight_id"`
	SourceMeetingID string                 `json:"source_meeting_id"`
	SourceRefs      []ActionSourceRefView  `json:"source_refs,omitempty"`
	PlanID          string                 `json:"plan_id,omitempty"`
	ActionID        string                 `json:"action_id,omitempty"`
	RunID           string                 `json:"run_id,omitempty"`
	ResultAssetID   string                 `json:"result_asset_id,omitempty"`
	Opportunity     *ActionOpportunityView `json:"opportunity,omitempty"`
	Plan            *ActionPlanView        `json:"plan,omitempty"`
	Result          *ActionResultAssetView `json:"result,omitempty"`
	CreatedTime     int64                  `json:"created_time"`
	UpdatedTime     int64                  `json:"updated_time"`
}

type ActionSourceRefView struct {
	Role          string `json:"role"`
	SourceType    string `json:"source_type"`
	CanonicalID   string `json:"canonical_id"`
	SourceVersion string `json:"source_version,omitempty"`
}

type ActionItemCounts struct {
	Proposal        int64 `json:"proposal"`
	Action          int64 `json:"action"`
	Result          int64 `json:"result"`
	Trash           int64 `json:"trash"`
	UnreadProposals int64 `json:"unread_proposals"`
}

type ActionItemPage struct {
	Items    []*ActionItemView `json:"items"`
	Total    int64             `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
	Counts   ActionItemCounts  `json:"counts"`
}

func (s *ActionRuntimeService) actionItemView(ctx context.Context, eid, ownerID int64, record *model.ActionOpportunityRecord) (*ActionItemView, error) {
	item := &ActionItemView{
		ItemID: record.OpportunityID, OpportunityID: record.OpportunityID,
		Title: record.Title, Type: record.OpportunityType, TypeLabel: record.TypeLabel,
		Stage: record.Stage, IsRead: record.IsRead, IsTrashed: record.IsTrashed,
		SourceType: record.SourceType, SourceID: record.SourceID,
		SourceMeetingID: record.SourceMeetingID, SourceInsightID: record.SourceInsightID,
		CreatedTime: record.CreatedTime, UpdatedTime: record.UpdatedTime, ProgressStatus: record.Status,
	}
	refs, err := model.ListActionSourceRefs(ctx, eid, model.ActionSourceParentOpportunity, record.OpportunityID)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		item.SourceRefs = append(item.SourceRefs, ActionSourceRefView{Role: ref.Role, SourceType: ref.SourceType, CanonicalID: ref.CanonicalID, SourceVersion: ref.SourceVersion})
	}
	opportunity, err := model.GetActionOpportunityForUser(ctx, eid, ownerID, record.OpportunityID)
	if err != nil {
		return nil, err
	}
	item.Opportunity, err = s.actionOpportunityView(ctx, eid, opportunity)
	if err != nil {
		return nil, err
	}
	// An unplanned meeting proposal is no longer executable after the insight is regenerated.
	// Mark it for the UI without mutating or deleting historical opportunity records.
	if record.Stage == model.ActionItemStageProposal && (record.SourceType == model.SourceTypeInsight || record.SourceType == ActionOpportunitySourceMeetingInsight) {
		fileID, sourceErr := actionOpportunityFileID(ctx, record)
		if sourceErr == nil {
			file, fileErr := model.GetFileByID(eid, fileID, ctx)
			if fileErr != nil && !errors.Is(fileErr, gorm.ErrRecordNotFound) {
				return nil, fileErr
			}
			item.IsStale = file == nil || record.InsightGeneration != file.InsightGeneration
		}
	}
	plan, err := model.GetActionPlanForBusinessItem(ctx, eid, ownerID, record.OpportunityID, record.Stage)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return item, nil
	}
	if err != nil {
		return nil, err
	}
	item.PlanID = plan.Record.PlanID
	// A plan already created from historical evidence must remain navigable.
	item.IsStale = false
	item.Plan, err = s.actionPlanView(ctx, eid, ownerID, plan)
	if err != nil {
		return nil, err
	}
	item.ActionID = plan.Record.ActionID
	if record.Stage == model.ActionItemStageProposal {
		item.ProgressStatus = plan.Record.Status
	}
	if plan.Record.ActionID != "" {
		summaries, summaryErr := listActionSummaries(ctx, eid, []*model.ActionPlanRecord{plan.Record})
		if summaryErr != nil {
			return nil, summaryErr
		}
		if summary := summaries[plan.Record.PlanID]; summary != nil {
			item.ProgressStatus = summary.Status
			if summary.LatestRun != nil {
				item.RunID = summary.LatestRun.RunID
			}
			item.ResultAssetID = summary.ResultAssetID
			item.Plan.ActionSummary = summary
			if summary.ResultAssetID != "" {
				asset, assetErr := model.GetActionResultAssetForUser(ctx, eid, ownerID, summary.ResultAssetID)
				if assetErr != nil {
					return nil, assetErr
				}
				// 兜底：已归档（用户删掉的）成果不能挂到事项上。
				//
				// listActionSummaries 已经排除了 archived，这里是第二道防线：
				// 若将来有别的路径把 archived 的 result_asset_id 带进来（比如
				// 缓存、历史摘要字段），不应该让它在抽屉的「成果」tab 里复活。
				// 只跳过渲染、不报错：事项本身仍然要正常返回。
				if asset.Record.Status != model.ActionResultAssetStatusArchived {
					item.Result, assetErr = s.actionResultAssetView(ctx, asset)
					if assetErr != nil {
						return nil, assetErr
					}
				} else {
					item.ResultAssetID = ""
				}
			}
		}
	}
	return item, nil
}

func (s *ActionRuntimeService) GetActionItem(ctx context.Context, eid, ownerID int64, itemID string) (*ActionItemView, error) {
	source, err := model.GetActionOpportunityForUser(ctx, eid, ownerID, itemID)
	if err != nil {
		return nil, mapActionNotFound(err, ErrActionOpportunityNotFound)
	}
	return s.actionItemView(ctx, eid, ownerID, source.Record)
}

func (s *ActionRuntimeService) ListActionItems(ctx context.Context, eid, ownerID int64, filter model.ActionItemFilter) (*ActionItemPage, error) {
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.PageSize < 1 {
		filter.PageSize = 20
	}
	if filter.PageSize > 100 {
		filter.PageSize = 100
	}
	records, total, err := model.ListActionItemsForUserPage(ctx, eid, ownerID, filter)
	if err != nil {
		return nil, err
	}
	items := make([]*ActionItemView, 0, len(records))
	for _, record := range records {
		view, viewErr := s.actionItemView(ctx, eid, ownerID, record)
		if viewErr != nil {
			return nil, viewErr
		}
		items = append(items, view)
	}
	countFilter := filter
	countFilter.Status = ""
	countFilter.Read = "" // tab counts describe all unread/read records, not only the selected read filter
	countFilter.Stage = ""
	countFilter.Trashed = false
	countFilter.Page = 1
	countFilter.PageSize = 1
	counts := ActionItemCounts{}
	for _, entry := range []struct {
		stage  string
		target *int64
	}{
		{model.ActionItemStageProposal, &counts.Proposal},
		{model.ActionItemStageAction, &counts.Action},
	} {
		countFilter.Stage = entry.stage
		_, count, countErr := model.ListActionItemsForUserPage(ctx, eid, ownerID, countFilter)
		if countErr != nil {
			return nil, countErr
		}
		*entry.target = count
	}
	// 成果角标改从成果表统计，与成果列表（/api/actions/results）同口径。
	//
	// WHY 不再数 action_opportunities.stage='result'：成果删除是软删
	// （action_result_assets.status=archived），而事项的 stage 不会回退，
	// 于是「事项还在 result 阶段、成果已被归档」的记录会让角标虚高，
	// 出现「角标 3、列表 0」。成果列表只读 action_result_assets 且排除
	// archived，这里必须用同一张表和同一个过滤条件，角标才等于点开后的条数。
	//
	// **必须带会议/录音过滤**：上面两项（proposal / action）走 countFilter，
	// 里面含 MeetingID / RecordingFileID；而成果这一项以前没有任何范围条件，
	// 统计的是**全企业**的成果。于是录音详情的「行动」角标 =
	// 本会议提议 + 本会议行动 + 全企业成果，用户看到「角标 4、抽屉 2 条」。
	//
	// 注意：前端实际传的是 **recording file id**
	// （`listItemsBySource(recordingFileId: meetingId)`），不是 meeting_id。
	// 所以要先把文件 id 映射到 meeting canonical id，否则过滤条件恒为空、
	// 修了等于没修。
	resultMeetingIDs, idErr := model.ResolveMeetingCanonicalIDs(ctx, eid, countFilter.MeetingID, countFilter.RecordingFileID)
	if idErr != nil {
		return nil, idErr
	}
	// 调用方给了范围（meeting / recording file），但映射不到任何 meeting id：
	// 说明这个录音还没有 canonical 身份，本会议的成果必然是 0 条。
	// **不能**因为集合为空就把过滤条件整个略过 —— 那会退化成全企业统计，
	// 角标虚高的 bug 就重现了（且只在部分会议出现，更难排查）。
	scoped := strings.TrimSpace(countFilter.MeetingID) != "" || strings.TrimSpace(countFilter.RecordingFileID) != ""
	if scoped && len(resultMeetingIDs) == 0 {
		counts.Result = 0
	} else {
		_, counts.Result, err = model.QueryActionResultAssetsForUser(ctx, eid, ownerID, model.ActionResultAssetFilter{
			MeetingIDs: resultMeetingIDs,
			InsightID:  countFilter.InsightID,
			Page:       1,
			PageSize:   1,
		})
		if err != nil {
			return nil, err
		}
	}
	countFilter.Stage = model.ActionItemStageProposal
	countFilter.Read = "unread"
	_, counts.UnreadProposals, err = model.ListActionItemsForUserPage(ctx, eid, ownerID, countFilter)
	if err != nil {
		return nil, err
	}
	countFilter.Read = ""
	countFilter.Stage = ""
	countFilter.Trashed = true
	_, counts.Trash, err = model.ListActionItemsForUserPage(ctx, eid, ownerID, countFilter)
	if err != nil {
		return nil, err
	}
	return &ActionItemPage{Items: items, Total: total, Page: filter.Page, PageSize: filter.PageSize, Counts: counts}, nil
}
