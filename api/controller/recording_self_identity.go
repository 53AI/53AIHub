package controller

import (
	"net/http"
	"strings"

	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	"github.com/gin-gonic/gin"
)

type SetRecordingSelfIdentityRequest struct {
	EntityID string `json:"entity_id"`
}

type RecordingSelfIdentityResponse struct {
	EntityID string `json:"entity_id"`
	Name     string `json:"name"`
}

// GetRecordingSelfIdentity godoc
// @Summary 获取当前账号已确认的本人记忆实体（未设置时 entity_id 为空）
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Success 200 {object} model.CommonResponse{data=RecordingSelfIdentityResponse}
// @Router /api/recordings/memories/self [get]
func GetRecordingSelfIdentity(c *gin.Context) {
	self, err := service.GetRecordingSelfPerson(c.Request.Context(), config.GetEID(c), config.GetUserId(c))
	if respondRecordingEntityMemoryError(c, err) {
		return
	}
	response := RecordingSelfIdentityResponse{Name: self.Name}
	if self.EntityID > 0 {
		response.EntityID, err = hashids.Encode(self.EntityID)
		if respondRecordingEntityMemoryError(c, err) {
			return
		}
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(response))
}

// SetRecordingSelfIdentity godoc
// @Summary 将当前用户私有人物记忆设为本人（传空 entity_id 取消关联）
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body SetRecordingSelfIdentityRequest true "本人身份关联"
// @Success 200 {object} model.CommonResponse{data=RecordingSelfIdentityResponse}
// @Router /api/recordings/memories/self [put]
func SetRecordingSelfIdentity(c *gin.Context) {
	var input SetRecordingSelfIdentityRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("本人身份参数不正确"))
		return
	}
	entityID := int64(0)
	if text := strings.TrimSpace(input.EntityID); text != "" {
		var err error
		entityID, err = hashids.TryParseID(text)
		if err != nil || entityID <= 0 {
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("人物ID无效"))
			return
		}
	}
	eid, userID := config.GetEID(c), config.GetUserId(c)
	if err := service.SetRecordingSelfPerson(c.Request.Context(), eid, userID, entityID); respondRecordingEntityMemoryError(c, err) {
		return
	}
	GetRecordingSelfIdentity(c)
}
