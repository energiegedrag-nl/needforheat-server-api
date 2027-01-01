package authorization

import (
	"crypto"
	"errors"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

var (
	ErrInvalidSigningMethod = errors.New("invalid signing method")
	ErrInvalidToken         = errors.New("invalid token")
	// ErrLegacyToken: signed with ES256 (ECDSA P-256), and not, or no longer, accepted.
	ErrLegacyToken = errors.New("token has an old signature that is not accepted any more")
	// ErrLegacyTokenCheck: the list of known old tokens could not be read. Says nothing about the token.
	ErrLegacyTokenCheck = errors.New("could not check a token with an old signature")
)

// Kind of authorization.
type AuthKind string

const (
	AdminToken             AuthKind = "adminToken"
	AccountToken           AuthKind = "accountToken"
	DeviceToken            AuthKind = "deviceToken"
	AccountActivationToken AuthKind = "accountActivationToken"
	InvalidToken           AuthKind = "invalidToken"
)

// An Authorization is used to check for permissions.
type Authorization struct {
	Kind   AuthKind
	ID     uint
	Claims *Claims
}

// Claims contained in the JWT.
type Claims struct {
	jwt.RegisteredClaims
	Kind AuthKind `json:"kind"`
}

// Keys to make and check tokens with.
type Keys struct {
	// Token signs and checks all new tokens (HS256). Only this server makes and checks tokens, so no public key is
	// needed: HMAC with a random key does not depend on elliptic curves.
	Token []byte
	// Legacy checks tokens from before HS256 (ES256, ECDSA P-256). Such a signature alone proves too little (see
	// Legacy tokens in docs/token-signatures.md); nil: none are accepted.
	Legacy crypto.PublicKey
}

// ParsedToken is a token with a valid signature.
type ParsedToken struct {
	Authorization
	// Legacy: signed with ES256; the caller has to decide whether to accept it.
	Legacy bool
}

// Returns if the Authorization is of the specified kind.
func (a *Authorization) IsKind(kind AuthKind) bool {
	return a.Kind == kind
}

// Create a new token of a specified kind, for specified ID.
func NewToken(kind AuthKind, id uint, expiry time.Time, key []byte) (string, error) {
	if expiry.IsZero() {
		expiry = time.Now().UTC().Add(time.Hour * 24 * 365)
	}

	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "NeedForHeatAPIv3",
			Subject:   strconv.FormatUint(uint64(id), 10),
			ExpiresAt: jwt.NewNumericDate(expiry),
			NotBefore: jwt.NewNumericDate(time.Now().UTC()),
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
		},
		Kind: kind,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	return token.SignedString(key)
}

// Create a new token from an Authorization.
func NewTokenFromAuthorization(auth Authorization, expiry time.Time, key []byte) (string, error) {
	return NewToken(auth.Kind, auth.ID, expiry, key)
}

// ParseToken checks the signature and the times of a token. The method in the token's header only chooses between two
// fixed pairs of method and key, so a token cannot have one key used with another method.
func ParseToken(tokenString string, keys Keys) (*ParsedToken, error) {
	legacy := false
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(t *jwt.Token) (interface{}, error) {
		switch t.Method {
		case jwt.SigningMethodHS256:
			if len(keys.Token) == 0 {
				return nil, ErrInvalidSigningMethod
			}
			return keys.Token, nil
		case jwt.SigningMethodES256:
			if keys.Legacy == nil {
				return nil, ErrLegacyToken
			}
			legacy = true
			return keys.Legacy, nil
		}
		return nil, ErrInvalidSigningMethod
	})
	if err != nil {
		return nil, err
	}

	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, ErrInvalidToken
	}

	id, err := strconv.ParseUint(claims.RegisteredClaims.Subject, 10, strconv.IntSize)
	if err != nil {
		return nil, err
	}

	return &ParsedToken{Authorization: Authorization{Kind: claims.Kind, ID: uint(id), Claims: claims}, Legacy: legacy}, nil
}
