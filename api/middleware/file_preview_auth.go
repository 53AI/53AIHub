package middleware

import (
	"net/http"
	"strings"

	"github.com/53AI/53AIHub/common/utils/jwt"
	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
)

const previewTokenFileIDKey = "preview_token_file_id"

// PreviewTokenFileID 返回文件预览令牌绑定的文件 ID。
// 请求由普通登录态发起时返回 (0, false)，此时不限制具体文件。
func PreviewTokenFileID(c *gin.Context) (int64, bool) {
	if c == nil {
		return 0, false
	}
	value, ok := c.Get(previewTokenFileIDKey)
	if !ok {
		return 0, false
	}
	fileID, ok := value.(int64)
	if !ok || fileID <= 0 {
		return 0, false
	}
	return fileID, true
}

// FilePreviewAuth 文件预览 / 版本内容接口鉴权。
//
// 浏览器把预览地址交给 <iframe> / <audio> / kkfileview（服务端回抓）时无法附加请求头，
// 因此除登录态外，还接受 ?token= 的文件预览令牌：
//   - 令牌由 POST /api/files/:file_id/preview-token 签发，绑定 file_id + eid + user_id；
//   - 令牌仍需通过处理器里的文件 ACL 校验（权限被回收后令牌随即失效）；
//   - 不接受任何匿名访问。
func FilePreviewAuth() gin.HandlerFunc {
	userAuth := UserTokenAuth(model.RoleGuestUser)
	return func(c *gin.Context) {
		token := tokenFromAuthorization(c.GetHeader("Authorization"))
		if token == "" {
			token = strings.TrimSpace(c.Query("access_token"))
		}
		if token != "" {
			userAuth(c)
			return
		}

		previewToken := strings.TrimSpace(c.Query("token"))
		if previewToken == "" {
			c.JSON(http.StatusUnauthorized, model.UnauthorizedError.ToResponse(nil))
			c.Abort()
			return
		}

		claims, err := jwt.ParsePreviewToken(previewToken)
		if err != nil {
			if strings.Contains(err.Error(), "token is expired") {
				c.JSON(http.StatusUnauthorized, model.TokenExpiredError.ToResponse(nil))
			} else {
				c.JSON(http.StatusUnauthorized, model.UnauthorizedError.ToResponse(nil))
			}
			c.Abort()
			return
		}

		user, err := model.GetUserByID(claims.UserID, c.Request.Context())
		if err != nil || user == nil || user.UserID != claims.UserID || user.Eid != claims.Eid {
			c.JSON(http.StatusUnauthorized, model.UnauthorizedError.ToResponse(nil))
			c.Abort()
			return
		}
		if user.Status == model.UserStatusDisabled {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
			c.Abort()
			return
		}

		setUserSession(c, user, claims.Eid)
		c.Set(previewTokenFileIDKey, claims.FileID)
		c.Next()
	}
}
