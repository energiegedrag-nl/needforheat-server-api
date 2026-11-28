package devicetype

// A DeviceType contains information about a group of devices with the same functionality.
type DeviceType struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
	// InfoURL is only filled in the reply to a device activation and to POST /device/info: the information page of
	// the campaign of the device's account (campaign.InfoPage). Not stored with the device type.
	InfoURL string `json:"info_url,omitempty"`
}

// Create a new DeviceType.
func MakeDeviceType(name string) DeviceType {
	return DeviceType{
		Name: name,
	}
}
