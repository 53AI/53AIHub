package jwt

import (
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// PreviewTokenType 文件预览令牌类型，与登录 token / 上传委派 token 区分
	PreviewTokenType = "file_preview"
	// PreviewTokenTTL 预览令牌有效期：覆盖 kkfileview 拉取与 PDF 分片加载
	PreviewTokenTTL = 30 * time.Minute
)

// PreviewTokenClaims 与单个文件绑定：file_id + 租户 + 用户，不可跨企业、不可跨文件复用
type PreviewTokenClaims struct {
	FileID    int64  `json:"fid"`
	UserID    int64  `json:"uid"`
	Eid       int64  `json:"eid"`
	TokenType string `json:"token_type"`
	jwt.RegisteredClaims
}

// GeneratePreviewToken 为一次文件预览签发临时令牌
func GeneratePreviewToken(fileID, userID, eid int64, ttl time.Duration) (string, time.Time, error) {
	if fileID <= 0 || userID <= 0 || eid <= 0 {
		return "", time.Time{}, errors.New("invalid preview token subject")
	}
	if ttl == 0 {
		ttl = PreviewTokenTTL
	}
	key, err := loadSecret()
	if err != nil {
		return "", time.Time{}, err
	}

	now := time.Now().UTC()
	expiresAt := now.Add(ttl)
	claims := PreviewTokenClaims{
		FileID:    fileID,
		UserID:    userID,
		Eid:       eid,
		TokenType: PreviewTokenType,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(key)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expiresAt, nil
}

// ParsePreviewToken 校验并解析预览令牌；签名、算法、类型、有效期任一不符即失败
func ParsePreviewToken(tokenString string) (*PreviewTokenClaims, error) {
	tokenString = strings.TrimSpace(tokenString)
	if tokenString == "" {
		return nil, jwt.ErrTokenMalformed
	}
	key, err := loadSecret()
	if err != nil {
		return nil, err
	}

	claims := &PreviewTokenClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if token == nil || token.Method == nil || token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, jwt.ErrTokenSignatureInvalid
		}
		return key, nil
	})
	if err != nil {
		return nil, err
	}
	if token == nil || !token.Valid {
		return nil, jwt.ErrTokenInvalidClaims
	}
	if claims.TokenType != PreviewTokenType ||
		claims.FileID <= 0 || claims.UserID <= 0 || claims.Eid <= 0 {
		return nil, errors.New("token has invalid claims")
	}
	return claims, nil
}
