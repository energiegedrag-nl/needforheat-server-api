package handlers_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/handlers"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/energiegedrag-nl/needforheat-server-api/repositories"
	"github.com/energiegedrag-nl/needforheat-server-api/services"
	"github.com/glebarez/sqlite"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

const (
	deviceName = "31C3-979798" // CRC-16/XMODEM of the device type name "123456789"
	secret     = "81985529216486895"
)

type server struct {
	t       *testing.T
	db      *gorm.DB
	http    http.Handler
	account [2]string // tokens of two participants
}

func newServer(t *testing.T) *server {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		NamingStrategy: schema.NamingStrategy{SingularTable: true},
	})
	check(t, err)
	sqlDB, err := db.DB()
	check(t, err)
	sqlDB.SetMaxOpenConns(1) // one in-memory database
	t.Cleanup(func() { sqlDB.Close() })
	check(t, db.AutoMigrate(&repositories.AppModel{}, &repositories.DataSourceListModel{}, &repositories.CampaignModel{},
		&repositories.DataSourceTypeModel{}, &repositories.AccountModel{}, &repositories.PropertyModel{},
		&repositories.UploadModel{}, &repositories.DeviceTypeModel{}, &repositories.DeviceModel{},
		&repositories.MeasurementModel{}))

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(t, err)
	auth, err := services.NewAuthorizationService(key)
	check(t, err)

	s := &server{t: t, db: db}
	check(t, db.Create(&repositories.DeviceTypeModel{Name: "123456789"}).Error)
	for i := range s.account {
		a := repositories.AccountModel{}
		check(t, db.Omit("Campaign").Create(&a).Error)
		s.account[i], err = auth.CreateToken(authorization.AccountToken, a.ID, time.Time{})
		check(t, err)
	}

	deviceRepo := repositories.NewDeviceRepository(db)
	properties := services.NewPropertyService(repositories.NewPropertyRepository(db))
	uploads := services.NewUploadService(repositories.NewUploadRepository(db), deviceRepo, properties)
	accounts := services.NewAccountService(repositories.NewAccountRepository(db), auth, nil, nil, nil, nil)
	devices := handlers.NewDeviceHandler(services.NewDeviceService(deviceRepo, auth,
		services.NewDeviceTypeService(repositories.NewDeviceTypeRepository(db), properties), accounts, uploads))
	upload := handlers.NewUploadHandler(uploads, time.UTC)
	authHandler := handlers.NewAuthorizationHandler(auth)
	authHandler.CheckDeviceTokens(deviceRepo)
	accountAuth := authHandler.Middleware(authorization.AccountToken)

	r := chi.NewRouter()
	r.Method("POST", "/device", accountAuth(devices.Create))
	r.Method("POST", "/device/activate", handlers.Handler(devices.Activate))
	r.Method("PUT", "/device/{device_name}/activation_secret", accountAuth(devices.RenewActivationSecret))
	r.Method("POST", "/upload", authHandler.DoubleMiddleware(authorization.DeviceToken, authorization.AccountToken)(upload.Create))
	s.http = r
	return s
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (s *server) do(want int, method, path, token, body string) string {
	s.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.http.ServeHTTP(w, r)
	if w.Code != want {
		s.t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body)
	}
	return w.Body.String()
}

func (s *server) create(extra string) {
	s.t.Helper()
	s.do(200, "POST", "/device", s.account[0], `{"name":"`+deviceName+`","activation_secret":"`+secret+`"`+extra+`}`)
}

func (s *server) activate(want int, secret string) string {
	s.t.Helper()
	var d struct {
		Token string `json:"authorization_token"`
	}
	body := s.do(want, "POST", "/device/activate", secret, `{"name":"`+deviceName+`"}`)
	if want == 200 {
		check(s.t, json.Unmarshal([]byte(body), &d))
		if d.Token == "" {
			s.t.Fatal("no token")
		}
	}
	return d.Token
}

func (s *server) set(column string, value time.Time) {
	s.t.Helper()
	check(s.t, s.db.Model(&repositories.DeviceModel{}).Where("name = ?", deviceName).Update(column, value).Error)
}

