package model

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

type Conversation struct {
	ConversationID                    int64  `json:"conversation_id" gorm:"column:conversation_id;primaryKey;autoIncrement"`
	Eid                               int64  `json:"eid" gorm:"column:eid;not null;index:idx_conversation_user_agent"`
	UserID                            int64  `json:"user_id" gorm:"column:user_id;not null;index:idx_conversation_user_agent"`
	AgentID                           int64  `json:"agent_id" gorm:"column:agent_id;not null;index:idx_conversation_user_agent"`
	VisitorID                         string `json:"visitor_id" gorm:"column:visitor_id;size:64;default:''"`
	Source                            string `json:"source" gorm:"column:source;size:32;not null;default:'console'"`
	Title                             string `json:"title" gorm:"column:title;size:255"`
	Status                            int    `json:"status" gorm:"column:status;default:1"`
	ConversationType                  int    `json:"conversation_type" gorm:"column:conversation_type;default:0"`
	LastMessage                       string `json:"last_message" gorm:"column:last_message;type:text"`
	DeletedTime                       int64  `json:"deleted_time" gorm:"not null"`
	Quota                             int    `json:"quota" gorm:"default:0"`
	TotalTokens                       int    `json:"total_tokens" gorm:"default:0"`
	ChannelConversationID             string `json:"channel_conversation_id" gorm:"column:channel_conversation_id;type:varchar(255)"`
	ChannelConversationExpirationTime int64  `json:"channel_conversation_expiration_time" gorm:"column:channel_conversation_expiration_time;default:0"`
	Model                             string `json:"model" gorm:"column:model;size:255"`
	FileID                            int64  `json:"file_id" gorm:"column:file_id;default:0"`
	DocumentType                      string `json:"document_type" gorm:"column:document_type;size:32;not null;default:'none';index"`
	DocumentID                        int64  `json:"document_id" gorm:"column:document_id;default:0;index"`
	Agent                             *Agent `json:"agent" gorm:"-"`
	User                              *User  `json:"user" gorm:"-"`
	BaseModel
}

func normalizeConversationSource(source string, visitorID string) string {
	visitorID = strings.TrimSpace(visitorID)
	source = strings.TrimSpace(source)
	if visitorID != "" && (source == "" || source == MessageRequestSourceConsole) {
		return MessageRequestSourceH5
	}
	if source == "" {
		return MessageRequestSourceConsole
	}
	return source
}

func applyVisitorConversationScope(query *gorm.DB, visitorID string) *gorm.DB {
	visitorID = strings.TrimSpace(visitorID)
	if visitorID == "" || query == nil {
		return query
	}
	return query.Where("visitor_id = ? AND (source = ? OR source = ?)", visitorID, MessageRequestSourceH5, MessageRequestSourceAPI)
}

func (c *Conversation) BeforeSave(tx *gorm.DB) error {
	c.VisitorID = strings.TrimSpace(c.VisitorID)
	c.Source = normalizeConversationSource(c.Source, c.VisitorID)
	return nil
}

func (c *Conversation) AfterFind(tx *gorm.DB) error {
	c.VisitorID = strings.TrimSpace(c.VisitorID)
	c.Source = normalizeConversationSource(c.Source, c.VisitorID)
	return nil
}

type conversationMessageCountResult struct {
	ConversationID int64 `gorm:"column:conversation_id"`
	MessageCount   int64 `gorm:"column:message_count"`
}

type conversationFirstMessageResult struct {
	ConversationID int64  `gorm:"column:conversation_id"`
	ID             int64  `gorm:"column:id"`
	Message        string `gorm:"column:message"`
}

const (
	ConversationStatusActive   = 1
	ConversationStatusArchived = 2
	ConversationStatusDeleted  = 0
)

const (
	ConversationTypeOfficial = 0
	ConversationTypeDebug    = 1
)

func CreateConversation(conversation *Conversation) error {
	return DB.Create(conversation).Error
}

func CreateConversationWithContext(ctx context.Context, conversation *Conversation) error {
	return DB.WithContext(ctx).Create(conversation).Error
}

func GetConversationByID(eid int64, user_id int64, conversation_id int64) (*Conversation, error) {
	var conversation Conversation
	err := DB.Where("eid = ? AND conversation_id = ? and user_id = ?", eid, conversation_id, user_id).First(&conversation).Error
	if err != nil {
		return nil, err
	}
	conversation.LoadAgent()
	return &conversation, nil
}

