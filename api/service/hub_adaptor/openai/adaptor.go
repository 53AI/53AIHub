package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/53AI/53AIHub/common/ctxkey"
	"github.com/53AI/53AIHub/common/thinkingpolicy"
	"io"
	"net/http"
	"strings"

	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/config"
	Hub_model "github.com/53AI/53AIHub/model"
	db_model "github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/hub_adaptor/custom"
	"github.com/53AI/53AIHub/service/hub_adaptor/volcengine"
	"github.com/gin-gonic/gin"
	"github.com/songquanpeng/one-api/common/logger"
	"github.com/songquanpeng/one-api/relay/adaptor/doubao"
	"github.com/songquanpeng/one-api/relay/adaptor/minimax"
	"github.com/songquanpeng/one-api/relay/adaptor/novita"
	"github.com/songquanpeng/one-api/relay/channeltype"
	"github.com/songquanpeng/one-api/relay/meta"
	"github.com/songquanpeng/one-api/relay/model"
	"github.com/songquanpeng/one-api/relay/relaymode"
)

type Adaptor struct {
	ChannelType   int
	CustomConfig  *custom.CustomConfig
	ChannelConfig string // 添加渠道配置字段，存储原始JSON字符串
}

func (a *Adaptor) Init(meta *meta.Meta) {
	a.ChannelType = meta.ChannelType
	// 从meta中获取渠道配置（如果有的话）
	// 实际配置会在RelayTextHelper中直接注入
}

func (a *Adaptor) GetRequestURL(meta *meta.Meta) (string, error) {
	switch meta.ChannelType {
	case channeltype.Azure:
		if meta.Mode == relaymode.ImagesGenerations {
			// https://learn.microsoft.com/en-us/azure/ai-services/openai/dall-e-quickstart?tabs=dalle3%2Ccommand-line&pivots=rest-api
			// https://{resource_name}.openai.azure.com/openai/deployments/dall-e-3/images/generations?api-version=2024-03-01-preview
			baseUrl := meta.BaseURL
			baseUrl = strings.TrimSuffix(baseUrl, "/")
			fullRequestURL := fmt.Sprintf("%s/openai/deployments/%s/images/generations?api-version=%s", baseUrl, meta.ActualModelName, meta.Config.APIVersion)
			return fullRequestURL, nil
		}

		// https://learn.microsoft.com/en-us/azure/cognitive-services/openai/chatgpt-quickstart?pivots=rest-api&tabs=command-line#rest-api
		requestURL := strings.Split(meta.RequestURLPath, "?")[0]
		requestURL = fmt.Sprintf("%s?api-version=%s", requestURL, meta.Config.APIVersion)
		task := strings.TrimPrefix(requestURL, "/v1/")
		model_ := meta.ActualModelName
		//https://github.com/songquanpeng/one-api/issues/1191
		// {your endpoint}/openai/deployments/{your azure_model}/chat/completions?api-version={api_version}
		requestURL = fmt.Sprintf("/openai/deployments/%s/%s", model_, task)
		return GetFullRequestURL(meta.BaseURL, requestURL, meta.ChannelType), nil
	case channeltype.Minimax:
		return minimax.GetRequestURL(meta)
	case channeltype.Doubao:
		return doubao.GetRequestURL(meta)
	case channeltype.Novita:
		return novita.GetRequestURL(meta)
	case Hub_model.ChannelApiVolcengine, Hub_model.ChannelApiVolcengineModel:
		return volcengine.GetRequestURL(meta)
	case Hub_model.ChannelApiTypeMaxKB:
		meta.RequestURLPath = strings.TrimPrefix(meta.RequestURLPath, "/v1")
		return GetFullRequestURL(meta.BaseURL, meta.RequestURLPath, meta.ChannelType), nil
	default:
		return GetFullRequestURL(meta.BaseURL, meta.RequestURLPath, meta.ChannelType), nil
	}
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Request, meta *meta.Meta) error {
	custom.SetupCommonRequestHeader(c, req, meta)
	if meta.ChannelType == channeltype.Azure {
		req.Header.Set("api-key", meta.APIKey)
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+meta.APIKey)
	if meta.ChannelType == channeltype.OpenRouter {
		req.Header.Set("HTTP-Referer", "https://53ai.com")
		req.Header.Set("X-Title", "53AIHub")
	}
	return nil
}

