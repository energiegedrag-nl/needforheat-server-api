package services

import (
	"errors"
	"strings"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/campaign"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/device"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/measurement"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/property"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/upload"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrDeviceDoesNotBelongToAccount = errors.New("device does not belong to this account")
	ErrDeviceTypeNameInvalid        = errors.New("device type name invalid")
	ErrActivationSecretInvalid      = errors.New("activation secret must have 1 to 72 bytes")
)

type DeviceService struct {
	repository device.DeviceRepository

	// Services used when activating a device.
	authService *AuthorizationService

	// Services used when creating a device.
	deviceTypeService *DeviceTypeService
	accountService    *AccountService

	// Services used when getting device info.
	uploadService *UploadService
}

// Create a new DeviceService.
func NewDeviceService(repository device.DeviceRepository, authService *AuthorizationService, deviceTypeService *DeviceTypeService, AccountService *AccountService, uploadService *UploadService) *DeviceService {
	return &DeviceService{
		repository:        repository,
		authService:       authService,
		deviceTypeService: deviceTypeService,
		accountService:    AccountService,
		uploadService:     uploadService,
	}
}

func (s *DeviceService) Create(name string, accountID uint, activationSecret string, singleUse bool) (device.Device, error) {
	splitDeviceTypeName := strings.Split(name, "-")
	if len(splitDeviceTypeName) != 2 {
		return device.Device{}, ErrDeviceTypeNameInvalid
	}

	deviceTypeHash := splitDeviceTypeName[0]
	deviceType, err := s.deviceTypeService.GetByHash(deviceTypeHash)
	if err != nil {
		return device.Device{}, err
	}

	d := device.MakeDevice(name, deviceType, accountID, activationSecret)
	if singleUse {
		d.MakeSecretSingleUse(time.Now())
	}
	return s.repository.Create(d)
}

// RenewActivationSecret lets the participant pair their own device again (a new Wi-Fi network, or a new code after
// switching it on): the device may activate once with the secret the app just scanned. Only for a device of this
// account; moving a device to another account stays the researcher's release.
func (s *DeviceService) RenewActivationSecret(name string, accountID uint, activationSecret string) error {
	if len(activationSecret) == 0 || len(activationSecret) > 72 { // bcrypt takes at most 72 bytes
		return ErrActivationSecretInvalid
	}
	d, err := s.repository.Find(device.Device{Name: name})
	if err != nil {
		return err
	}
	if d.AccountID != accountID {
		return ErrDeviceDoesNotBelongToAccount
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(activationSecret), 12)
	if err != nil {
		return err
	}
	return s.repository.RenewSecret(d.ID, accountID, string(hash), needforheat.Time(time.Now().Add(device.SingleUseSecretLifetime)))
}

func (s *DeviceService) GetByID(id uint) (device.Device, error) {
	return s.repository.Find(device.Device{ID: id})
}

func (s *DeviceService) GetByName(name string) (device.Device, error) {
	d, err := s.repository.Find(device.Device{Name: name})
	if err != nil {
		return device.Device{}, err
	}

	d.LatestUpload, _, err = s.uploadService.GetLatestUploadTimeForDeviceWithID(d.ID)

	if err != nil {
		return device.Device{}, err
	}

	return d, nil
}

func (s *DeviceService) Activate(name, activationSecret string) (device.Device, error) {
	d, err := s.repository.Find(device.Device{Name: name})
	if err != nil {
		return device.Device{}, err
	}

	err = d.Activate(activationSecret)
	if err != nil {
		return d, err
	}

	d, err = s.repository.Update(d)
	if err != nil {
		return d, err
	}

	d.AuthorizationToken, err = s.authService.CreateToken(authorization.DeviceToken, d.ID, time.Time{})
	if err != nil {
		return device.Device{}, err
	}

	// Firmware reads device_type.info_url from this reply (generic firmware v3: the "Info" QR code on the screen).
	d.DeviceType.InfoURL = s.InfoURL(d.AccountID)

	return d, nil
}

// InfoURL is the information page of the campaign of account accountID (campaign.InfoPage), for the device's
// "Info" QR code; "" when there is none or the account cannot be read (the device then says it has no page).
func (s *DeviceService) InfoURL(accountID uint) string {
	a, err := s.accountService.GetByID(accountID)
	if err != nil {
		return ""
	}
	return campaign.InfoPage(a.Campaign.InfoURL)
}

// InfoURLForDevice is InfoURL for the device with this ID: POST /device/info, with which a device that was activated
// earlier (or whose campaign got another page) fetches the address again at start-up.
func (s *DeviceService) InfoURLForDevice(id uint) (string, error) {
	accountID, err := s.GetAccountByDeviceID(id)
	if err != nil {
		return "", err
	}
	return s.InfoURL(accountID), nil
}

func (s *DeviceService) AddUpload(id uint, upload upload.Upload) (device.Device, error) {
	d, err := s.repository.Find(device.Device{ID: id})
	if err != nil {
		return device.Device{}, err
	}

	d.AddUpload(upload)

	return s.repository.Update(d)
}

func (s *DeviceService) GetAccountByDeviceID(id uint) (uint, error) {
	device, err := s.repository.Find(device.Device{ID: id})
	if err != nil {
		return 0, err
	}

	return device.AccountID, nil
}

func (s *DeviceService) GetMeasurementsByDeviceID(id uint, filters map[string]string) ([]measurement.Measurement, error) {
	measurements, err := s.repository.GetMeasurements(device.Device{ID: id}, filters)
	if err != nil {
		return nil, err
	}

	return measurements, nil
}

func (s *DeviceService) GetPropertiesByDeviceID(id uint) ([]property.Property, error) {
	properties, err := s.repository.GetProperties(device.Device{ID: id})
	if err != nil {
		return nil, err
	}

	return properties, nil
}

func (s *DeviceService) GetAllByAccount(accountId uint) ([]device.Device, error) {
	devices, err := s.repository.GetAllByAccount(accountId)
	if err != nil {
		return nil, err
	}

	var parsedDevices []device.Device
	for _, device := range devices {

		device.LatestUpload, _, err = s.uploadService.GetLatestUploadTimeForDeviceWithID(device.ID)
		if err != nil {
			return nil, err
		}
		parsedDevices = append(parsedDevices, device)
	}

	return parsedDevices, nil
}
