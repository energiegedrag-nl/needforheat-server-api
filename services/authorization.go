package services

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/sirupsen/logrus"
)

var (
	ErrInvalidKeyAlgorithm = errors.New("invalid key algorithm")
	ErrTokenKeyTooShort    = errors.New("token key is too short")
)

// tokenKeySize is the size of a new key for the tokens: that of the hash of HS256.
const tokenKeySize = 32

// LegacyTokens keeps which tokens with an old signature (ES256) are known; see UseLegacyTokens.
type LegacyTokens interface {
	// Known tells whether the token with this hash was recorded before.
	Known(hash string) (bool, error)
	// Record keeps the hash of a token (again: no change).
	Record(hash string, kind authorization.AuthKind, id uint) error
}

// LegacyMode says what happens with tokens with an old signature.
type LegacyMode string

const (
	LegacyLearn LegacyMode = "learn" // accept all, and record each one
	LegacyKnown LegacyMode = "known" // accept only those recorded while learning
	LegacyOff   LegacyMode = "off"   // accept none
)

// ParseLegacyMode reads a setting; empty: learn.
func ParseLegacyMode(value string) (LegacyMode, error) {
	switch mode := LegacyMode(value); mode {
	case "":
		return LegacyLearn, nil
	case LegacyLearn, LegacyKnown, LegacyOff:
		return mode, nil
	}
	return "", fmt.Errorf("%q is not learn, known or off", value)
}

type AuthorizationService struct {
	key      *ecdsa.PrivateKey // old tokens, and HomeKey
	tokenKey []byte            // new tokens

	legacyMode   LegacyMode
	legacyTokens LegacyTokens
	legacySeen   sync.Map // hashes known to be recorded, so not every request asks the database
}

// Create a new AuthorizationService. The key is the one of the old tokens (ECDSA P-256); tokenKey signs the new ones.
// Without UseLegacyTokens no old tokens are accepted.
func NewAuthorizationService(key crypto.PrivateKey, tokenKey []byte) (*AuthorizationService, error) {
	ecdsaKey, ok := key.(*ecdsa.PrivateKey)
	if !ok {
		return nil, ErrInvalidKeyAlgorithm
	}
	if len(tokenKey) < tokenKeySize {
		return nil, ErrTokenKeyTooShort
	}

	return &AuthorizationService{
		key:        ecdsaKey,
		tokenKey:   tokenKey,
		legacyMode: LegacyOff,
	}, nil
}

// UseLegacyTokens sets which tokens with an old signature are accepted. Call it before serving requests.
func (s *AuthorizationService) UseLegacyTokens(mode LegacyMode, tokens LegacyTokens) {
	s.legacyMode = mode
	s.legacyTokens = tokens
}

// Create a new AuthorizationService with the keys from two files; a file that does not exist is made.
func NewAuthorizationServiceFromFiles(path, tokenKeyPath string) (*AuthorizationService, error) {
	key, err := keyFromFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}

		// File did not exist, so generate it.
		err = generateKeyFile(path)
		if err != nil {
			return nil, err
		}

		// Load the key from newly generated file.
		key, err = keyFromFile(path)
		if err != nil {
			return nil, err
		}
	}

	tokenKey, err := tokenKeyFromFile(tokenKeyPath)
	if os.IsNotExist(err) {
		if err = generateTokenKeyFile(tokenKeyPath); err != nil {
			return nil, err
		}
		tokenKey, err = tokenKeyFromFile(tokenKeyPath)
	}
	if err != nil {
		return nil, err
	}

	return NewAuthorizationService(key, tokenKey)
}

// tokenKeyFromFile reads the key of the tokens (hex digits).
func tokenKeyFromFile(path string) ([]byte, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(text)))
	if err != nil {
		return nil, fmt.Errorf("%s: not a key in hex digits", path) // not the content of the file
	}
	return key, nil
}

