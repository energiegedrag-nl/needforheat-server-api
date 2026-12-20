// Package services exposes a services as entrypoints for business logic.
package services

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/internal/helpers"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/account"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/campaign"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/cloudfeed"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/cloudfeedstatus"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/cloudfeedtype"
	"github.com/sirupsen/logrus"
)

var (
	ErrTokenSigningMethodInvalid = errors.New("unexpected signing method")
	ErrTokenInvalid              = errors.New("token is invalid")
)

type AccountService struct {
	repository account.AccountRepository

	// Services used when activating an account.
	authService     *AuthorizationService
	appService      *AppService
	campaignService *CampaignService

	// Services used for getting cloud feed auth statuses.
	dataSourceTypeService *DataSourceTypeService
	cloudFeedService      *CloudFeedService

	// Regular expression used for pattern matching in a provisioning_url_template.
	activationTokenRegex *regexp.Regexp

	// Put a short code in new invitations instead of a JWT.
	invitationCodes bool
}

// Create a new AccountService
func NewAccountService(
	repository account.AccountRepository,
	authService *AuthorizationService,
	appService *AppService,
	campaignService *CampaignService,
	cloudFeedService *CloudFeedService,
	dataSourceTypeService *DataSourceTypeService,
) *AccountService {
	activationTokenRegex, err := regexp.Compile(`<account_activation_token>`)
	if err != nil {
		logrus.WithField("error", err).Fatal("account activation token regex did not compile")
	}

	return &AccountService{
		repository:            repository,
		authService:           authService,
		appService:            appService,
		campaignService:       campaignService,
		cloudFeedService:      cloudFeedService,
		dataSourceTypeService: dataSourceTypeService,
		activationTokenRegex:  activationTokenRegex,
	}
}

// UseInvitationCodes puts a short code in new invitations instead of a JWT. Both kinds are always accepted.
func (s *AccountService) UseInvitationCodes(use bool) {
	s.invitationCodes = use
}

// Create a new account.
func (s *AccountService) Create(campaign campaign.Campaign) (account.Account, error) {
	campaign, err := s.campaignService.Find(campaign)
	if err != nil {
		return account.Account{}, err
	}

	a := account.MakeAccount(campaign)
	a, err = s.repository.Create(a)

	if err != nil {
		return account.Account{}, err
	}

	return s.invite(a, campaign, s.invitationCodes, account.FirstInvitationValidity)
}

// invite adds a new invitation to the account: with a short code, or with a JWT.
func (s *AccountService) invite(a account.Account, c campaign.Campaign, withCode bool, validity time.Duration) (account.Account, error) {
	var err error
	if withCode {
		a.InvitationToken, err = account.NewInvitationCode()
		if err != nil {
			return account.Account{}, err
		}
		err = s.repository.CreateInvitation(account.Invitation{
			AccountID: a.ID,
			CodeHash:  account.HashInvitationCode(a.InvitationToken),
			ExpiresAt: time.Now().Add(validity),
		})
	} else {
		a.InvitationToken, err = s.authService.CreateToken(authorization.AccountActivationToken, a.ID, time.Now().UTC().Add(validity))
	}
	if err != nil {
		return account.Account{}, err
	}

	a.InvitationURL = s.activationTokenRegex.ReplaceAllString(c.App.ProvisioningURLTemplate, url.PathEscape(a.InvitationToken))
	return a, nil
}

// NewInvitation issues a new invitation, for example when a participant lost the first one. Earlier invitations that
// were not used stay valid.
//
// An account that is active already needs reinvite (a new phone, or the app installed again). The phone in use then
// keeps its access until the new invitation is used, or loses it at once with revokeNow (phone lost or stolen). The
// account keeps its measurements and its devices, which go on uploading with their own tokens.
func (s *AccountService) NewInvitation(id uint, reinvite, revokeNow bool) (account.Account, error) {
	a, err := s.repository.Find(account.Account{ID: id})
	if err != nil {
		return account.Account{}, err
	}
	active := a.ActivatedAt != nil
	if active && !reinvite {
		return account.Account{}, account.ErrAccountAlreadyActivated
	}

	c, err := s.campaignService.Find(campaign.Campaign{ID: a.Campaign.ID})
	if err != nil {
		return account.Account{}, err
	}

	if !active {
		return s.invite(a, c, s.invitationCodes, account.FirstInvitationValidity)
	}
	// Always with a code: a JWT cannot activate an account a second time.
	a, err = s.invite(a, c, true, account.ReinvitationValidity)
	if err == nil && revokeNow {
		err = s.repository.RevokeAccountTokens(id, time.Now())
	}
	if err != nil {
		return account.Account{}, err
	}
	return a, nil
}

