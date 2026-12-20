package account

import "time"

// An AccountRepository can load, store and delete accounts.
type AccountRepository interface {
	Find(account Account) (Account, error)
	GetAll() ([]Account, error)
	Create(Account) (Account, error)
	Update(Account) (Account, error)
	Delete(Account) error

	CreateInvitation(Invitation) error
	FindInvitation(codeHash string) (Invitation, error)
	Activate(id uint, codeHash string, now time.Time) error
	RevokeAccountTokens(id uint, now time.Time) error
}