// generateTokenKeyFile makes a random key. Random, not derived from the old key: whoever finds that one would have both.
func generateTokenKeyFile(path string) error {
	logrus.Info("generating token key file")
	key := make([]byte, tokenKeySize)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = file.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// Open a file and attempt to read the private key from it.
func keyFromFile(path string) (crypto.PrivateKey, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	pemString, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}

	defer logrus.Info("key was successfully loaded from file")

	block, _ := pem.Decode(pemString)
	return x509.ParseECPrivateKey(block.Bytes)
}

// Generate a new private key and save it to a file.
func generateKeyFile(path string) error {
	logrus.Info("generating key file")

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}

	ecder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}

	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()

	err = pem.Encode(file, &pem.Block{Type: "EC PRIVATE KEY", Bytes: ecder})
	if err != nil {
		return err
	}

	return nil
}

// HomeKey is the secret the devices of one account share (64 hex digits), derived from the server's key, so nothing is
// stored. With it they encrypt the list of registered smartphones they send to each other over their own radio: the
// server knows the key, but never gets that list. Only for the devices themselves: never in an answer to an app.
//
// Still derived from the old key (P-256), on purpose: a device that gets another home key takes it for another account
// and forgets its smartphones (PhoneSync::SetHomeKey in needforheat-generic-firmware). Change the firmware first.
func (s *AuthorizationService) HomeKey(accountID uint) (string, error) {
	secret, err := s.key.Bytes()
	if err != nil {
		return "", err
	}
	key, err := hkdf.Key(sha256.New, secret, nil, "nfh home key v1 account "+strconv.FormatUint(uint64(accountID), 10), 32)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(key), nil
}

func (s *AuthorizationService) CreateToken(kind authorization.AuthKind, id uint, expiry time.Time) (string, error) {
	return authorization.NewToken(kind, id, expiry, s.tokenKey)
}

func (s *AuthorizationService) CreateTokenFromAuthorization(auth authorization.Authorization, expiry time.Time) (string, error) {
	return authorization.NewTokenFromAuthorization(auth, expiry, s.tokenKey)
}

// ParseTokenToAuthorization checks a token and returns what it allows.
func (s *AuthorizationService) ParseTokenToAuthorization(tokenString string) (*authorization.Authorization, error) {
	keys := authorization.Keys{Token: s.tokenKey}
	if s.legacyMode != LegacyOff && s.legacyTokens != nil {
		keys.Legacy = s.key.Public()
	}
	token, err := authorization.ParseToken(tokenString, keys)
	if err != nil {
		return nil, err
	}
	if token.Legacy {
		if err = s.checkLegacy(tokenString, token); err != nil {
			return nil, err
		}
	}
	return &token.Authorization, nil
}

// checkLegacy decides about a token with a valid old signature. If someone can compute the private key from such
// signatures, a forged token has a valid signature too, but it is not one of the tokens seen while learning.
func (s *AuthorizationService) checkLegacy(tokenString string, token *authorization.ParsedToken) error {
	// Of the signed part only: an ES256 signature can be changed into another valid one without the key.
	signed := tokenString[:strings.LastIndex(tokenString, ".")]
	sum := sha256.Sum256([]byte(signed))
	hash := hex.EncodeToString(sum[:])
	if _, seen := s.legacySeen.Load(hash); seen {
		return nil
	}

	if s.legacyMode == LegacyLearn {
		// A failure costs nobody access: as before, and recorded at the next request.
		if err := s.legacyTokens.Record(hash, token.Kind, token.ID); err != nil {
			logrus.WithError(err).Warn("could not record a token with an old signature")
			return nil
		}
		s.legacySeen.Store(hash, struct{}{})
		return nil
	}

	known, err := s.legacyTokens.Known(hash)
	if err != nil {
		return fmt.Errorf("%w: %w", authorization.ErrLegacyTokenCheck, err)
	}
	if !known {
		logrus.Warnf("refused a token with an old signature that was not seen before: %s %d", token.Kind, token.ID)
		return authorization.ErrLegacyToken
	}
	s.legacySeen.Store(hash, struct{}{})
	return nil
}
