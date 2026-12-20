package account

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

var (
	ErrInvitationUnknown = errors.New("invitation is unknown")
	ErrInvitationExpired = errors.New("invitation has expired")
)

const (
	// FirstInvitationValidity is long: the invitation may be printed and sent weeks before it is used.
	FirstInvitationValidity = 365 * 24 * time.Hour
	// ReinvitationValidity is short: such an invitation gives access to measurements that are already there.
	ReinvitationValidity = 14 * 24 * time.Hour

	// 32 characters, 5 bits each, without I, L, O and U (Crockford base32).
	codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	codeLength   = 16 // 80 bits
)

// InvitationState tells whether an invitation can still be used.
type InvitationState string

const (
	InvitationOpen    InvitationState = "open"
	InvitationUsed    InvitationState = "used"
	InvitationExpired InvitationState = "expired"
)

// An Invitation lets a participant activate an account once, with a short code. Only the hash of the code is kept.
type Invitation struct {
	AccountID uint
	CodeHash  string
	ExpiresAt time.Time
	Used      bool
}

// State of the invitation at the given time.
func (i Invitation) State(now time.Time) InvitationState {
	switch {
	case i.Used:
		return InvitationUsed
	case !now.Before(i.ExpiresAt):
		return InvitationExpired
	default:
		return InvitationOpen
	}
}

// InvitationInfo is what the holder of an invitation may know before using it.
type InvitationInfo struct {
	AccountID uint            `json:"account_id"`
	State     InvitationState `json:"state"`
}

// NewInvitationCode returns a random code.
func NewInvitationCode() (string, error) {
	random := make([]byte, codeLength)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	code := make([]byte, codeLength)
	for i, b := range random {
		code[i] = codeAlphabet[b&31] // 256 is a multiple of 32: every character is equally likely
	}
	return string(code), nil
}

// ParseInvitationCode returns the code in its standard form, or false when the text is no invitation code. It accepts
// a code typed by hand: lower case, with spaces or hyphens, and with O, I or L for the digits they look like.
func ParseInvitationCode(text string) (string, bool) {
	if len(text) > 4*codeLength {
		return "", false
	}
	code := strings.NewReplacer(" ", "", "-", "", "O", "0", "I", "1", "L", "1").Replace(strings.ToUpper(text))
	if len(code) != codeLength || strings.Trim(code, codeAlphabet) != "" {
		return "", false
	}
	return code, true
}

// HashInvitationCode returns the hash to store and look up. A fast hash is enough: the code is random, not chosen by
// a person, so it cannot be guessed from the hash.
func HashInvitationCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}
