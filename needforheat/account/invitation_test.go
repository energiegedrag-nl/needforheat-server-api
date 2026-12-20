package account

import "testing"

func TestInvitationCode(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		code, err := NewInvitationCode()
		if err != nil {
			t.Fatal(err)
		}
		if parsed, ok := ParseInvitationCode(code); !ok || parsed != code || seen[code] {
			t.Fatalf("%q: parsed as %q, %v; seen before: %v", code, parsed, ok, seen[code])
		}
		seen[code] = true
	}
}

func TestParseInvitationCode(t *testing.T) {
	for _, text := range []string{"K7MQ4XRT9WDH2C01", "k7mq 4xrt 9wdh 2c01", "K7MQ-4XRT-9WDH-2COL", "k7mq4xrt9wdh2coi"} {
		if code, ok := ParseInvitationCode(text); !ok || code != "K7MQ4XRT9WDH2C01" {
			t.Errorf("%q: %q, %v", text, code, ok)
		}
	}
	for _, text := range []string{"", "K7MQ4XRT9WDH2C0", "K7MQ4XRT9WDH2C011", "K7MQ4XRT9WDH2CU1", "K7MQ4XRT.WDH2C01",
		"eyJhbGciOiJFUzI1NiJ9.eyJzdWIiOiI3In0.c2lnbmF0dXJl"} {
		if code, ok := ParseInvitationCode(text); ok {
			t.Errorf("%q accepted as %q", text, code)
		}
	}
}
