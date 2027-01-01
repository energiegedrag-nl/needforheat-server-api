package handlers_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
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

const linkStart = "https://energiegedrag.nl/nfh/activate?prod_token="

type invitationServer struct {
	t        *testing.T
	db       *gorm.DB
	http     http.Handler
	accounts *services.AccountService
	auth     *services.AuthorizationService
	campaign uint
}

// invitationDB is an empty SQLite database, or the MariaDB of NFH_TEST_DSN (CI), as on a real server.
func invitationDB(t *testing.T) *gorm.DB {
	t.Helper()
	if dsn := os.Getenv("NFH_TEST_DSN"); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		db, err := repositories.NewDatabaseConnectionAndMigrate(ctx, dsn)
		noError(t, err)
		sqlDB, err := db.DB()
		noError(t, err)
		t.Cleanup(func() { sqlDB.Close() })
		return db
	}

	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{
		Logger:         logger.Default.LogMode(logger.Silent),
		NamingStrategy: schema.NamingStrategy{SingularTable: true},
	})
	noError(t, err)
	sqlDB, err := db.DB()
	noError(t, err)
	sqlDB.SetMaxOpenConns(1) // one in-memory database
	t.Cleanup(func() { sqlDB.Close() })
	noError(t, db.AutoMigrate(&repositories.AppModel{}, &repositories.DataSourceListModel{}, &repositories.CampaignModel{},
		&repositories.DataSourceTypeModel{}, &repositories.AccountModel{}, &repositories.AccountInvitationModel{},
		&repositories.DataSourceListItems{}))
	return db
}

func newInvitationServer(t *testing.T) *invitationServer {
	t.Helper()
	db := invitationDB(t)
	name := fmt.Sprintf("%s %d", t.Name(), time.Now().UnixNano())

	app := repositories.AppModel{Name: name, ProvisioningURLTemplate: linkStart + "<account_activation_token>"}
	noError(t, db.Create(&app).Error)
	list := repositories.DataSourceListModel{Name: name}
	noError(t, db.Create(&list).Error)
	campaign := repositories.CampaignModel{Name: name, AppModelID: app.ID, InfoURL: name, DataSourceListID: list.ID}
	noError(t, db.Omit("App").Create(&campaign).Error)

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	noError(t, err)
	auth, err := services.NewAuthorizationService(key, []byte("0123456789abcdef0123456789abcdef"))
	noError(t, err)
	repository := repositories.NewAccountRepository(db)
	campaigns := services.NewCampaignService(repositories.NewCampaignRepository(db), nil, nil)
	accounts := services.NewAccountService(repository, auth, nil, campaigns, nil, nil)
	accounts.UseInvitationCodes(true)

	authHandler := handlers.NewAuthorizationHandler(auth)
	authHandler.CheckAccountTokens(repository)
	accountHandler := handlers.NewAccountHandler(accounts)
	cockpit := handlers.NewCockpitHandler(repositories.NewCockpitRepository(db), accounts)

	r := chi.NewRouter()
	r.Method("POST", "/account/activate", handlers.Handler(accountHandler.Activate))
	r.Method("GET", "/account/invitation", handlers.Handler(accountHandler.Invitation))
	r.Method("GET", "/account/{account_id}", authHandler.Middleware(authorization.AccountToken)(accountHandler.GetAccountByID))
	r.Method("POST", "/upload", authHandler.DoubleMiddleware(authorization.DeviceToken, authorization.AccountToken)(
		func(http.ResponseWriter, *http.Request) error { return nil }))
	r.Method("POST", "/admin/campaigns/{campaign_id}/accounts", handlers.Handler(cockpit.CreateAccounts))
	r.Method("POST", "/admin/accounts/{account_id}/invitation", handlers.Handler(cockpit.NewInvitation))
	return &invitationServer{t: t, db: db, http: r, accounts: accounts, auth: auth, campaign: campaign.ID}
}

