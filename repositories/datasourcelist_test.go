package repositories

import (
	"testing"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/cockpit"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/datasourcelist"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/datasourcetype"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/upload"
)

// A campaign that asks for two devices of one type: that type is in its list twice.
func TestDeviceTypeTwiceInList(t *testing.T) {
	db := testDB(t)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	app := AppModel{Name: "NeedForHeat"}
	must(t, db.Create(&app).Error)
	room := DeviceTypeModel{Name: "Room-Module"}
	must(t, db.Create(&room).Error)
	meter := DeviceTypeModel{Name: "P1-Reader"}
	must(t, db.Create(&meter).Error)
	dsRoom := DataSourceTypeModel{TypeInstanceID: room.ID, TypeInstanceType: "device_type", NotificationThreshold: "PT12H"}
	must(t, db.Create(&dsRoom).Error)
	dsMeter := DataSourceTypeModel{TypeInstanceID: meter.ID, TypeInstanceType: "device_type", NotificationThreshold: "PT12H"}
	must(t, db.Create(&dsMeter).Error)

	lists := NewDataSourceListRepository(db)
	created, err := lists.Create(datasourcelist.DataSourceList{Name: "two rooms", Items: []datasourcetype.DataSourceType{
		{ID: dsRoom.ID, Order: 1}, {ID: dsMeter.ID}, {ID: dsRoom.ID, Order: 2},
	}})
	must(t, err)
	found, err := lists.Find(datasourcelist.DataSourceList{ID: created.ID})
	must(t, err)
	for _, list := range []datasourcelist.DataSourceList{created, found} {
		if len(list.Items) != 3 {
			t.Fatalf("items: %+v", list.Items)
		}
		for i, want := range []struct{ id, order uint }{{dsRoom.ID, 1}, {dsMeter.ID, 3}, {dsRoom.ID, 2}} {
			if got := list.Items[i]; got.ID != want.id || got.Order != want.order {
				t.Errorf("item %d: type %d order %d, want %+v", i, got.ID, got.Order, want)
			}
		}
	}

	campaign := CampaignModel{Name: "Two rooms", AppModelID: app.ID, DataSourceListID: created.ID}
	must(t, db.Omit("App").Create(&campaign).Error)
	account := AccountModel{CampaignModelID: campaign.ID, ActivatedAt: ntime(now.Add(-24 * time.Hour))}
	must(t, db.Omit("Campaign").Create(&account).Error)
	add := func(name string, hoursAgo int) {
		d := DeviceModel{Name: name, DeviceTypeModelID: room.ID, AccountModelID: account.ID, ActivatedAt: ntime(now.Add(-20 * time.Hour))}
		must(t, db.Omit("DeviceType").Create(&d).Error)
		if hoursAgo > 0 {
			must(t, db.Create(&UploadModel{InstanceID: d.ID, InstanceType: upload.Device,
				ServerTime: needforheat.Time(now.Add(-time.Duration(hoursAgo) * time.Hour))}).Error)
		}
	}
	// The room columns are the first two: order 1 and 2.
	check := func(first, second, firstState, secondState string) {
		t.Helper()
		status, err := NewCockpitRepository(db).CampaignStatus(campaign.ID, now)
		must(t, err)
		s := status.Accounts[0].Sources
		if len(s) != 3 || s[0].Instance != first || s[1].Instance != second || s[0].State != firstState || s[1].State != secondState {
			t.Errorf("want %q %s, %q %s; got %+v", first, firstState, second, secondState, s)
		}
	}

	add("AAAA-000001", 2)
	check("AAAA-000001", "", cockpit.SourceOK, cockpit.SourceMissing)
	add("AAAA-000002", 1)
	check("AAAA-000001", "AAAA-000002", cockpit.SourceOK, cockpit.SourceOK)
	add("AAAA-000003", 1) // replaces the first, which uploaded longest ago
	check("AAAA-000002", "AAAA-000003", cockpit.SourceOK, cockpit.SourceOK)
}
