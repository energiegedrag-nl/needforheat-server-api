package device

import (
	"errors"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/devicetype"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/upload"
	"github.com/sirupsen/logrus"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrDeviceActivationSecretIncorrect = errors.New("device activation_secret is incorrect")
	ErrDeviceActivationSecretUsed      = errors.New("device activation_secret was already used or is too old")
)

// SingleUseSecretLifetime is how long a single-use secret can activate the device after the app registered or renewed
// it. The app renews it just before it sends the Wi-Fi credentials, so a device needs it within minutes; the rest is
// room for retries. It closes the secret again after a pairing that never finished, e.g. a wrong Wi-Fi password.
const SingleUseSecretLifetime = time.Hour

// A Device is collects measurements in a subject's account.
type Device struct {
	ID                   uint                  `json:"id"`
	Name                 string                `json:"name"`
	DeviceType           devicetype.DeviceType `json:"device_type"`
	AccountID            uint                  `json:"account_id"`
	ActivationSecret     string                `json:"activation_secret,omitempty"` // This can be removed if a device uses JWT's too.
	ActivationSecretHash string                `json:"-"`                           // This can be removed if a device uses JWT's too.
	ActivatedAt          *needforheat.Time     `json:"activated_at"`
	AuthorizationToken   string                `json:"authorization_token,omitempty"`
	Uploads              []upload.Upload       `json:"uploads,omitempty"`
	LatestUpload         *needforheat.Time     `json:"latest_upload,omitempty"`
	// ReleasedAt is set when the researcher released the device for another participant (Cockpit). The row is then
	// archived under another name; uploads with its token get 410 Gone.
	ReleasedAt *needforheat.Time `json:"released_at,omitempty"`
	// SingleUseSecret: the activation secret expires with the first upload after it was used, so a photo of the QR
	// code is worthless afterwards. Opt-in by the app (POST /device, PUT /device/{name}/activation_secret): an app
	// that does not know it cannot renew the secret, and pairing again after a Wi-Fi reset would fail.
	SingleUseSecret bool `json:"single_use_secret,omitempty"`
	// SecretActivatedAt is when the current secret was last used to activate; nil after it was renewed.
	SecretActivatedAt *needforheat.Time `json:"-"`
	// SecretExpiredAt is set by the first upload after SecretActivatedAt. Until then the device may activate again,
	// because the answer with its token can get lost.
	SecretExpiredAt *needforheat.Time `json:"-"`
	// SecretValidUntil is the end of SingleUseSecretLifetime; nil: no limit (a secret that is not for single use).
	SecretValidUntil *needforheat.Time `json:"-"`
	// TokensValidFrom: device tokens issued before this time are refused. Set when a device with a single-use secret
	// activates, so whoever got an earlier token is out as soon as the participant pairs the device again.
	TokensValidFrom *needforheat.Time `json:"-"`
}

// MakeSecretSingleUse makes the current activation secret valid for one activation, for a limited time.
func (d *Device) MakeSecretSingleUse(now time.Time) {
	until := needforheat.Time(now.Add(SingleUseSecretLifetime))
	d.SingleUseSecret = true
	d.SecretValidUntil = &until
}

// AcceptsToken reports whether a device token issued at this time is still valid. Tokens have whole seconds.
func (d *Device) AcceptsToken(issuedAt time.Time) bool {
	return d.TokensValidFrom == nil || issuedAt.Unix() >= d.TokensValidFrom.Unix()
}

// Create a new Device.
func MakeDevice(name string, deviceType devicetype.DeviceType, accountID uint, activationSecret string) Device {
	activationSecretHash, err := bcrypt.GenerateFromPassword([]byte(activationSecret), 12)
	if err != nil {
		logrus.Error("a device was created, but activationSecretHash could not be generated")
	}

	now := time.Now().Unix()
	activatedAt := needforheat.Time(time.Unix(now, 0))

	// Hack, so monitoring works when you add a new ENelogic
	if deviceType.Name == "enelogic" {
		return Device{
			Name:                 name,
			DeviceType:           deviceType,
			AccountID:            accountID,
			ActivationSecretHash: string(activationSecretHash),
			ActivatedAt:          &activatedAt,
		}
	} else {
		return Device{
			Name:                 name,
			DeviceType:           deviceType,
			AccountID:            accountID,
			ActivationSecretHash: string(activationSecretHash),
		}
	}
}

// Activate a device.
func (d *Device) Activate(activationSecret string) error {
	if activationSecret == "" || bcrypt.CompareHashAndPassword([]byte(d.ActivationSecretHash), []byte(activationSecret)) != nil {
		return ErrDeviceActivationSecretIncorrect
	}
	now := time.Now().Unix()
	if d.SingleUseSecret && (d.SecretExpiredAt != nil || d.SecretValidUntil != nil && now > d.SecretValidUntil.Unix()) {
		return ErrDeviceActivationSecretUsed
	}

	activatedAt := needforheat.Time(time.Unix(now, 0))
	d.ActivatedAt = &activatedAt
	d.SecretActivatedAt = &activatedAt
	// Not for other devices: there anyone with a photo of the QR code could activate and so cut off the real device.
	if d.SingleUseSecret {
		d.TokensValidFrom = &activatedAt
	}

	return nil
}

// Add an upload to a device.
func (d *Device) AddUpload(upload upload.Upload) {
	d.Uploads = append(d.Uploads, upload)
}
