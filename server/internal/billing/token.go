package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// TokenTTL 登录 token 有效期：30 天。
const TokenTTL = 30 * 24 * time.Hour

var usernamePattern = regexp.MustCompile("^[A-Za-z0-9_]{3,32}$")

// ValidateUsername 校验用户名：3-32 位字母、数字或下划线。
func ValidateUsername(username string) error {
	if !usernamePattern.MatchString(username) {
		return ErrInvalidUsername
	}
	return nil
}

// ValidatePassword 校验密码字符数 8-64。
func ValidatePassword(password string) error {
	n := utf8.RuneCountInString(password)
	if n < 8 || n > 64 {
		return ErrInvalidPassword
	}
	return nil
}

type tokenPayload struct {
	Sub      string `json:"sub"`
	Username string `json:"username"`
	Iat      int64  `json:"iat"`
	Exp      int64  `json:"exp"`
	Ver      int    `json:"ver"`
}

var jwtHeaderB64 = base64.RawURLEncoding.EncodeToString([]byte("{\"alg\":\"HS256\",\"typ\":\"JWT\"}"))

func (s *Store) sign(data string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// IssueToken 为账号签发 JWT 风格 token（header.payload.hmac-sha256）。
func (s *Store) IssueToken(acc *Account) string {
	now := s.now()
	ver := acc.TokenVersion
	if ver <= 0 {
		ver = 1
	}
	payload := tokenPayload{Sub: acc.ID, Username: acc.Username, Iat: now.Unix(), Exp: now.Add(TokenTTL).Unix(), Ver: ver}
	payloadJSON, _ := json.Marshal(payload)
	unsigned := jwtHeaderB64 + "." + base64.RawURLEncoding.EncodeToString(payloadJSON)
	return unsigned + "." + s.sign(unsigned)
}

// VerifyToken 校验签名与过期时间，并返回账号副本；签名不对回 ErrInvalidToken，过期回 ErrTokenExpired。
func (s *Store) VerifyToken(token string) (*Account, error) {
	token = strings.TrimSpace(token)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrInvalidToken
	}
	unsigned := parts[0] + "." + parts[1]
	expected := s.sign(unsigned)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(parts[2])) != 1 {
		return nil, ErrInvalidToken
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var payload tokenPayload
	if err := json.Unmarshal(payloadBytes, &payload); err != nil || payload.Sub == "" {
		return nil, ErrInvalidToken
	}
	if s.now().Unix() >= payload.Exp {
		return nil, ErrTokenExpired
	}
	acc, ok := s.AccountByID(payload.Sub)
	if !ok {
		return nil, ErrInvalidToken
	}
	wantVer := acc.TokenVersion
	if wantVer <= 0 {
		wantVer = 1
	}
	if payload.Ver != wantVer {
		return nil, ErrTokenRevoked
	}
	return acc, nil
}

type accountCtxKey struct{}

// WithAccountID 把计费账号 ID 放进 context，供引擎在预授权/结算时溯源（只认 token 所属账号）。
func WithAccountID(ctx context.Context, accountID string) context.Context {
	return context.WithValue(ctx, accountCtxKey{}, accountID)
}

// AccountIDFromContext 取计费账号；无账号（引擎直调测试路径）返回空串，计费跳过。
func AccountIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(accountCtxKey{}).(string)
	return v
}

// IsTokenError 判断错误是否为凭证类错误（签名/过期/结构损坏）。
func IsTokenError(err error) bool {
	return errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrTokenExpired) || errors.Is(err, ErrTokenRevoked)
}
