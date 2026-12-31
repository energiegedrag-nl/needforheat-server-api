package services

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/golang-jwt/jwt/v4"
)

// fakeLegacyTokens is the table of known old tokens in memory; err: the database is down.
type fakeLegacyTokens struct {
	hashes map[string]bool
	err    error
}

func (f *fakeLegacyTokens) Known(hash string) (bool, error) { return f.hashes[hash], f.err }

func (f *fakeLegacyTokens) Record(hash string, _ authorization.AuthKind, _ uint) error {
	if f.err == nil {
		f.hashes[hash] = true
	}
	return f.err
}

// server is a service as after a restart: same keys and table, nothing remembered.
func server(t *testing.T, key *ecdsa.PrivateKey, mode LegacyMode, tokens LegacyTokens) *AuthorizationService {
	t.Helper()
	s, err := NewAuthorizationService(key, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	s.UseLegacyTokens(mode, tokens)
	return s
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// sign makes a token as older servers did (ES256), or with another method.
func sign(t *testing.T, method jwt.SigningMethod, key any, id string) string {
	t.Helper()
	token, err := jwt.NewWithClaims(method, authorization.Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: id, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
		Kind:             authorization.DeviceToken,
	}).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestNewTokensAreHS256(t *testing.T) {
	s := server(t, newKey(t), LegacyOff, nil)
	token, err := s.CreateToken(authorization.AccountToken, 7, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	parsed, _, err := jwt.NewParser().ParseUnverified(token, &authorization.Claims{})
	if err != nil || parsed.Method.Alg() != "HS256" {
		t.Fatalf("method %v, %v", parsed.Method, err)
	}
	auth, err := s.ParseTokenToAuthorization(token)
	if err != nil || auth.ID != 7 || !auth.IsKind(authorization.AccountToken) {
		t.Fatalf("%+v, %v", auth, err)
	}
	if _, err = s.ParseTokenToAuthorization(token[:len(token)-4] + "AAAA"); err == nil {
		t.Error("accepted a changed signature")
	}
}

func TestLegacyTokens(t *testing.T) {
	key := newKey(t)
	table := &fakeLegacyTokens{hashes: map[string]bool{}}
	used, unused := sign(t, jwt.SigningMethodES256, key, "1"), sign(t, jwt.SigningMethodES256, key, "2")

	if _, err := server(t, key, LegacyLearn, table).ParseTokenToAuthorization(used); err != nil {
		t.Fatal("learning refuses an old token:", err)
	}
	if len(table.hashes) != 1 {
		t.Fatalf("%d tokens recorded", len(table.hashes))
	}
	// Another key: not from this server, so not recorded either.
	if _, err := server(t, key, LegacyLearn, table).ParseTokenToAuthorization(sign(t, jwt.SigningMethodES256, newKey(t), "1")); err == nil || len(table.hashes) != 1 {
		t.Error("learned a token with a signature of another key")
	}

	known := server(t, key, LegacyKnown, table)
	for range 2 {
		if auth, err := known.ParseTokenToAuthorization(used); err != nil || auth.ID != 1 {
			t.Error("a recorded token is refused:", err)
		}
	}
	// As forged by someone who found the private key.
	if _, err := known.ParseTokenToAuthorization(unused); !errors.Is(err, authorization.ErrLegacyToken) {
		t.Error("accepted an old token that was never recorded:", err)
	}
	if _, err := server(t, key, LegacyOff, table).ParseTokenToAuthorization(used); !errors.Is(err, authorization.ErrLegacyToken) {
		t.Error("off accepts old tokens:", err)
	}
}

func TestLegacyTokensDatabaseDown(t *testing.T) {
	key := newKey(t)
	down := &fakeLegacyTokens{hashes: map[string]bool{}, err: errors.New("down")}
	token := sign(t, jwt.SigningMethodES256, key, "1")
	if _, err := server(t, key, LegacyLearn, down).ParseTokenToAuthorization(token); err != nil {
		t.Error("learning refuses a token because of the database:", err)
	}
	if _, err := server(t, key, LegacyKnown, down).ParseTokenToAuthorization(token); !errors.Is(err, authorization.ErrLegacyTokenCheck) {
		t.Error("not told apart from a bad token:", err)
	}
}

// (r, s) and (r, n-s) are both valid: the same token must stay one entry.
func TestLegacyTokenWithOtherFormOfSignature(t *testing.T) {
	key := newKey(t)
	table := &fakeLegacyTokens{hashes: map[string]bool{}}
	token := sign(t, jwt.SigningMethodES256, key, "1")
	dot := strings.LastIndex(token, ".")
	signature, err := base64.RawURLEncoding.DecodeString(token[dot+1:])
	if err != nil {
		t.Fatal(err)
	}
	n := elliptic.P256().Params().N
	new(big.Int).Sub(n, new(big.Int).SetBytes(signature[32:])).FillBytes(signature[32:])
	other := token[:dot+1] + base64.RawURLEncoding.EncodeToString(signature)

	learn := server(t, key, LegacyLearn, table)
	for _, form := range []string{token, other} {
		if _, err = learn.ParseTokenToAuthorization(form); err != nil {
			t.Fatal(err)
		}
	}
	if len(table.hashes) != 1 {
		t.Errorf("%d entries for one token", len(table.hashes))
	}
}

func TestOtherMethodsAreRefused(t *testing.T) {
	key := newKey(t)
	s := server(t, key, LegacyLearn, &fakeLegacyTokens{hashes: map[string]bool{}})
	public, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{
		"none":                     sign(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, "1"),
		"HS256 with the P-256 key": sign(t, jwt.SigningMethodHS256, public, "1"),
		"HS512":                    sign(t, jwt.SigningMethodHS512, []byte("0123456789abcdef0123456789abcdef"), "1"),
	} {
		if _, err := s.ParseTokenToAuthorization(token); err == nil {
			t.Error("accepted", name)
		}
	}
}

func TestKeyFiles(t *testing.T) {
	dir := t.TempDir()
	keyPath, tokenKeyPath := filepath.Join(dir, "key.pem"), filepath.Join(dir, "token.key")
	first, err := NewAuthorizationServiceFromFiles(keyPath, tokenKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	token, err := first.CreateToken(authorization.AdminToken, 1, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewAuthorizationServiceFromFiles(keyPath, tokenKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = second.ParseTokenToAuthorization(token); err != nil {
		t.Error("a restart makes tokens invalid:", err)
	}
	for _, content := range []string{"", "abcd", "no hex"} {
		if err = os.WriteFile(tokenKeyPath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err = NewAuthorizationServiceFromFiles(keyPath, tokenKeyPath); err == nil {
			t.Errorf("accepted the token key %q", content)
		}
	}
}
