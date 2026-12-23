package emailaccount

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
)

// 邮箱授权码独立密钥，与 TWO_CEO_OAUTH_STORAGE_KEY 隔离；必须为 32 字节随机 hex。
func authCodeCipher() (cipher.AEAD, error) {
	key, err := hex.DecodeString(strings.TrimSpace(os.Getenv("EMAIL_ACCOUNT_STORAGE_KEY")))
	if err != nil || len(key) != 32 {
		return nil, errors.New("EMAIL_ACCOUNT_STORAGE_KEY must be 32 random bytes (64 hex characters)")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func SealAuthCode(plain string) (string, error) {
	aead, err := authCodeCipher()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(plain), nil)), nil
}

func OpenAuthCode(encoded string) (string, error) {
	aead, err := authCodeCipher()
	if err != nil {
		return "", err
	}
	raw, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(raw) < aead.NonceSize() {
		return "", errors.New("invalid encrypted auth code")
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
