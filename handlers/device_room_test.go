package handlers_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/handlers"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/device"
	"github.com/energiegedrag-nl/needforheat-server-api/repositories"
	"github.com/energiegedrag-nl/needforheat-server-api/services"
	"github.com/go-chi/chi/v5"
)

// Two devices of one type in one account, each in its own room; the history keeps the rooms before.
func TestDeviceRoom(t *testing.T) {
	s := newInvitationServer(t)
	noError(t, s.db.AutoMigrate(&repositories.PropertyModel{}, &repositories.UploadModel{}, &repositories.DeviceTypeModel{},
		&repositories.DeviceModel{}, &repositories.DeviceRoomModel{}, &repositories.DeviceOwnNameModel{}, &repositories.MeasurementModel{}))
	deviceType := repositories.DeviceTypeModel{Name: "room-test"}
	noError(t, s.db.Create(&deviceType).Error)
	account := repositories.AccountModel{CampaignModelID: s.campaign}
	noError(t, s.db.Omit("Campaign").Create(&account).Error)
	other := repositories.AccountModel{CampaignModelID: s.campaign}
	noError(t, s.db.Omit("Campaign").Create(&other).Error)
	var ids []uint
	for _, name := range []string{"776B-000001", "776B-000002"} {
		d := repositories.DeviceModel{Name: name, DeviceTypeModelID: deviceType.ID, AccountModelID: account.ID}
		noError(t, s.db.Omit("DeviceType").Create(&d).Error)
		ids = append(ids, d.ID)
	}

	repository := repositories.NewDeviceRepository(s.db)
	handler := handlers.NewDeviceHandler(services.NewDeviceService(repository, s.auth, nil, s.accounts, nil))
	auth := handlers.NewAuthorizationHandler(s.auth)
	r := chi.NewRouter()
	r.Method("PUT", "/device/{device_name}/room", auth.Middleware(authorization.AccountToken)(handler.SetRoom))
	r.Method("PUT", "/device/{device_name}/own_name", auth.Middleware(authorization.AccountToken)(handler.SetOwnName))
	r.Method("POST", "/device/info", auth.Middleware(authorization.DeviceToken)(handler.Info))

	call := func(method, path string, kind authorization.AuthKind, id uint, body string) (int, string) {
		t.Helper()
		token, err := s.auth.CreateToken(kind, id, time.Time{})
		noError(t, err)
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, request)
		return w.Code, w.Body.String()
	}
	put := func(name string, accountID uint, body string, want int) string {
		t.Helper()
		code, reply := call("PUT", "/device/"+name+"/room", authorization.AccountToken, accountID, body)
		if code != want {
			t.Fatalf("room %s of %s: %d %s, want %d", body, name, code, reply, want)
		}
		return reply
	}

	if reply := put("776B-000001", account.ID, `{"room":"living_room"}`, http.StatusOK); !strings.Contains(reply, `"room":"living_room"`) {
		t.Fatalf("reply without the room: %s", reply)
	}
	put("776B-000002", account.ID, `{"room":"bedroom"}`, http.StatusOK)
	put("776B-000002", account.ID, `{"room":"bedroom"}`, http.StatusOK) // the same again: no second line in the history
	put("776B-000002", account.ID, `{"room":"bedroom_2"}`, http.StatusOK)
	put("776B-000002", account.ID, `{"room":"emma"}`, http.StatusBadRequest)
	put("776B-000002", account.ID, `{}`, http.StatusBadRequest)
	put("776B-000002", other.ID, `{"room":"kitchen"}`, http.StatusForbidden)
	put("776B-000009", account.ID, `{"room":"kitchen"}`, http.StatusNotFound)

	// An update for another reason (an activation, an upload) keeps the room.
	stored, err := repository.Find(device.Device{ID: ids[1]})
	noError(t, err)
	_, err = repository.Update(stored)
	noError(t, err)

	devices, err := repository.GetAllByAccount(account.ID)
	noError(t, err)
	if len(devices) != 2 || devices[0].Room != "living_room" || devices[1].Room != "bedroom_2" {
		t.Fatalf("devices: %+v", devices)
	}
	var history []repositories.DeviceRoomModel
	noError(t, s.db.Where("device_id = ?", ids[1]).Order("id").Find(&history).Error)
	if len(history) != 2 || history[0].Room != "bedroom" || history[1].Room != "bedroom_2" {
		t.Fatalf("history: %+v", history)
	}

	code, reply := call("POST", "/device/info", authorization.DeviceToken, ids[1], `{}`)
	if code != http.StatusOK || !strings.Contains(reply, `"room_name":"Slaapkamer 2"`) {
		t.Fatalf("info: %d %s", code, reply)
	}
	uploads := services.NewUploadService(nil, repository, nil)
	if room, owner, err := uploads.RoomAndAccountOfDevice(ids[1]); err != nil || room != "Slaapkamer 2" || owner != account.ID {
		t.Fatalf("room for an upload: %q %d %v", room, owner, err)
	}
	put("776B-000002", account.ID, `{"room":""}`, http.StatusOK)
	if _, reply = call("POST", "/device/info", authorization.DeviceToken, ids[1], `{}`); !strings.Contains(reply, `"room_name":""`) {
		t.Fatalf("info without a room: %s", reply)
	}

	// An own name, next to the room.
	putName := func(name string, accountID uint, body string, want int) string {
		t.Helper()
		code, reply := call("PUT", "/device/"+name+"/own_name", authorization.AccountToken, accountID, body)
		if code != want {
			t.Fatalf("own name %s of %s: %d %s, want %d", body, name, code, reply, want)
		}
		return reply
	}
	if reply := putName("776B-000001", account.ID, `{"own_name":"  Zolder  links "}`, http.StatusOK); !strings.Contains(reply, `"own_name":"Zolder links"`) ||
		!strings.Contains(reply, `"room":"living_room"`) {
		t.Fatalf("reply without the own name: %s", reply)
	}
	putName("776B-000001", account.ID, `{"own_name":"Zolder links"}`, http.StatusOK) // the same: no second line
	putName("776B-000001", account.ID, `{"own_name":"123456789012345678901"}`, http.StatusBadRequest)
	putName("776B-000001", account.ID, `{"room":"kitchen"}`, http.StatusBadRequest)
	putName("776B-000001", other.ID, `{"own_name":"x"}`, http.StatusForbidden)
	putName("776B-000009", account.ID, `{"own_name":"x"}`, http.StatusNotFound)
	stored, err = repository.Find(device.Device{ID: ids[0]})
	noError(t, err)
	_, err = repository.Update(stored)
	noError(t, err)
	devices, err = repository.GetAllByAccount(account.ID)
	noError(t, err)
	if devices[0].OwnName != "Zolder links" || devices[1].OwnName != "" {
		t.Fatalf("own names: %+v", devices)
	}
	putName("776B-000001", account.ID, `{"own_name":""}`, http.StatusOK)
	var names []repositories.DeviceOwnNameModel
	noError(t, s.db.Where("device_id = ?", ids[0]).Order("id").Find(&names).Error)
	if len(names) != 2 || names[0].OwnName != "Zolder links" || names[1].OwnName != "" {
		t.Fatalf("history of own names: %+v", names)
	}
}
