package repositories

import (
	"errors"
	"fmt"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/device"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/inventory"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// InventoryDeviceModel is a device in the inventory of the flash station (energiegedrag-cockpit docs/ontwerp.md, § 6).
type InventoryDeviceModel struct {
	ID              uint   `gorm:"primaryKey"`
	MAC             string `gorm:"column:mac;size:17;uniqueIndex;not null"`
	Chip            string `gorm:"size:32"`
	DeviceType      string `gorm:"size:191"`
	Name            string `gorm:"size:32;index"`
	Firmware        string `gorm:"size:191"`
	FirmwareVersion string `gorm:"size:64"`
	State           string `gorm:"size:16;not null"`
	AccountID       *uint
	Note            string `gorm:"size:1024"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (InventoryDeviceModel) TableName() string {
	return "inventory_device"
}

// InventoryEventModel is one step in the history of an inventory device.
type InventoryEventModel struct {
	ID                uint      `gorm:"primaryKey"`
	InventoryDeviceID uint      `gorm:"index;not null"`
	At                time.Time `gorm:"not null"`
	Event             string    `gorm:"size:16;not null"`
	State             string    `gorm:"size:16;not null"`
	AccountID         *uint
	Details           string `gorm:"size:1024"`
}

func (InventoryEventModel) TableName() string {
	return "inventory_event"
}

var (
	// ErrUnknownAccount is returned when a device is assigned to an account that does not exist.
	ErrUnknownAccount = errors.New("unknown account")
	// ErrNothingToRelease is returned when no active (not yet released) device has the name.
	ErrNothingToRelease = errors.New("no active device with this name")
	// ErrReleaseAndKeep is returned for a flash that asks both to release the device and to keep its account.
	ErrReleaseAndKeep = errors.New("release and keep_account exclude each other")
)

type InventoryRepository struct {
	db *gorm.DB
}

func NewInventoryRepository(db *gorm.DB) *InventoryRepository {
	return &InventoryRepository{db: db}
}

func (m InventoryDeviceModel) toDevice() inventory.Device {
	return inventory.Device{
		ID:              m.ID,
		MAC:             m.MAC,
		Chip:            m.Chip,
		DeviceType:      m.DeviceType,
		Name:            m.Name,
		Firmware:        m.Firmware,
		FirmwareVersion: m.FirmwareVersion,
		State:           m.State,
		AccountID:       m.AccountID,
		Note:            m.Note,
		CreatedAt:       m.CreatedAt.Unix(),
		UpdatedAt:       m.UpdatedAt.Unix(),
	}
}

// inUse looks up devices with these names in the device table: those were activated by the app.
func (r *InventoryRepository) inUse(names []string) (map[string]*inventory.InUse, error) {
	out := map[string]*inventory.InUse{}
	if len(names) == 0 {
		return out, nil
	}
	var rows []struct {
		Name        string
		AccountID   uint
		CampaignID  uint
		ActivatedAt *needforheat.Time
	}
	err := r.db.Table("device").
		Select("device.name, device.account_id, account.campaign_id, device.activated_at").
		Joins("JOIN account ON account.id = device.account_id").
		Where("device.name IN ? AND device.deleted_at IS NULL AND device.released_at IS NULL", names).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.Name] = &inventory.InUse{AccountID: row.AccountID, CampaignID: row.CampaignID, ActivatedAt: cockpitUnix(row.ActivatedAt)}
	}
	return out, nil
}

func cockpitUnix(t *needforheat.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.Unix()
	return &v
}

func (r *InventoryRepository) withInUse(models []InventoryDeviceModel) ([]inventory.Device, error) {
	names := []string{}
	for _, m := range models {
		if m.Name != "" {
			names = append(names, m.Name)
		}
	}
	used, err := r.inUse(names)
	if err != nil {
		return nil, err
	}
	devices := make([]inventory.Device, 0, len(models))
	for _, m := range models {
		d := m.toDevice()
		if m.Name != "" {
			d.InUse = used[m.Name]
		}
		devices = append(devices, d)
	}
	return devices, nil
}

// List returns all inventory devices, most recently changed first.
func (r *InventoryRepository) List() ([]inventory.Device, error) {
	var models []InventoryDeviceModel
	if err := r.db.Order("updated_at DESC, id DESC").Find(&models).Error; err != nil {
		return nil, err
	}
	return r.withInUse(models)
}

func (r *InventoryRepository) get(tx *gorm.DB, where string, arg any) (inventory.Device, error) {
	var m InventoryDeviceModel
	if err := tx.Where(where, arg).First(&m).Error; err != nil {
		return inventory.Device{}, err
	}
	devices, err := r.withInUse([]InventoryDeviceModel{m})
	if err != nil {
		return inventory.Device{}, err
	}
	d := devices[0]
	var events []InventoryEventModel
	if err := tx.Where("inventory_device_id = ?", m.ID).Order("at DESC, id DESC").Find(&events).Error; err != nil {
		return inventory.Device{}, err
	}
	d.Events = []inventory.Event{}
	for _, e := range events {
		d.Events = append(d.Events, inventory.Event{ID: e.ID, At: e.At.Unix(), Event: e.Event, State: e.State, AccountID: e.AccountID, Details: e.Details})
	}
	return d, nil
}

// Get returns one device with its history.
func (r *InventoryRepository) Get(id uint) (inventory.Device, error) {
	return r.get(r.db, "id = ?", id)
}

// GetByMAC returns one device with its history; mac must be normalized.
func (r *InventoryRepository) GetByMAC(mac string) (inventory.Device, error) {
	return r.get(r.db, "mac = ?", mac)
}

// releaseDevices archives the active device rows with this name (activated by the app): renamed to
// inventory.ArchivedName, released_at set. Their uploads stay with their account; the name is free for the next
// account. It returns a description for the history, empty when there was nothing to release.
func releaseDevices(tx *gorm.DB, name string, now time.Time) (string, error) {
	if name == "" {
		return "", nil
	}
	var rows []DeviceModel
	if err := tx.Where("name = ? AND released_at IS NULL", name).Find(&rows).Error; err != nil {
		return "", err
	}
	details := ""
	for _, d := range rows {
		archived := inventory.ArchivedName(d.Name, now)
		if err := tx.Model(&DeviceModel{}).Where("id = ?", d.ID).
			Updates(map[string]any{"name": archived, "released_at": now}).Error; err != nil {
			return "", err
		}
		details = joinDetails(details, fmt.Sprintf("device %s of account %d archived as %s", d.Name, d.AccountModelID, archived))
	}
	return details, nil
}

// ReleaseByName releases the active device row with this name, also when the device is not in the inventory
// (flashed before the inventory existed, or with another tool). If the inventory knows the name, the release is
// recorded there as well. It returns ErrNothingToRelease when no active device has this name.
func (r *InventoryRepository) ReleaseByName(name string, details string, now time.Time) (string, error) {
	var archived string
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var m InventoryDeviceModel
		err := tx.Where("name = ?", name).First(&m).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		done, err := releaseDevices(tx, name, now)
		if err != nil {
			return err
		}
		if done == "" {
			return ErrNothingToRelease
		}
		archived = done
		if m.ID == 0 {
			return nil
		}
		// The inventory follows if it can; a shipped device stays shipped (it is still with the participant).
		if state, err := inventory.Next(m.State, inventory.EventRelease, false); err == nil {
			m.State, m.AccountID = state, nil
		}
		m.UpdatedAt = now
		if err := tx.Save(&m).Error; err != nil {
			return err
		}
		return tx.Create(&InventoryEventModel{InventoryDeviceID: m.ID, At: now, Event: inventory.EventRelease, State: m.State,
			Details: joinDetails(done, details)}).Error
	})
	return archived, err
}

func joinDetails(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "; " + b
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// activeDeviceAccount returns the account of the active (not released) device row with this name, or nil.
func activeDeviceAccount(tx *gorm.DB, name string) (*uint, error) {
	if name == "" {
		return nil, nil
	}
	var rows []DeviceModel
	if err := tx.Where("name = ? AND released_at IS NULL", name).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	id := rows[0].AccountModelID
	return &id, nil
}

// renewActivationSecret replaces the activation secret hash of the participant's active device row with this name
// and clears activated_at, so the device activates again with the secret it got from a full erase. Rows of other
// accounts and released rows are left alone. Without a secret nothing changes (the device kept its old one, or the
// flash station did not see the QR code).
func renewActivationSecret(tx *gorm.DB, name string, accountID uint, secret string) (string, error) {
	if name == "" {
		return "", nil
	}
	if secret == "" {
		return "activation secret unchanged (no QR code from the flash station)", nil
	}
	// The device logs its QR code at every boot, also without a full erase: then the secret is the same and the device
	// keeps its token and will not activate again, so nothing may change (22-11: activated_at was cleared, the app
	// showed the module as not paired).
	var rows []DeviceModel
	if err := tx.Where("name = ? AND account_id = ? AND released_at IS NULL", name, accountID).Find(&rows).Error; err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil // not paired yet: the app creates the row with the new secret
	}
	if bcrypt.CompareHashAndPassword([]byte(rows[0].ActivationSecretHash), []byte(secret)) == nil {
		return "activation secret unchanged (same secret, no full erase)", nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), 12)
	if err != nil {
		return "", err
	}
	result := tx.Model(&DeviceModel{}).
		Where("name = ? AND account_id = ? AND released_at IS NULL", name, accountID).
		Updates(map[string]any{"activation_secret_hash": string(hash), "activated_at": nil,
			"secret_activated_at": nil, "secret_expired_at": nil,
			"secret_valid_until": needforheat.Time(time.Now().Add(device.SingleUseSecretLifetime))})
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected == 0 {
		return "", nil // not paired yet: the app creates the row with the new secret
	}
	return fmt.Sprintf("device %s: new activation secret, pair again with the app", name), nil
}

// RecordFlash adds a device to the inventory or updates it after it was flashed. f.MAC must be normalized.
func (r *InventoryRepository) RecordFlash(f inventory.Flash, now time.Time) (inventory.Device, error) {
	if f.Release && f.KeepAccount {
		return inventory.Device{}, ErrReleaseAndKeep
	}
	var id uint
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var m InventoryDeviceModel
		err := tx.Where("mac = ?", f.MAC).First(&m).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		state, err := inventory.Next(m.State, inventory.EventFlash, f.Force || f.Release || f.KeepAccount)
		if err != nil {
			return err
		}
		details := f.Firmware + " " + f.FirmwareVersion
		var account *uint
		// The participant of a repair: the inventory link, or else the account of the active device row the app
		// created (a device paired with the app without an inventory assignment; the flash station treats that as
		// linked too). Without this fallback keep_account was ignored and the old activation secret stayed (21-11).
		keepFor := m.AccountID
		if f.KeepAccount && keepFor == nil {
			keepFor, err = activeDeviceAccount(tx, firstNonEmpty(f.Name, m.Name))
			if err != nil {
				return err
			}
		}
		switch {
		case f.KeepAccount && keepFor != nil:
			// Repaired for the same participant: back in the lab, still theirs.
			state, account = inventory.Returned, keepFor
			details += " (repair; stays with the same account)"
			done, err := renewActivationSecret(tx, firstNonEmpty(f.Name, m.Name), *keepFor, f.ActivationSecret)
			if err != nil {
				return err
			}
			details = joinDetails(details, done)
		case f.Release:
			names := []string{m.Name}
			if f.Name != m.Name {
				names = append(names, f.Name)
			}
			for _, name := range names {
				done, err := releaseDevices(tx, name, now)
				if err != nil {
					return err
				}
				details = joinDetails(details, done)
			}
			details += " (released for another participant)"
		case m.AccountID != nil:
			details += " (was assigned to an account; link removed)"
		}
		m.MAC, m.Chip, m.DeviceType, m.Name = f.MAC, f.Chip, f.DeviceType, f.Name
		m.Firmware, m.FirmwareVersion, m.State, m.AccountID = f.Firmware, f.FirmwareVersion, state, account
		m.UpdatedAt = now
		if m.ID == 0 {
			m.CreatedAt = now
		}
		if err := tx.Save(&m).Error; err != nil {
			return err
		}
		id = m.ID
		return tx.Create(&InventoryEventModel{InventoryDeviceID: m.ID, At: now, Event: inventory.EventFlash, State: state, AccountID: account, Details: details}).Error
	})
	if err != nil {
		return inventory.Device{}, err
	}
	return r.Get(id)
}

// Apply records an event on an existing device.
func (r *InventoryRepository) Apply(id uint, c inventory.Change, now time.Time) (inventory.Device, error) {
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var m InventoryDeviceModel
		if err := tx.Where("id = ?", id).First(&m).Error; err != nil {
			return err
		}
		state, err := inventory.Next(m.State, c.Event, false)
		if err != nil {
			return err
		}
		details := c.Details
		switch c.Event {
		case inventory.EventShip:
			if m.State == inventory.Returned && m.AccountID == nil {
				return inventory.ErrNoAccount
			}
		case inventory.EventRelease:
			done, err := releaseDevices(tx, m.Name, now)
			if err != nil {
				return err
			}
			details = joinDetails(done, details)
		}
		if c.Event == inventory.EventAssign {
			if c.AccountID == nil {
				return ErrUnknownAccount
			}
			var count int64
			if err := tx.Table("account").Where("id = ? AND deleted_at IS NULL", *c.AccountID).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return ErrUnknownAccount
			}
			m.AccountID = c.AccountID
		}
		if !inventory.KeepsAccount(state) {
			m.AccountID = nil
		}
		m.State = state
		m.UpdatedAt = now
		if c.Event == inventory.EventNote {
			m.Note = c.Details
		}
		if err := tx.Save(&m).Error; err != nil {
			return err
		}
		return tx.Create(&InventoryEventModel{InventoryDeviceID: m.ID, At: now, Event: c.Event, State: state, AccountID: m.AccountID, Details: details}).Error
	})
	if err != nil {
		return inventory.Device{}, err
	}
	return r.Get(id)
}
