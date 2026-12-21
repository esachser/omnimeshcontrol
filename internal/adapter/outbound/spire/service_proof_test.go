// SPDX-License-Identifier: GPL-3.0-or-later

package spire

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/spiffe/go-spiffe/v2/bundle/jwtbundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
)

const (
	paymentsID   = "spiffe://omnimesh.local/ns/prod/sa/payments"
	nodeAudience = "omnimesh:announce:spiffe://omnimesh.local/omnimesh/node/node-a"
)

func newJWTKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func signJWT(t *testing.T, key *ecdsa.PrivateKey, subject, audience string, expiry time.Time) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "key-1"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := jwt.Signed(signer).Claims(jwt.Claims{
		Subject:  subject,
		Audience: jwt.Audience{audience},
		Expiry:   jwt.NewNumericDate(expiry),
	}).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestServiceProofVerifier(t *testing.T) {
	key, otherKey := newJWTKey(t), newJWTKey(t)
	bundle := jwtbundle.New(spiffeid.RequireTrustDomainFromString("omnimesh.local"))
	if err := bundle.AddJWTAuthority("key-1", key.Public()); err != nil {
		t.Fatal(err)
	}
	verifier := NewServiceProofVerifier(bundle)
	soon, past := time.Now().Add(5*time.Minute), time.Now().Add(-10*time.Minute)

	tests := []struct {
		name    string
		token   string
		wantErr bool
	}{
		{"valid", signJWT(t, key, paymentsID, nodeAudience, soon), false},
		{"expired", signJWT(t, key, paymentsID, nodeAudience, past), true},
		{"signed by another key", signJWT(t, otherKey, paymentsID, nodeAudience, soon), true},
		{"for another node", signJWT(t, key, paymentsID, "omnimesh:announce:spiffe://omnimesh.local/omnimesh/node/node-b", soon), true},
		{"for another purpose", signJWT(t, key, paymentsID, "spiffe://omnimesh.local/omnimesh/node/node-a", soon), true},
		{"foreign trust domain", signJWT(t, key, "spiffe://evil.local/ns/prod/sa/payments", nodeAudience, soon), true},
		{"not a token", "abc", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, err := verifier.VerifyServiceProof(context.Background(), tt.token, nodeAudience)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want an error: %v", err, tt.wantErr)
			}
			if !tt.wantErr && id != paymentsID {
				t.Errorf("identity = %q, want %q", id, paymentsID)
			}
		})
	}
}
