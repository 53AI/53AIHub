package model

const (
	DocumentTypeFile  = "file"
	DocumentTypeWiki  = "wiki"
	DocumentTypeMixed = "mixed"
	DocumentTypeNone  = "none"
	// DocumentTypeFree 是列表查询专用过滤值：只查无文档关联的自由探讨会话，
	// 不会写入 conversation.document_type（该列存的是实际文档类型）。
	DocumentTypeFree = "free"
)
