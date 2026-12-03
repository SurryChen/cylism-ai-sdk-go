package approval

import (
	"crypto/ed25519"
	"encoding/json"
	"testing"
	"time"
)

func TestApprovalBindsRequestAndLimitsLifetime(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0)
	request := Request{Name: "application_restart", Version: 1, Arguments: json.RawMessage(`{"application_id":19}`)}
	body, _ := json.Marshal(request)
	claims := Claims{
		Issuer: "https://ai.example.test", Audience: "manager", Tool: request.Name, Version: request.Version,
		OperationID: "operation-1", RunID: "run-1", Approver: "account-subject",
		BodySHA256: Digest(body), PreviewBinding: Digest([]byte("target")),
		IssuedAt: now.Unix(), ExpiresAt: now.Add(MaxLifetime).Unix(),
	}
	token, err := Sign(private, claims)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Verify(token, public, claims.Issuer, claims.Audience, request, body, now); err != nil || got != claims {
		t.Fatalf("verify = %+v, %v", got, err)
	}
	wrongKey, _, _ := ed25519.GenerateKey(nil)
	changedBytes := append(append([]byte{}, body...), ' ')
	changedVersion := request
	changedVersion.Version++
	for _, tc := range []struct {
		name, token, issuer, audience string
		key                           ed25519.PublicKey
		request                       Request
		body                          []byte
		clock                         time.Time
	}{
		{"unsigned", "", claims.Issuer, claims.Audience, public, request, body, now},
		{"wrong key", token, claims.Issuer, claims.Audience, wrongKey, request, body, now},
		{"wrong issuer", token, "https://other.example.test", claims.Audience, public, request, body, now},
		{"wrong audience", token, claims.Issuer, "other", public, request, body, now},
		{"different bytes", token, claims.Issuer, claims.Audience, public, request, changedBytes, now},
		{"wrong version", token, claims.Issuer, claims.Audience, public, changedVersion, body, now},
		{"expired", token, claims.Issuer, claims.Audience, public, request, body, now.Add(MaxLifetime)},
		{"future", token, claims.Issuer, claims.Audience, public, request, body, now.Add(-ClockSkew - time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Verify(tc.token, tc.key, tc.issuer, tc.audience, tc.request, tc.body, tc.clock); err == nil {
				t.Fatal("invalid approval accepted")
			}
		})
	}
}