func (a *Adaptor) ConvertRequest(c *gin.Context, relayMode int, request *model.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	if request.Stream {
		// always return usage in stream mode
		if request.StreamOptions == nil {
			request.StreamOptions = &model.StreamOptions{}
		}
		request.StreamOptions.IncludeUsage = true
	}

	// 提取函数调用和视觉识别等配置（兼容新旧格式）
	if a.ChannelConfig != "" {
		// 先尝试解析为新格式（数组），按 model 查找配置
		type perModelCfg struct {
			ModelID      string `json:"model_id"`
			DeepThinking *bool  `json:"deep_thinking,omitempty"`
			Vision       *bool  `json:"vision,omitempty"`
			FunctionCall *bool  `json:"function_calling,omitempty"`
		}
		var models []perModelCfg
		if err := json.Unmarshal([]byte(a.ChannelConfig), &models); err == nil && len(models) > 0 {
			for _, mc := range models {
				if mc.ModelID == request.Model {
					if mc.Vision != nil && !*mc.Vision {
						request.Messages = removeImageContent(request.Messages)
					}
					if mc.FunctionCall != nil && !*mc.FunctionCall {
						request.Functions = nil
						request.ToolChoice = nil
					}
					break
				}
			}
		} else {
			// 回退：解析为旧格式（对象）
			var config map[string]interface{}
			if err := json.Unmarshal([]byte(a.ChannelConfig), &config); err == nil {
				if functionCalling, ok := config["function_calling"]; ok {
					if enabled, ok := functionCalling.(bool); ok && !enabled {
						request.Functions = nil
						request.ToolChoice = nil
					}
				}
				if vision, ok := config["vision"]; ok {
					if enabled, ok := vision.(bool); ok && !enabled {
						request.Messages = removeImageContent(request.Messages)
					}
				}
			}
		}
	}

	eid := int64(0)
	if c != nil {
		eid = config.GetEID(c)
	}
	a.HandlerUploadFileMessages(request, eid)
	ApplyTokenLimitForModel(request)

	disableThinking := a.CustomConfig != nil && a.CustomConfig.DisableThinking != nil && *a.CustomConfig.DisableThinking
	if disableThinking {
		jsonBytes, err := json.Marshal(request)
		if err != nil {
			return request, nil
		}
		ctx := context.Background()
		channelID := 0
		if c != nil && c.Request != nil {
			ctx = c.Request.Context()
			channelID = int(c.GetInt64(ctxkey.ChannelId))
		}
		modifiedJSON, applied, err := thinkingpolicy.ApplyDisableThinking(ctx, a.ChannelConfig, jsonBytes, request.Model, request.Model, a.CustomConfig.DisableThinking, channelID)
		if err != nil {
			return request, nil
		}
		if applied {
			var resultMap map[string]interface{}
			if err := json.Unmarshal(modifiedJSON, &resultMap); err != nil {
				return request, nil
			}
			return resultMap, nil
		}
	}

	enableThinking := a.CustomConfig != nil && a.CustomConfig.EnableThinking != nil && *a.CustomConfig.EnableThinking
	if enableThinking {
		jsonBytes, err := json.Marshal(request)
		if err != nil {
			return request, nil
		}
		ctx := context.Background()
		channelID := 0
		if c != nil && c.Request != nil {
			ctx = c.Request.Context()
			channelID = int(c.GetInt64(ctxkey.ChannelId))
		}
		modifiedJSON, applied, err := thinkingpolicy.ApplyEnableThinking(ctx, a.ChannelConfig, jsonBytes, request.Model, request.Model, a.CustomConfig.EnableThinking, channelID)
		if err != nil {
			return request, nil
		}
		if applied {
			var resultMap map[string]interface{}
			if err := json.Unmarshal(modifiedJSON, &resultMap); err != nil {
				return request, nil
			}
			return resultMap, nil
		}
	}

	return request, nil
}

// removeImageContent 移除消息中的图像内容
func removeImageContent(messages []model.Message) []model.Message {
	for i, message := range messages {
		if _, ok := message.Content.(string); ok {
			continue // 纯文本内容无需处理
		}

		if contentItems, ok := message.Content.([]interface{}); ok {
			var filteredContent []interface{}
			for _, item := range contentItems {
				if itemMap, ok := item.(map[string]interface{}); ok {
					if itemType, exists := itemMap["type"]; exists && itemType == "image_url" {
						continue // 跳过图像类型内容
					}
				}
				filteredContent = append(filteredContent, item)
			}
			messages[i].Content = filteredContent
		}
	}
	return messages
}

func (a *Adaptor) ConvertImageRequest(request *model.ImageRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	return request, nil
}

