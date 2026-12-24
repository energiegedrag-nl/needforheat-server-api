package device

import (
	"errors"
	"regexp"
)

// ErrUnknownRoom is returned for a room that is not in the list below.
var ErrUnknownRoom = errors.New("unknown room")

// roomNames are the rooms a participant can choose for a device, with the name shown on its screen (Dutch, like all
// texts of the devices). The app has the names in its own languages. A fixed list, no free text: people would type
// names ("Emma's room"), which do not belong in the research data.
var roomNames = map[string]string{
	"living_room":  "Woonkamer",
	"kitchen":      "Keuken",
	"bedroom":      "Slaapkamer",
	"study":        "Werkkamer",
	"kids_room":    "Kinderkamer",
	"dining_room":  "Eetkamer",
	"bathroom":     "Badkamer",
	"hallway":      "Hal",
	"landing":      "Overloop",
	"attic":        "Zolder",
	"utility_room": "Bijkeuken",
	"garage":       "Garage",
	"other":        "Andere ruimte",
}

// A second room of the same kind has a number: bedroom_2.
var roomPattern = regexp.MustCompile(`^([a-z_]*[a-z])(?:_([2-9]))?$`)

// RoomName is the name of a room for the screen of a device ("bedroom_2": "Slaapkamer 2"); false when it is not a
// known room.
func RoomName(room string) (string, bool) {
	parts := roomPattern.FindStringSubmatch(room)
	if parts == nil {
		return "", false
	}
	name, ok := roomNames[parts[1]]
	if ok && parts[2] != "" {
		name += " " + parts[2]
	}
	return name, ok
}
