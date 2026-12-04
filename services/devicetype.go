package services

import (
	"errors"
	"fmt"
	"strings"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/devicetype"
	"github.com/sigurn/crc16"
	"github.com/sirupsen/logrus"
)

var (
	ErrHashDoesNotMatchType = errors.New("hash does not match a device type")
)

type DeviceTypeService struct {
	repository devicetype.DeviceTypeRepository

	// Service used when creating a device type.
	propertyService *PropertyService

	// Hashed device types.
	hashedDeviceTypes map[string]string
}

// Create a new DeviceTypeService.
func NewDeviceTypeService(repository devicetype.DeviceTypeRepository, propertyService *PropertyService) *DeviceTypeService {
	deviceTypeService := &DeviceTypeService{
		repository:      repository,
		propertyService: propertyService,
	}

	deviceTypeService.updateDeviceTypeHashes()

	return deviceTypeService
}

func (s *DeviceTypeService) Create(name string) (devicetype.DeviceType, error) {
	deviceType := devicetype.MakeDeviceType(name)

	deviceType, err := s.repository.Create(deviceType)
	if err != nil {
		return deviceType, err
	}

	s.updateDeviceTypeHashes()

	return deviceType, nil
}

func (s *DeviceTypeService) Find(deviceType devicetype.DeviceType) (devicetype.DeviceType, error) {
	return s.repository.Find(deviceType)
}

func (s *DeviceTypeService) GetByHash(deviceTypeHash string) (devicetype.DeviceType, error) {
	name, ok := s.hashedDeviceTypes[deviceTypeHash]
	if !ok {
		return devicetype.DeviceType{}, ErrHashDoesNotMatchType
	}

	return s.repository.Find(devicetype.DeviceType{Name: name})
}

func (s *DeviceTypeService) GetByID(id uint) (devicetype.DeviceType, error) {
	return s.repository.Find(devicetype.DeviceType{ID: id})
}

func (s *DeviceTypeService) GetByIDForDataSourceType(id uint) (interface{}, error) {
	return s.repository.Find(devicetype.DeviceType{ID: id})
}

func (s *DeviceTypeService) GetByName(name string) (devicetype.DeviceType, error) {
	return s.repository.Find(devicetype.DeviceType{Name: name})
}

func (s *DeviceTypeService) GetTableName() string {
	return "device_type"
}

// Update the map of hashes to device types.
func (s *DeviceTypeService) updateDeviceTypeHashes() {
	deviceTypes, err := s.repository.GetAll()
	if err != nil {
		logrus.Warn(err)
		return
	}

	names := make([]string, 0, len(deviceTypes))
	for _, deviceType := range deviceTypes {
		names = append(names, deviceType.Name)
	}
	s.hashedDeviceTypes = deviceTypeHashes(names)
}

// Prefix of device type names since 4-12-2026 (NFH: NeedForHeat), and the prefix they had before.
const (
	deviceTypePrefix       = "nfh-"
	legacyDeviceTypePrefix = "twomes-"
)

// deviceTypeHash is the device name prefix that firmware derives from its device type name: CRC-16/XMODEM in hex.
func deviceTypeHash(name string) string {
	return fmt.Sprintf("%X", crc16.Checksum([]byte(name), crc16.MakeTable(crc16.CRC16_XMODEM)))
}

// deviceTypeHashes maps the hash of each device type name to that name. A type renamed from twomes-… to nfh-… also
// keeps the hash of its old name, so devices with firmware from before the rename can still be provisioned; they
// get the renamed type. An exact name always wins over an old one.
func deviceTypeHashes(names []string) map[string]string {
	hashes := make(map[string]string)
	for _, name := range names {
		if rest, ok := strings.CutPrefix(name, deviceTypePrefix); ok {
			hashes[deviceTypeHash(legacyDeviceTypePrefix+rest)] = name
		}
	}
	for _, name := range names {
		hashes[deviceTypeHash(name)] = name
	}
	return hashes
}
