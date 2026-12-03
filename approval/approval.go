// Package approval defines the transport for approved registered tool calls.
// The caller owns approval decisions and the recipient owns business authorization.
package approval

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	Header         = "X-Cylism-Approval"
	PreviewHeader  = "X-Cylism-Tool-Preview"
	MaxLifetime    = 2 * time.Minute
	ClockSkew      = 10 * time.Second
	SigningContext = "cylism-tool-approval-v1."
)

var ErrInvalid = errors.New("invalid tool approval")

type Request struct {
	Name      string          `json:"name"`
	Version   int             `json:"version"`
	Arguments json.RawMessage `json:"arguments"`
}

type Preview struct {
	Title   string   `json:"title"`
	Details []Detail `json:"details"`
	Binding string   `json:"binding"`
}

type Detail struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

func (p Preview) Valid() bool {
	if len(strings.TrimSpace(p.Title)) == 0 || len(p.Title) > 256 || !validDigest(p.Binding) || len(p.Details) == 0 || len(p.Details) > 16 {
		return false
	}
	for _, detail := range p.Details {
		if len(strings.TrimSpace(detail.Label)) == 0 || len(detail.Label) > 128 || len(detail.Value) > 1024 {
			return false
		}
	}
	return true
}

type Claims struct {
	Issuer         string `json:"iss"`
	Audience       string `json:"aud"`
	Tool           string `json:"tool"`
	Version        int    `json:"version"`
	OperationID    string `json:"op"`
	RunID          string `json:"run"`
	Approver       string `json:"approver"`
	BodySHA256     string `json:"body_sha256"`
	PreviewBinding string `json:"preview"`
	IssuedAt       int64  `json:"iat"`
	ExpiresAt      int64  `json:"exp"`
}

func Digest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func validDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}

func ParsePublicKey(value string) (ed25519.PublicKey, error) {
	key, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(key) != value {
		return nil, ErrInvalid
	}
	return ed25519.PublicKey(key), nil
}

func (c Claims) valid() bool {
	return c.Issuer != "" && len(c.Issuer) <= 2048 && c.Audience != "" && len(c.Audience) <= 24 &&
		c.Tool != "" && len(c.Tool) <= 128 && c.Version > 0 &&
		c.OperationID != "" && len(c.OperationID) <= 64 && c.RunID != "" && len(c.RunID) <= 128 &&
		c.Approver != "" && len(c.Approver) <= 255 && validDigest(c.BodySHA256) && validDigest(c.PreviewBinding) &&
		c.IssuedAt > 0 && c.ExpiresAt > c.IssuedAt && c.ExpiresAt-c.IssuedAt <= int64(MaxLifetime/time.Second)
}

// Sign serializes only the supplied claims. The AI server must establish that
// an authorized human approved them before calling this function.
func Sign(key ed25519.PrivateKey, claims Claims) (string, error) {
	if len(key) != ed25519.PrivateKeySize || !claims.valid() {
		return "", ErrInvalid
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	signature := ed25519.Sign(key, []byte(SigningContext+payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// Verify checks the signature, lifetime and binding to the exact request bytes.
// Recipients must separately authorize the target and consume the operation ID.
func Verify(token string, key ed25519.PublicKey, issuer, audience string, request Request, body []byte, now time.Time) (Claims, error) {
	if len(key) != ed25519.PublicKeySize || len(token) > 8192 {
		return Claims{}, ErrInvalid
	}
	payload, signatureText, ok := strings.Cut(token, ".")
	signature, err := base64.RawURLEncoding.Strict().DecodeString(signatureText)
	if !ok || err != nil || !ed25519.Verify(key, []byte(SigningContext+payload), signature) {
		return Claims{}, ErrInvalid
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(payload)
	var claims Claims
	if err != nil || json.Unmarshal(raw, &claims) != nil || !claims.valid() ||
		claims.Issuer != issuer || claims.Audience != audience ||
		claims.Tool != request.Name || claims.Version != request.Version ||
		claims.BodySHA256 != Digest(body) || now.Unix() >= claims.ExpiresAt ||
		claims.IssuedAt > now.Add(ClockSkew).Unix() {
		return Claims{}, ErrInvalid
	}
	return claims, nil
}
