package pgstore

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ShanWuYinShe/persona_ar/server/internal/billing"
)

// 与 billing 包 token.go 相同的 JWT 风格 HMAC token 格式（header.payload.hmac）。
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

// IssueToken 为账号签发 JWT 风格 token（与文件 Store 的 token 可互换，前提是 secret 相同）。
func (s *Store) IssueToken(acc *billing.Account) string {
	now := s.now()
	ver := acc.TokenVersion
	if ver <= 0 {
		ver = 1
	}
	payload := tokenPayload{Sub: acc.ID, Username: acc.Username, Iat: now.Unix(), Exp: now.Add(billing.TokenTTL).Unix(), Ver: ver}
	payloadJSON, _ := json.Marshal(payload)
	unsigned := jwtHeaderB64 + "." + base64.RawURLEncoding.EncodeToString(payloadJSON)
	return unsigned + "." + s.sign(unsigned)
}

// VerifyToken 校验签名、过期时间与 token_version，并返回账号副本。
func (s *Store) VerifyToken(token string) (*billing.Account, error) {
	token = strings.TrimSpace(token)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, billing.ErrInvalidToken
	}
	unsigned := parts[0] + "." + parts[1]
	expected := s.sign(unsigned)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(parts[2])) != 1 {
		return nil, billing.ErrInvalidToken
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, billing.ErrInvalidToken
	}
	var payload tokenPayload
	if err := json.Unmarshal(payloadBytes, &payload); err != nil || payload.Sub == "" {
		return nil, billing.ErrInvalidToken
	}
	if s.now().Unix() >= payload.Exp {
		return nil, billing.ErrTokenExpired
	}
	ctx, cancel := s.queryContext()
	defer cancel()
	acc, err := getAccountByID(ctx, s.pool, payload.Sub, false)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Printf("[pgstore] VerifyToken: %v", err)
		}
		return nil, billing.ErrInvalidToken
	}
	wantVer := acc.TokenVersion
	if wantVer <= 0 {
		wantVer = 1
	}
	if payload.Ver != wantVer {
		return nil, billing.ErrTokenRevoked
	}
	return acc, nil
}