func (a *Adaptor) DoRequest(c *gin.Context, meta *meta.Meta, requestBody io.Reader) (*http.Response, error) {
	return custom.DoRequestHelper(a, c, meta, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, meta *meta.Meta) (usage *model.Usage, err *model.ErrorWithStatusCode) {
	if meta.IsStream {
		var responseText string
		err, responseText, usage = StreamHandler(c, resp, meta.Mode)
		if usage == nil || usage.TotalTokens == 0 {
			usage = ResponseText2Usage(responseText, meta.ActualModelName, meta.PromptTokens)
		}
		if usage.TotalTokens != 0 && usage.PromptTokens == 0 { // some channels don't return prompt tokens & completion tokens
			usage.PromptTokens = meta.PromptTokens
			usage.CompletionTokens = usage.TotalTokens - meta.PromptTokens
		}
	} else {
		switch meta.Mode {
		case relaymode.ImagesGenerations:
			err, _ = ImageHandler(c, resp)
		default:
			err, usage = Handler(c, resp, meta.PromptTokens, meta.ActualModelName)
		}
	}
	return
}

func (a *Adaptor) GetModelList() []string {
	_, modelList := GetCompatibleChannelMeta(a.ChannelType)
	return modelList
}

func (a *Adaptor) GetChannelName() string {
	channelName, _ := GetCompatibleChannelMeta(a.ChannelType)
	return channelName
}

func (a *Adaptor) HandlerUploadFileMessages(request *model.GeneralOpenAIRequest, eid int64) {
	if request.Messages == nil || len(request.Messages) == 0 {
		return
	}

	var newMessages []model.Message
	var contentObjs []db_model.ObjectStringContent

	for _, message := range request.Messages {
		if message.Role == "assistant" {
			newMessages = append(newMessages, message)
			continue
		}

		if _, ok := message.Content.(string); !ok {
			newMessages = append(newMessages, message)
			continue
		}

		queryStr := message.Content.(string)
		if err := json.Unmarshal([]byte(queryStr), &contentObjs); err != nil {
			// Unmarshal failed, treat as normal text content
			newMessages = append(newMessages, message)
			continue
		}

		var contexts []any
		for _, contentObj := range contentObjs {
			if contentObj.Type == "text" {
				contexts = append(contexts, TextContent{
					Type: "text",
					Text: contentObj.Content,
				})
				continue
			} else if contentObj.Type == "image" {
				uoloadFile := contentObj.GetUploadFile(eid)
				if uoloadFile == nil {
					logger.SysError("file not found")
					continue
				}

				if a.ChannelType == channeltype.FastGPT {
					fileType := GetFileFastGptTypeString(uoloadFile.Extension)
					if fileType == "" {
						logger.SysErrorf("yuanqi: file type not supported, %+v", contentObj)
						continue
					}
					if fileType == "file" {
						// fastgpt 支持文件,图片就和之前一样
						contexts = append(contexts, FastGptFileContent{
							Type: "file_url",
							Name: uoloadFile.FileName,
							Url:  uoloadFile.GetPreviewFullUrl(),
						})
						continue
					}
				} else if !isImageUploadFileForAdaptor(uoloadFile) {
					// 非图片文档已由 relay 层解析为文本上下文，防止误把 PDF/DOCX 转 base64 塞进 image_url
					continue
				}

				fileContent, err := storage.StorageInstance.Load(uoloadFile.Key)
				if err != nil {
					logger.SysError("file content not found")
					continue
				}
				base64Str := base64.StdEncoding.EncodeToString(fileContent)
				mimeType := uoloadFile.MimeType
				dataUrl := "data:" + mimeType + ";base64," + base64Str
				contexts = append(contexts, ImageContent{
					Type: "image_url",
					ImageURL: &model.ImageURL{
						Url: dataUrl,
					},
				})
				continue
			}
		}
		if len(contexts) == 0 {
			contexts = append(contexts, TextContent{Type: "text", Text: ""})
		}
		message.Content = contexts
		newMessages = append(newMessages, message)
	}

	request.Messages = newMessages
	// jsonBytes, err := json.Marshal(request)
	// if err != nil {
	// 	logger.SysError("marshal request failed")
	// 	return
	// }
	// logger.SysLogf("request: %s", string(jsonBytes))

	// return
}

func GetFileFastGptTypeString(extension string) string {
	// 兼容 openAI 目前是支持文件和图片
	var fileType string
	switch strings.ToLower(extension) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
		fileType = "image"
	// case ".mp4", ".mov", ".avi", ".wmv", ".flv":
	// 	fileType = "video"
	// case ".mp3", ".wav", ".aac", ".flac":
	// 	fileType = "audio"
	// case ".pdf", ".txt", ".csv", ".json", ".xml", ".doc", ".docx":
	// 	fileType = "file"
	// case ".txt", ".csv", ".json", ".xml":
	// 	fileType = "text"
	// case ".doc", ".docx":
	// 	fileType = "doc"
	// case ".xls", ".xlsx":
	// 	fileType = "xls"
	// case ".ppt", ".pptx":
	// 	fileType = "ppt"
	default:
		fileType = "file"
	}

	return fileType
}

// isImageUploadFileForAdaptor 判断上传文件是否为真实图片（按 MIME 与扩展名），避免非图片文档误走 image_url。
func isImageUploadFileForAdaptor(uf *db_model.UploadFile) bool {
	if uf == nil {
		return false
	}
	mime := strings.ToLower(strings.TrimSpace(uf.MimeType))
	if strings.HasPrefix(mime, "image/") {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(uf.Extension)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg", ".ico", ".heic", ".heif", ".tif", ".tiff":
		return true
	}
	return false
}
