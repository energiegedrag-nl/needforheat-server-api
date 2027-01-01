package services

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"
)

func TestHomeKey(t *testing.T) {
	service := func() *AuthorizationService {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		s, err := NewAuthorizationService(key, []byte("0123456789abcdef0123456789abcdef"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	homeKey := func(s *AuthorizationService, accountID uint) string {
		key, err := s.HomeKey(accountID)
		if err != nil || len(key) != 64 {
			t.Fatalf("home key %q: %v", key, err)
		}
		return key
	}
	s := service()
	if homeKey(s, 1) != homeKey(s, 1) {
		t.Error("the devices of one account get different keys")
	}
	if homeKey(s, 1) == homeKey(s, 11) || homeKey(s, 1) == homeKey(service(), 1) {
		t.Error("another account or server has the same key")
	}
}