func noError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (s *invitationServer) request(method, path, token, body string) (int, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.http.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func (s *invitationServer) do(want int, method, path, token, body string) string {
	s.t.Helper()
	code, answer := s.request(method, path, token, body)
	if code != want {
		s.t.Fatalf("%s %s: got %d, want %d: %s", method, path, code, want, answer)
	}
	return answer
}

type invited struct {
	AccountID     uint   `json:"account_id"`
	InvitationURL string `json:"invitation_url"`
}

func (i invited) token() string { return strings.TrimPrefix(i.InvitationURL, linkStart) }

// invite creates a participant.
func (s *invitationServer) invite() invited {
	s.t.Helper()
	var list []invited
	answer := s.do(200, "POST", fmt.Sprintf("/admin/campaigns/%d/accounts", s.campaign), "", `{"count":1}`)
	noError(s.t, json.Unmarshal([]byte(answer), &list))
	return list[0]
}

func (s *invitationServer) inviteAgain(want int, id uint, body string) invited {
	s.t.Helper()
	var i invited
	answer := s.do(want, "POST", fmt.Sprintf("/admin/accounts/%d/invitation", id), "", body)
	if want == 200 {
		noError(s.t, json.Unmarshal([]byte(answer), &i))
	}
	return i
}

// activate returns the account token.
func (s *invitationServer) activate(invitation string) string {
	s.t.Helper()
	var a struct {
		Token string `json:"authorization_token"`
	}
	noError(s.t, json.Unmarshal([]byte(s.do(200, "POST", "/account/activate", invitation, "{}")), &a))
	if a.Token == "" {
		s.t.Fatal("no token")
	}
	return a.Token
}

func (s *invitationServer) state(invitation string, id uint, want string) {
	s.t.Helper()
	got := strings.TrimSpace(s.do(200, "GET", "/account/invitation", invitation, ""))
	if got != fmt.Sprintf(`{"account_id":%d,"state":"%s"}`, id, want) {
		s.t.Fatalf("invitation: %s, want state %s of account %d", got, want, id)
	}
}

func (s *invitationServer) access(want int, token string, id uint) {
	s.t.Helper()
	s.do(want, "GET", fmt.Sprintf("/account/%d", id), token, "")
	s.do(want, "POST", "/upload", token, "")
}

func (s *invitationServer) activatedAt(id uint) int64 {
	s.t.Helper()
	var a repositories.AccountModel
	noError(s.t, s.db.First(&a, id).Error)
	if a.ActivatedAt == nil {
		return 0
	}
	return a.ActivatedAt.Unix()
}

// nextSecond waits until tokens get a later time: they count in whole seconds.
func nextSecond() { time.Sleep(1100 * time.Millisecond) }

func TestInvitationCodeWorksOnce(t *testing.T) {
	s := newInvitationServer(t)
	i := s.invite()
	code := i.token()
	if len(code) != 16 || len(i.InvitationURL) != 65 {
		t.Fatalf("link %q", i.InvitationURL)
	}
	var stored repositories.AccountInvitationModel
	noError(t, s.db.Where("account_id = ?", i.AccountID).First(&stored).Error)
	if stored.CodeHash == code || len(stored.CodeHash) != 64 || stored.CreatedAt == 0 {
		t.Fatalf("stored: %+v", stored)
	}

	other := s.inviteAgain(200, i.AccountID, "") // not activated yet: the first link stays valid
	s.state(code, i.AccountID, "open")
	s.state(strings.ToLower(code[:4]+"-"+code[4:]), i.AccountID, "open") // typed by hand
	token := s.activate(code)
	s.access(200, token, i.AccountID)

	for _, used := range []string{code, other.token()} {
		s.state(used, i.AccountID, "used")
		if answer := s.do(400, "POST", "/account/activate", used, "{}"); !strings.Contains(answer, "already activated") {
			t.Fatal(answer) // installed apps look for these words
		}
	}
	s.access(200, token, i.AccountID)
}

func TestInvitationRefused(t *testing.T) {
	s := newInvitationServer(t)
	i := s.invite()
	account := s.activate(s.invite().token())
	for _, token := range []string{"", "ABCDEFGH12345678", "nonsense", account} {
		s.do(401, "POST", "/account/activate", token, "{}")
		s.do(401, "GET", "/account/invitation", token, "")
	}

	noError(t, s.db.Model(&repositories.AccountInvitationModel{}).Where("account_id = ?", i.AccountID).
		Update("expires_at", time.Now().Unix()-1).Error)
	s.state(i.token(), i.AccountID, "expired")
	s.do(400, "POST", "/account/activate", i.token(), "{}")
	if s.activatedAt(i.AccountID) != 0 {
		t.Fatal("activated with an expired invitation")
	}
}

func TestInvitationJWT(t *testing.T) {
	s := newInvitationServer(t)
	s.accounts.UseInvitationCodes(false)
	i := s.invite()
	jwt := i.token()
	if len(jwt) < 200 {
		t.Fatalf("no JWT: %q", jwt)
	}
	s.state(jwt, i.AccountID, "open")
	s.access(200, s.activate(jwt), i.AccountID)
	s.state(jwt, i.AccountID, "used")

	// Inviting again uses a code, also while codes are off, and does not bring the old link back to life.
	again := s.inviteAgain(200, i.AccountID, `{"reinvite":true,"revoke_now":true}`)
	if len(again.token()) != 16 {
		t.Fatalf("no code: %q", again.token())
	}
	s.do(400, "POST", "/account/activate", jwt, "{}")
	s.activate(again.token())
	s.do(400, "POST", "/account/activate", jwt, "{}")
}

func TestInviteAgain(t *testing.T) {
	s := newInvitationServer(t)
	i := s.invite()
	oldPhone := s.activate(i.token())
	since := s.activatedAt(i.AccountID)
	device, err := s.auth.CreateToken(authorization.DeviceToken, i.AccountID, time.Time{}) // same number, other kind
	noError(t, err)
	neighbour := s.invite()
	neighbourPhone := s.activate(neighbour.token())

	s.inviteAgain(409, i.AccountID, "")
	s.inviteAgain(409, i.AccountID, `{"revoke_now":true}`)
	s.inviteAgain(400, i.AccountID, "{")
	s.access(200, oldPhone, i.AccountID)

	nextSecond()
	again := s.inviteAgain(200, i.AccountID, `{"reinvite":true}`)
	s.state(again.token(), i.AccountID, "open")
	s.access(200, oldPhone, i.AccountID) // until the new invitation is used
	newPhone := s.activate(again.token())
	s.access(401, oldPhone, i.AccountID)
	s.access(200, newPhone, i.AccountID)

	lost := s.inviteAgain(200, i.AccountID, `{"reinvite":true,"revoke_now":true}`)
	s.access(401, newPhone, i.AccountID) // at once
	nextSecond()
	s.access(200, s.activate(lost.token()), i.AccountID)

	s.do(200, "POST", "/upload", device, "")
	s.access(200, neighbourPhone, neighbour.AccountID)
	if s.activatedAt(i.AccountID) != since {
		t.Fatal("active since changed")
	}

	var open repositories.AccountInvitationModel
	s.inviteAgain(200, i.AccountID, `{"reinvite":true}`)
	noError(t, s.db.Where("account_id = ? AND used_at IS NULL", i.AccountID).First(&open).Error)
	if days := float64(open.ExpiresAt-open.CreatedAt) / (24 * 3600); days < 13.99 || days > 14.01 {
		t.Fatalf("valid for %d s", open.ExpiresAt-open.CreatedAt)
	}
}

func TestInvitationsUsedAtTheSameTime(t *testing.T) {
	s := newInvitationServer(t)
	i := s.invite()
	codes := []string{i.token(), s.inviteAgain(200, i.AccountID, "").token()}

	const phones = 8
	results := make([]int, phones)
	var wg sync.WaitGroup
	for n := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[n], _ = s.request("POST", "/account/activate", codes[n%2], "{}")
		}()
	}
	wg.Wait()

	succeeded := 0
	for _, code := range results {
		if code == 200 {
			succeeded++
		} else if code != 400 {
			t.Errorf("unexpected answer: %d", code)
		}
	}
	if succeeded != 1 {
		t.Fatalf("%d phones activated the account: %v", succeeded, results)
	}
}