func GetConversationByIDWithVisitor(eid int64, userID int64, conversationID int64, visitorID string) (*Conversation, error) {
	var conversation Conversation
	query := DB.Where("eid = ? AND conversation_id = ? AND user_id = ?", eid, conversationID, userID)
	query = applyVisitorConversationScope(query, visitorID)
	if err := query.First(&conversation).Error; err != nil {
		return nil, err
	}
	conversation.LoadAgent()
	return &conversation, nil
}

func AdminGetConversationByID(eid int64, conversation_id int64) (*Conversation, error) {
	var conversation Conversation
	err := DB.Where("eid =? AND conversation_id =?", eid, conversation_id).First(&conversation).Error
	if err != nil {
		return nil, err
	}
	return &conversation, nil
}

func GetConversationAccessByID(eid int64, userID int64, conversationID int64) (*Conversation, error) {
	var conversation Conversation
	err := DB.Select("conversation_id", "eid", "user_id", "agent_id", "status", "conversation_type", "file_id", "model", "source").
		Where("eid = ? AND conversation_id = ? AND user_id = ?", eid, conversationID, userID).
		First(&conversation).Error
	if err != nil {
		return nil, err
	}
	return &conversation, nil
}

func AdminGetConversationAccessByID(eid int64, conversationID int64) (*Conversation, error) {
	var conversation Conversation
	err := DB.Select("conversation_id", "eid", "user_id", "agent_id", "status", "conversation_type", "file_id", "model", "source").
		Where("eid = ? AND conversation_id = ?", eid, conversationID).
		First(&conversation).Error
	if err != nil {
		return nil, err
	}
	return &conversation, nil
}

func GetConversationsByUserID(eid int64, userID int64) ([]*Conversation, error) {
	var conversations []*Conversation
	err := DB.Where("eid = ? AND user_id = ?", eid, userID).Order("updated_time DESC").Find(&conversations).Error
	if err != nil {
		return nil, err
	}
	for _, conversation := range conversations {
		conversation.LoadAgent()
	}
	return conversations, nil
}

func GetConversationsByUserIDAndType(eid, userID, agentID int64, convType int) ([]*Conversation, error) {
	var conversations []*Conversation
	query := DB.Where("eid = ? AND user_id = ?", eid, userID)
	if convType >= 0 {
		query = query.Where("conversation_type = ?", convType)
	}
	if agentID > 0 {
		query = query.Where("agent_id = ?", agentID)
	}
	err := query.Order("updated_time DESC").Find(&conversations).Error
	if err != nil {
		return nil, err
	}
	for _, conversation := range conversations {
		conversation.LoadAgent()
	}
	return conversations, nil
}

func GetConversationsByUserIDAndTypeWithVisitor(eid, userID, agentID int64, convType int, visitorID string) ([]*Conversation, error) {
	var conversations []*Conversation
	query := DB.Where("eid = ? AND user_id = ?", eid, userID)
	query = applyVisitorConversationScope(query, visitorID)
	if convType >= 0 {
		query = query.Where("conversation_type = ?", convType)
	}
	if agentID > 0 {
		query = query.Where("agent_id = ?", agentID)
	}
	if err := query.Order("updated_time DESC").Find(&conversations).Error; err != nil {
		return nil, err
	}
	for _, conversation := range conversations {
		conversation.LoadAgent()
	}
	return conversations, nil
}

func GetConversationsByUserIDAndTypeWithVisitorPaged(eid, userID, agentID int64, convType int, visitorID string, keyword string, offset, limit int) ([]*Conversation, int64, error) {
	return GetConversationsByUserIDAndTypeWithVisitorPagedAndDocumentType(eid, userID, agentID, convType, visitorID, "", keyword, offset, limit)
}