// Invitation tells which account an invitation (a code or a JWT) is for and whether it can still be used. An
// invitation that is not valid gives [account.ErrInvitationUnknown].
func (s *AccountService) Invitation(token string) (account.InvitationInfo, error) {
	info, _, err := s.findInvitation(token)
	return info, err
}

// findInvitation also returns the hash of the code, empty for a JWT.
func (s *AccountService) findInvitation(token string) (account.InvitationInfo, string, error) {
	if code, ok := account.ParseInvitationCode(token); ok {
		invitation, err := s.repository.FindInvitation(account.HashInvitationCode(code))
		if err != nil {
			return account.InvitationInfo{}, "", err
		}
		info := account.InvitationInfo{AccountID: invitation.AccountID, State: invitation.State(time.Now())}
		return info, invitation.CodeHash, nil
	}

	auth, err := s.authService.ParseTokenToAuthorization(token)
	if err != nil || !auth.IsKind(authorization.AccountActivationToken) {
		return account.InvitationInfo{}, "", account.ErrInvitationUnknown
	}
	a, err := s.repository.Find(account.Account{ID: auth.ID})
	if err != nil {
		return account.InvitationInfo{}, "", err
	}
	info := account.InvitationInfo{AccountID: a.ID, State: account.InvitationOpen}
	if a.ActivatedAt != nil {
		info.State = account.InvitationUsed
	}
	return info, "", nil
}

// Activate an account with an invitation (a code or a JWT).
func (s *AccountService) Activate(token string) (account.Account, error) {
	info, codeHash, err := s.findInvitation(token)
	if err != nil {
		return account.Account{}, err
	}
	switch info.State {
	case account.InvitationUsed:
		return account.Account{}, account.ErrAccountAlreadyActivated
	case account.InvitationExpired:
		return account.Account{}, account.ErrInvitationExpired
	}

	// Find first: an account that does not exist (any more) must not use up the invitation.
	if _, err = s.repository.Find(account.Account{ID: info.AccountID}); err != nil {
		return account.Account{}, err
	}
	if err = s.repository.Activate(info.AccountID, codeHash, time.Now()); err != nil {
		return account.Account{}, err
	}
	a, err := s.repository.Find(account.Account{ID: info.AccountID})
	if err != nil {
		return account.Account{}, err
	}

	a.AuthorizationToken, err = s.authService.CreateToken(authorization.AccountToken, a.ID, time.Time{})
	if err != nil {
		return account.Account{}, err
	}
	return a, nil
}

// Get an account by ID.
func (s *AccountService) GetByID(id uint) (account.Account, error) {
	return s.repository.Find(account.Account{ID: id})
}

// Get cloud feed auth statuses.
func (s *AccountService) GetCloudFeedAuthStatuses(id uint) ([]cloudfeedstatus.CloudFeedStatus, error) {
	var cloudFeedAuthStatuses []cloudfeedstatus.CloudFeedStatus

	a, err := s.GetByID(id)
	if err != nil {
		return cloudFeedAuthStatuses, err
	}

	var cloudFeedTypes []cloudfeedtype.CloudFeedType
	for _, dataSourceType := range a.Campaign.DataSourceList.Items {
		item, _, err := s.dataSourceTypeService.GetSourceByIDAndTable(dataSourceType.ID, "cloud_feed_type")
		if err != nil {
			fmt.Printf("Error fetching source for ID %d: %v\n", dataSourceType.ID, err)
			continue
		}

		// Assert the retrieved source to the appropriate type (CloudFeedType)
		cloudFeedType, ok := item.(cloudfeedtype.CloudFeedType)
		if !ok {
			fmt.Printf("Unexpected type for source ID %d\n", dataSourceType.ID)
			continue
		}

		cloudFeedTypes = append(cloudFeedTypes, cloudFeedType)
	}

	for _, cloudFeed := range cloudFeedTypes {
		cloudFeedAuth, err := s.cloudFeedService.Find(cloudfeed.CloudFeed{AccountID: id, CloudFeedTypeID: cloudFeed.ID})
		if err != nil && !helpers.IsMySQLRecordNotFoundError(err) {
			return cloudFeedAuthStatuses, err
		}

		cloudFeedAuthStatuses = append(cloudFeedAuthStatuses, cloudfeedstatus.MakeCloudFeedStatus(cloudFeed, cloudFeedAuth))
	}

	return cloudFeedAuthStatuses, nil
}
