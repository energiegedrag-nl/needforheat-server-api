package repositories

import (
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/device"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/measurement"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/property"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/upload"
	"gorm.io/gorm"
)

type DeviceRepository struct {
	db *gorm.DB
}

// Create a new DeviceRepository.
func NewDeviceRepository(db *gorm.DB) *DeviceRepository {
	return &DeviceRepository{
		db: db,
	}
}

// Database representation of a [device.Device]
type DeviceModel struct {
	gorm.Model
	Name                 string `gorm:"unique;not null"`
	DeviceTypeModelID    uint   `gorm:"column:device_type_id"`
	DeviceType           DeviceTypeModel
	AccountModelID       uint `gorm:"column:account_id"`
	ActivationSecretHash string
	ActivatedAt          *needforheat.Time
	ReleasedAt           *needforheat.Time
	Room                 string `gorm:"size:32"` // only written by SetRoom
	OwnName              string `gorm:"size:20"` // only written by SetOwnName
	Uploads              []UploadModel `gorm:"polymorphic:Instance;"`
}

// Set the name of the table in the database.
func (DeviceModel) TableName() string {
	return "device"
}

// Every room a device has been in, so that measurements can be linked to the room in which they were taken.
type DeviceRoomModel struct {
	ID            uint             `gorm:"primaryKey"`
	DeviceModelID uint             `gorm:"column:device_id;index;not null"`
	Room          string           `gorm:"size:32"` // "": no room any more
	Since         needforheat.Time `gorm:"not null"`
}

// Set the name of the table in the database.
func (DeviceRoomModel) TableName() string {
	return "device_room"
}

// Every own name a device has had: a participant may type there where it was ("Attic left"). Apart from the measurements,
// because it is free text and can hold personal data; leave it out of what is published.
type DeviceOwnNameModel struct {
	ID            uint             `gorm:"primaryKey"`
	DeviceModelID uint             `gorm:"column:device_id;index;not null"`
	OwnName       string           `gorm:"size:20"` // "": no own name any more
	Since         needforheat.Time `gorm:"not null"`
}

// Set the name of the table in the database.
func (DeviceOwnNameModel) TableName() string {
	return "device_own_name"
}

// Create a DeviceModel from a [device.Device]. Without its room and own name: those are stored by SetRoom and
// SetOwnName, and an update for another reason must not put back an earlier one.
func MakeDeviceModel(device device.Device) DeviceModel {
	var uploadModels []UploadModel

	for _, upload := range device.Uploads {
		uploadModels = append(uploadModels, MakeUploadModel(upload))
	}

	return DeviceModel{
		Model:                gorm.Model{ID: device.ID},
		Name:                 device.Name,
		DeviceTypeModelID:    device.DeviceType.ID,
		DeviceType:           MakeDeviceTypeModel(device.DeviceType),
		AccountModelID:       device.AccountID,
		ActivationSecretHash: device.ActivationSecretHash,
		ActivatedAt:          device.ActivatedAt,
		ReleasedAt:           device.ReleasedAt,
		Uploads:              uploadModels,
	}
}

// Create a [device.Device] from a DeviceModel.
func (m *DeviceModel) fromModel() device.Device {
	var uploads []upload.Upload

	for _, uploadModel := range m.Uploads {
		uploads = append(uploads, uploadModel.fromModel())
	}

	return device.Device{
		ID:                   m.Model.ID,
		Name:                 m.Name,
		DeviceType:           m.DeviceType.fromModel(),
		AccountID:            m.AccountModelID,
		ActivationSecretHash: m.ActivationSecretHash,
		ActivatedAt:          m.ActivatedAt,
		ReleasedAt:           m.ReleasedAt,
		Room:                 m.Room,
		OwnName:              m.OwnName,
		Uploads:              uploads,
	}
}

func (r *DeviceRepository) Find(device device.Device) (device.Device, error) {
	deviceModel := MakeDeviceModel(device)
	err := r.db.Preload("DeviceType").Preload("Uploads").Where(&deviceModel).First(&deviceModel).Error
	return deviceModel.fromModel(), err
}

func (r *DeviceRepository) FindCloudFeedAuthCreationTimeFromDeviceID(deviceID uint) (*needforheat.Time, error) {
	result := struct {
		CreatedAt needforheat.Time
	}{}

	err := r.db.
		Table("device").
		Select("cloud_feed.created_at").
		Joins("JOIN device_type ON device.device_type_id = device_type.id").
		Joins("JOIN cloud_feed_type ON device_type.name = cloud_feed_type.name").
		Joins("JOIN account ON device.account_id = account.id").
		Joins("JOIN cloud_feed ON account.id = cloud_feed.account_id").
		Where("device.id = ?", deviceID).
		First(&result).
		Error

	if err != nil {
		return nil, err
	}

	return &result.CreatedAt, nil
}

