package device

import "testing"

func TestRoomName(t *testing.T) {
	for room, want := range map[string]string{
		"living_room": "Woonkamer", "bedroom": "Slaapkamer", "bedroom_2": "Slaapkamer 2", "utility_room_9": "Bijkeuken 9",
	} {
		if got, ok := RoomName(room); !ok || got != want {
			t.Errorf("RoomName(%q) = %q, %v; want %q", room, got, ok, want)
		}
	}
	for _, room := range []string{"", "Bedroom", "bedroom_1", "bedroom_10", "bedroom_", "_2", "emma", "bedroom 2"} {
		if got, ok := RoomName(room); ok {
			t.Errorf("RoomName(%q) = %q, want unknown", room, got)
		}
	}
}
