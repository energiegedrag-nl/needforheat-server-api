package services

import "testing"

func TestDeviceTypeHashesKeepOldName(t *testing.T) {
	hashes := deviceTypeHashes([]string{"nfh-p1-reader-firmware", "Generic-Test"})

	for _, name := range []string{"nfh-p1-reader-firmware", "twomes-p1-reader-firmware"} {
		if got := hashes[deviceTypeHash(name)]; got != "nfh-p1-reader-firmware" {
			t.Errorf("hash of %s: got %q, want nfh-p1-reader-firmware", name, got)
		}
	}
	if got := hashes[deviceTypeHash("Generic-Test")]; got != "Generic-Test" {
		t.Errorf("Generic-Test: got %q", got)
	}
	if len(hashes) != 3 {
		t.Errorf("got %d hashes, want 3", len(hashes))
	}
}

func TestDeviceTypeHashExactNameWins(t *testing.T) {
	// While both rows exist (before the migration), the old name keeps its own type.
	hashes := deviceTypeHashes([]string{"nfh-p1-reader-firmware", "twomes-p1-reader-firmware"})
	if got := hashes[deviceTypeHash("twomes-p1-reader-firmware")]; got != "twomes-p1-reader-firmware" {
		t.Errorf("got %q, want twomes-p1-reader-firmware", got)
	}
}

func TestDeviceTypeHashFormat(t *testing.T) {
	// CRC-16/XMODEM of "123456789" is 0x31C3 (check value).
	if got := deviceTypeHash("123456789"); got != "31C3" {
		t.Errorf("got %s, want 31C3", got)
	}
}
