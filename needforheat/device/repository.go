package device

import (
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/measurement"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/property"
)

// A DeviceRepository can load, store and delete devices.
type DeviceRepository interface {
	Find(device Device) (Device, error)
	FindCloudFeedAuthCreationTimeFromDeviceID(deviceID uint) (*needforheat.Time, error)
	GetProperties(device Device) ([]property.Property, error)
	GetMeasurements(device Device, filters map[string]string) ([]measurement.Measurement, error)
	GetAll() ([]Device, error)
	Create(Device) (Device, error)
	Update(Device) (Device, error)
	Delete(Device) error
	GetAllByAccount(accountID uint) ([]Device, error)
	IsReleased(id uint) (bool, error)
	// ExpireUsedSecret ends the single-use secret of a device that activated with it and now uploads.
	ExpireUsedSecret(id uint, now needforheat.Time) error
	// RenewSecret stores a new single-use secret (hash), valid until that time, for an unreleased device of this account.
	RenewSecret(id, accountID uint, secretHash string, validUntil needforheat.Time) error
	// AcceptsDeviceToken reports whether a device token issued at this time is still valid.
	AcceptsDeviceToken(id uint, issuedAt time.Time) (bool, error)
}