func (s *server) upload(token string) {
	s.t.Helper()
	s.uploadWant(200, token)
}

func (s *server) uploadWant(want int, token string) {
	s.t.Helper()
	s.do(want, "POST", "/upload", token, `{"device_time":1797700000,"measurements":[{"property":{"name":"heartbeat"},"time":1797700000,"value":"1"}]}`)
}

func (s *server) renew(want, account int, secret string) {
	s.t.Helper()
	s.do(want, "PUT", "/device/"+deviceName+"/activation_secret", s.account[account], `{"activation_secret":"`+secret+`"}`)
}

func TestSingleUseSecretExpiresWithFirstUpload(t *testing.T) {
	s := newServer(t)
	s.create(`,"single_use_secret":true`)
	s.activate(200, secret)
	token := s.activate(200, secret) // the first answer got lost: the device tries again
	s.upload(token)
	s.activate(403, secret) // somebody with a photo of the QR code
	s.upload(token)         // the device itself goes on
}

func TestPairingAgainAfterWifiReset(t *testing.T) {
	s := newServer(t)
	s.create(`,"single_use_secret":true`)
	old := s.activate(200, secret)
	s.upload(old)

	// The app scans the same code again; until the device activates, it may still upload with its old token.
	s.renew(204, 0, secret)
	s.upload(old)
	var d repositories.DeviceModel
	check(t, s.db.First(&d).Error)
	if d.ActivatedAt == nil {
		t.Fatal("the app would show the device as not paired")
	}
	s.upload(s.activate(200, secret))
	s.activate(403, secret)

	// Firmware with a new code each time it is switched on.
	s.renew(204, 0, "42")
	s.activate(403, secret)
	s.upload(s.activate(200, "42"))
	s.activate(403, "42")
}

// A pairing that never finished, e.g. with a wrong Wi-Fi password, must not leave a usable secret behind.
func TestUnusedSecretExpires(t *testing.T) {
	s := newServer(t)
	s.create(`,"single_use_secret":true`)
	s.set("secret_valid_until", time.Now().Add(-2*time.Second))
	s.activate(403, secret)
	s.renew(204, 0, secret)
	s.activate(200, secret)
	s.set("secret_valid_until", time.Now().Add(-2*time.Second))
	s.activate(403, secret)
}

// Whoever activated with a photo of the QR code is out once the participant pairs the device again.
func TestActivationEndsEarlierTokens(t *testing.T) {
	s := newServer(t)
	s.create(`,"single_use_secret":true`)
	stranger := s.activate(200, secret)
	s.upload(stranger)
	s.renew(204, 0, secret)
	s.upload(stranger) // until the device activates

	time.Sleep(1100 * time.Millisecond) // tokens have whole seconds
	token := s.activate(200, secret)
	s.uploadWant(401, stranger)
	s.upload(token)
	s.renew(204, 0, secret)
	s.uploadWant(401, stranger) // renewing does not bring it back
	s.upload(token)
}

// Without single-use secrets anyone with a photo could activate and so cut off the real device.
func TestActivationKeepsTokensOfOlderApp(t *testing.T) {
	s := newServer(t)
	s.create("")
	token := s.activate(200, secret)
	time.Sleep(1100 * time.Millisecond)
	s.activate(200, secret)
	s.upload(token)
}

// Apps that do not know single-use secrets do not renew them: for their devices nothing changes.
func TestSecretOfOlderAppStaysValid(t *testing.T) {
	s := newServer(t)
	s.create("")
	s.upload(s.activate(200, secret))
	s.upload(s.activate(200, secret))
	s.renew(204, 0, secret) // the first time with a new app
	s.upload(s.activate(200, secret))
	s.activate(403, secret)
}

func TestRenewOnlyOwnDevice(t *testing.T) {
	s := newServer(t)
	s.renew(404, 0, "42")
	s.create(`,"single_use_secret":true`)
	s.renew(403, 1, "42")
	s.renew(400, 0, "")
	s.renew(400, 0, strings.Repeat("1", 73))
	token := s.activate(200, secret)
	s.do(401, "PUT", "/device/"+deviceName+"/activation_secret", token, `{"activation_secret":"42"}`) // a device token
	s.activate(403, "42")
}
