package repositories

import (
	"errors"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/account"
	"gorm.io/gorm"
)

// Database representation of an [account.Invitation]. Times are Unix seconds.
type AccountInvitationModel struct {
	ID        uint   `gorm:"primaryKey"`
	AccountID uint   `gorm:"not null;index"`
	CodeHash  string `gorm:"size:64;not null;uniqueIndex"`
	CreatedAt int64  `gorm:"not null"`
	ExpiresAt int64  `gorm:"not null"`
	UsedAt    *int64
}

// Set the name of the table in the database.
func (AccountInvitationModel) TableName() string {
	return "account_invitation"
}

// CreateInvitation stores a new invitation.
func (r *AccountRepository) CreateInvitation(invitation account.Invitation) error {
	return r.db.Create(&AccountInvitationModel{
		AccountID: invitation.AccountID,
		CodeHash:  invitation.CodeHash,
		ExpiresAt: invitation.ExpiresAt.Unix(),
	}).Error
}

// FindInvitation finds an invitation by the hash of its code.
func (r *AccountRepository) FindInvitation(codeHash string) (account.Invitation, error) {
	var m AccountInvitationModel
	err := r.db.Where("code_hash = ?", codeHash).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return account.Invitation{}, account.ErrInvitationUnknown
	}
	if err != nil {
		return account.Invitation{}, err
	}
	return account.Invitation{
		AccountID: m.AccountID,
		CodeHash:  m.CodeHash,
		ExpiresAt: time.Unix(m.ExpiresAt, 0),
		Used:      m.UsedAt != nil,
	}, nil
}

// Activate activates an account and refuses the account tokens issued before now.
//
// With the hash of an invitation code, that code must still be open; the account may have been activated before and
// then keeps its activation time. Without one (an invitation with a JWT) the account must not have been activated.
// Either way all open codes of the account are used up, and of two simultaneous attempts only one succeeds: the other
// gets [account.ErrAccountAlreadyActivated].
func (r *AccountRepository) Activate(id uint, codeHash string, now time.Time) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		// First the account row: this locks it, so a second activation waits here until this one is done.
		row := tx.Model(&AccountModel{}).Where("id = ?", id)
		if err := row.Update("tokens_valid_from", now.Unix()).Error; err != nil {
			return err
		}

		first := tx.Model(&AccountModel{}).Where("id = ? AND activated_at IS NULL", id).
			Update("activated_at", needforheat.Time(now))
		if first.Error != nil {
			return first.Error
		}
		if codeHash == "" && first.RowsAffected == 0 {
			return account.ErrAccountAlreadyActivated
		}

		if codeHash != "" {
			used := tx.Model(&AccountInvitationModel{}).
				Where("account_id = ? AND code_hash = ? AND used_at IS NULL", id, codeHash).
				Update("used_at", now.Unix())
			if used.Error != nil {
				return used.Error
			}
			if used.RowsAffected == 0 {
				return account.ErrAccountAlreadyActivated
			}
		}
		return tx.Model(&AccountInvitationModel{}).Where("account_id = ? AND used_at IS NULL", id).
			Update("used_at", now.Unix()).Error
	})
}

// RevokeAccountTokens refuses all tokens of an account issued up to and including now. Its devices have their own.
func (r *AccountRepository) RevokeAccountTokens(id uint, now time.Time) error {
	return r.db.Model(&AccountModel{}).Where("id = ?", id).Update("tokens_valid_from", now.Unix()+1).Error
}

// AcceptsAccountToken tells whether a token issued at the given time still gives access to the account.
func (r *AccountRepository) AcceptsAccountToken(id uint, issuedAt time.Time) (bool, error) {
	var accounts []AccountModel
	if err := r.db.Select("id", "tokens_valid_from").Where("id = ?", id).Limit(1).Find(&accounts).Error; err != nil {
		return false, err
	}
	if len(accounts) == 0 || accounts[0].TokensValidFrom == nil {
		return true, nil // an unknown account is up to the route, as before
	}
	return issuedAt.Unix() >= *accounts[0].TokensValidFrom, nil
}
