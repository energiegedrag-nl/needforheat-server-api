package repositories

import (
	"testing"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
)

func TestLegacyTokenRepository(t *testing.T) {
	db := testDB(t)
	must(t, db.AutoMigrate(&LegacyTokenModel{}))
	r := NewLegacyTokenRepository(db)
	for range 2 { // again: no error, no second row
		must(t, r.Record("aa", authorization.DeviceToken, 3))
	}
	for hash, want := range map[string]bool{"aa": true, "bb": false} {
		known, err := r.Known(hash)
		must(t, err)
		if known != want {
			t.Errorf("%s: known %v", hash, known)
		}
	}
	var count int64
	must(t, db.Model(&LegacyTokenModel{}).Count(&count).Error)
	if count != 1 {
		t.Errorf("%d rows", count)
	}
}