func GetConversationsByUserIDAndTypeWithVisitorPagedAndDocumentType(eid, userID, agentID int64, convType int, visitorID, documentType, keyword string, offset, limit int) ([]*Conversation, int64, error) {
	query := DB.Where("eid = ? AND user_id = ?", eid, userID)
	query = applyVisitorConversationScope(query, visitorID)
	if convType >= 0 {
		query = query.Where("conversation_type = ?", convType)
	}
	if agentID > 0 {
		query = query.Where("agent_id = ?", agentID)
	}
	switch strings.ToLower(strings.TrimSpace(documentType)) {
	case DocumentTypeFile:
		query = query.Where("file_id > ? OR (document_type = ? AND document_id > ?)", 0, DocumentTypeFile, 0)
	case DocumentTypeWiki:
		query = query.Where("document_type = ? AND document_id > ?", DocumentTypeWiki, 0)
	case DocumentTypeFree:
		// 自由探讨 = 没有挂任何文档：过滤 document_type='none' 与历史空串 '' 的无文档会话；
		// file_id=0 条件确保不把挂了老式 file 文档但 document_type 为空的会话算进来。
		query = query.Where("file_id = 0 AND (document_type = ? OR document_type = '')", DocumentTypeNone)
	}
	if keyword != "" {
		query = query.Where("title LIKE ?", "%"+keyword+"%")
	}

	var total int64
	if err := query.Model(&Conversation{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var conversations []*Conversation
	if err := query.Order("updated_time DESC").Offset(offset).Limit(limit).Find(&conversations).Error; err != nil {
		return nil, 0, err
	}
	for _, conversation := range conversations {
		conversation.LoadAgent()
	}
	return conversations, total, nil
}

func GetUserConversationsWithFilter(eid, userID, agentID int64, keyword string, createdAtStart, createdAtEnd int64, offset, limit int) ([]*Conversation, int64, error) {
	query := DB.Where("eid = ? AND user_id = ?", eid, userID)

	if createdAtStart > 0 {
		query = query.Where("created_time >= ?", createdAtStart)
	}
	if createdAtEnd > 0 {
		query = query.Where("created_time <= ?", createdAtEnd)
	}

	if agentID > 0 {
		query = query.Where("agent_id = ?", agentID)
	}

	if keyword != "" {
		query = query.Where("title LIKE ?", "%"+keyword+"%")
	}

	var total int64
	if err := query.Model(&Conversation{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var conversations []*Conversation
	if err := query.Order("created_time DESC").Offset(offset).Limit(limit).Find(&conversations).Error; err != nil {
		return nil, 0, err
	}

	return conversations, total, nil
}

func GetUserConversationsWithFilterWithVisitor(eid, userID, agentID int64, keyword string, createdAtStart, createdAtEnd int64, visitorID string, offset, limit int) ([]*Conversation, int64, error) {
	query := DB.Where("eid = ? AND user_id = ?", eid, userID)
	query = applyVisitorConversationScope(query, visitorID)

	if createdAtStart > 0 {
		query = query.Where("created_time >= ?", createdAtStart)
	}
	if createdAtEnd > 0 {
		query = query.Where("created_time <= ?", createdAtEnd)
	}
	if agentID > 0 {
		query = query.Where("agent_id = ?", agentID)
	}
	if keyword != "" {
		query = query.Where("title LIKE ?", "%"+keyword+"%")
	}

	var total int64
	if err := query.Model(&Conversation{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var conversations []*Conversation
	if err := query.Order("created_time DESC").Offset(offset).Limit(limit).Find(&conversations).Error; err != nil {
		return nil, 0, err
	}

	return conversations, total, nil
}

func GetMessageCountByConversationID(conversationID int64) (int, error) {
	var count int64
	if err := DB.Model(&Message{}).Where("conversation_id = ?", conversationID).Count(&count).Error; err != nil {
		return 0, err
	}
	return int(count), nil
}

func GetFirstMessageByConversationID(conversationID int64) (string, error) {
	var msg Message
	if err := DB.Where("conversation_id = ?", conversationID).Order("created_time ASC").First(&msg).Error; err != nil {
		return "", err
	}
	return msg.Message, nil
}

func GetConversationMessageStatsByConversationIDs(conversationIDs []int64) (map[int64]int, map[int64]string, error) {
	messageCounts := make(map[int64]int)
	firstMessages := make(map[int64]string)

	uniqueConversationIDs := make([]int64, 0, len(conversationIDs))
	seen := make(map[int64]struct{}, len(conversationIDs))
	for _, conversationID := range conversationIDs {
		if conversationID <= 0 {
			continue
		}
		if _, ok := seen[conversationID]; ok {
			continue
		}
		seen[conversationID] = struct{}{}
		uniqueConversationIDs = append(uniqueConversationIDs, conversationID)
	}
	if len(uniqueConversationIDs) == 0 {
		return messageCounts, firstMessages, nil
	}

	var messageCountRows []conversationMessageCountResult
	if err := DB.Model(&Message{}).
		Select("conversation_id, COUNT(*) AS message_count").
		Where("conversation_id IN ?", uniqueConversationIDs).
		Group("conversation_id").
		Scan(&messageCountRows).Error; err != nil {
		return nil, nil, err
	}
	for _, row := range messageCountRows {
		messageCounts[row.ConversationID] = int(row.MessageCount)
	}

	firstTimeSubQuery := DB.Model(&Message{}).
		Select("conversation_id, MIN(created_time) AS first_created_time").
		Where("conversation_id IN ?", uniqueConversationIDs).
		Group("conversation_id")

	var firstMessageRows []conversationFirstMessageResult
	if err := DB.Table("messages AS m").
		Select("m.conversation_id, m.id, m.message").
		Joins("JOIN (?) AS first_times ON m.conversation_id = first_times.conversation_id AND m.created_time = first_times.first_created_time", firstTimeSubQuery).
		Where("m.conversation_id IN ?", uniqueConversationIDs).
		Order("m.conversation_id ASC").
		Order("m.id ASC").
		Scan(&firstMessageRows).Error; err != nil {
		return nil, nil, err
	}
	for _, row := range firstMessageRows {
		if _, ok := firstMessages[row.ConversationID]; ok {
			continue
		}
		firstMessages[row.ConversationID] = row.Message
	}

	return messageCounts, firstMessages, nil
}

func (c *Conversation) LoadAgent() error {
	agent, err := GetAgentByID(c.Eid, c.AgentID)
	if err != nil {
		return err
	}
	c.Agent = agent
	return nil
}

func (c *Conversation) LoadUser() error {
	user, err := GetUserByID(c.UserID)
	if err != nil {
		return err
	}
	c.User = user
	return nil
}

// GetBotConversation 查询 bot 会话（source=bot，按 visitor 精确匹配，未删除）
func GetBotConversation(eid, userID, agentID int64, visitorID string) (*Conversation, error) {
	var conversation Conversation
	err := DB.Where("eid = ? AND user_id = ? AND agent_id = ? AND visitor_id = ? AND deleted_time = 0",
		eid, userID, agentID, visitorID).Order("updated_time DESC").First(&conversation).Error
	return &conversation, err
}

func GetConversationsByAgentID(eid int64, agentID int64) ([]*Conversation, error) {
	var conversations []*Conversation
	err := DB.Where("eid = ? AND agent_id = ?", eid, agentID).Order("updated_time DESC").Find(&conversations).Error
	if err != nil {
		return nil, err
	}
	return conversations, nil
}

func GetAgentConversationsWithFilter(eid, agentID, userID int64, keyword string, createdAtStart, createdAtEnd int64, documentType string, documentID int64, offset, limit int) ([]*Conversation, int64, error) {
	return GetAgentConversationsWithFilterWithVisitor(eid, agentID, userID, keyword, createdAtStart, createdAtEnd, documentType, documentID, "", offset, limit)
}

func GetAgentConversationsWithFilterWithVisitor(eid, agentID, userID int64, keyword string, createdAtStart, createdAtEnd int64, documentType string, documentID int64, visitorID string, offset, limit int) ([]*Conversation, int64, error) {
	query := DB.Where("eid = ? AND agent_id = ?", eid, agentID)
	query = applyVisitorConversationScope(query, visitorID)

	if userID > 0 {
		query = query.Where("user_id = ?", userID)
	}

	if createdAtStart > 0 {
		query = query.Where("created_time >= ?", createdAtStart)
	}
	if createdAtEnd > 0 {
		query = query.Where("created_time <= ?", createdAtEnd)
	}

	if documentID > 0 {
		query = query.Where("document_type = ? AND document_id = ?", documentType, documentID)
	}

	if keyword != "" {
		query = query.Where("title LIKE ?", "%"+keyword+"%")
	}

	var total int64
	if err := query.Model(&Conversation{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var conversations []*Conversation
	if err := query.Order("created_time DESC").Offset(offset).Limit(limit).Find(&conversations).Error; err != nil {
		return nil, 0, err
	}

	return conversations, total, nil
}

func UpdateConversation(conversation *Conversation) error {
	return DB.Save(conversation).Error
}

func DeleteConversation(eid int64, conversation_id int64) error {
	return DB.Where("eid = ? AND conversation_id = ?", eid, conversation_id).Delete(&Conversation{}).Error
}

func DeleteConversationByUser(eid, userID, conversationID int64) error {
	return DB.Where("eid = ? AND conversation_id = ? AND user_id = ?", eid, conversationID, userID).Delete(&Conversation{}).Error
}

func GetConversationByIdAndUserId(eid int64, conversation_id int64, user_id int64) (*Conversation, error) {
	var conversation Conversation
	err := DB.Where("eid =? AND conversation_id =? AND user_id =?", eid, conversation_id, user_id).First(&conversation).Error
	if err != nil {
		return nil, err
	}
	return &conversation, nil
}