func (r *DeviceRepository) GetMeasurements(device device.Device, filters map[string]string) ([]measurement.Measurement, error) {
	// empty array of measurements
	var measurements []measurement.Measurement = make([]measurement.Measurement, 0)

	query := r.db.
		Model(&measurement.Measurement{}).
		Preload("Property").
		Joins("JOIN upload ON measurement.upload_id = upload.id AND upload.instance_type = 'device'").
		Joins("JOIN device ON upload.instance_id = device.id").
		Where("device.id = ?", device.ID)

	// apply filters
	for name, value := range filters {
		switch name {
		case "property":
			name = "property_id"
		case "start":
			name = "measurement.time >= ?"
		case "end":
			name = "measurement.time <= ?"
		}

		query = query.Where(name, value)
	}

	err := query.Find(&measurements).Error

	if err != nil {
		return nil, err
	}

	return measurements, nil
}

func (r *DeviceRepository) GetProperties(device device.Device) ([]property.Property, error) {
	var properties []property.Property = make([]property.Property, 0)

	err := r.db.
		Table("device").
		Select("DISTINCT property.id, property.name").
		Joins("JOIN upload ON device.id = upload.instance_id AND upload.instance_type = 'device'").
		Joins("JOIN measurement ON upload.id = measurement.upload_id").
		Joins("JOIN property ON property.id = measurement.property_id").
		Where("device.id = ?", device.ID).
		Scan(&properties).
		Error

	if err != nil {
		return nil, err
	}

	return properties, nil
}

func (r *DeviceRepository) GetAll() ([]device.Device, error) {
	var devices []device.Device

	var deviceModels []DeviceModel
	err := r.db.Preload("DeviceType").Preload("Uploads").Find(&deviceModels).Error
	if err != nil {
		return nil, err
	}

	for _, deviceModel := range deviceModels {
		devices = append(devices, deviceModel.fromModel())
	}

	return devices, nil
}

func (r *DeviceRepository) GetAllByAccount(accountID uint) ([]device.Device, error) {
	var devices []device.Device
	var deviceModels []DeviceModel

	// A released device stays with the account on the server (its uploads), but is no longer part of the
	// participant's setup in the app.
	err := r.db.Where("account_id = ? AND released_at IS NULL", accountID).Preload("DeviceType").Find(&deviceModels).Error
	if err != nil {
		return nil, err
	}

	for _, deviceModel := range deviceModels {
		devices = append(devices, deviceModel.fromModel())
	}

	return devices, nil
}

func (r *DeviceRepository) Create(device device.Device) (device.Device, error) {
	deviceModel := MakeDeviceModel(device)
	err := r.db.Preload("").Create(&deviceModel).Error
	return deviceModel.fromModel(), err
}

func (r *DeviceRepository) Update(device device.Device) (device.Device, error) {
	deviceModel := MakeDeviceModel(device)
	err := r.db.Model(&deviceModel).Updates(deviceModel).Error
	return deviceModel.fromModel(), err
}

func (r *DeviceRepository) Delete(device device.Device) error {
	deviceModel := MakeDeviceModel(device)
	return r.db.Delete(&deviceModel).Error
}

// IsReleased reports whether the device was released for another participant.
func (r *DeviceRepository) IsReleased(id uint) (bool, error) {
	var count int64
	err := r.db.Model(&DeviceModel{}).Where("id = ? AND released_at IS NOT NULL", id).Count(&count).Error
	return count > 0, err
}

// SetRoom stores the room of a device and adds it to the history; nothing when it is in that room already.
func (r *DeviceRepository) SetRoom(id uint, room string, since needforheat.Time) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var model DeviceModel
		if err := tx.Select("id", "room").First(&model, id).Error; err != nil {
			return err
		}
		if model.Room == room {
			return nil
		}
		if err := tx.Model(&DeviceModel{}).Where("id = ?", id).Update("room", room).Error; err != nil {
			return err
		}
		return tx.Create(&DeviceRoomModel{DeviceModelID: id, Room: room, Since: since}).Error
	})
}

// SetOwnName stores the own name of a device and adds it to the history; nothing when it has that name already.
func (r *DeviceRepository) SetOwnName(id uint, name string, since needforheat.Time) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var model DeviceModel
		if err := tx.Select("id", "own_name").First(&model, id).Error; err != nil {
			return err
		}
		if model.OwnName == name {
			return nil
		}
		if err := tx.Model(&DeviceModel{}).Where("id = ?", id).Update("own_name", name).Error; err != nil {
			return err
		}
		return tx.Create(&DeviceOwnNameModel{DeviceModelID: id, OwnName: name, Since: since}).Error
	})
}
