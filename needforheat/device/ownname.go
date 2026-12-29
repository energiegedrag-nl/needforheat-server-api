package device

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxOwnNameLength is the number of characters an own name can have.
const MaxOwnNameLength = 20

// ErrInvalidOwnName is returned for an own name that is too long or has characters that cannot be shown.
var ErrInvalidOwnName = errors.New("invalid own name")

// CleanOwnName gives the own name a participant typed for a device ("Test module", "Bedroom left") without spaces
// around it and with single spaces in it; "" means no own name. It is free text, so it can hold personal data: the app
// says so where it is typed, and it is kept out of the measurements (table device_own_name).
func CleanOwnName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", ErrInvalidOwnName
	}
	name = strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(name) > MaxOwnNameLength {
		return "", ErrInvalidOwnName
	}
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return "", ErrInvalidOwnName
		}
	}
	return name, nil
}
