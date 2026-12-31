package repositories

import (
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/authorization"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LegacyTokenModel is a token with an old signature (ES256) that was used while the server was learning them
// (docs/token-signatures.md). Only its hash: the token itself cannot be found from this table.
type LegacyTokenModel struct {
	Hash      string `gorm:"primaryKey;size:64"`
	Kind      string `gorm:"size:32;not null"`
	SubjectID uint   `gorm:"not null"` // the account, device or admin
	CreatedAt time.Time
}

func (LegacyTokenModel) TableName() string {
	return "legacy_token"
}

type LegacyTokenRepository struct {
	db *gorm.DB
}

func NewLegacyTokenRepository(db *gorm.DB) *LegacyTokenRepository {
	return &LegacyTokenRepository{db: db}
}

// Known tells whether the token with this hash was recorded.
func (r *LegacyTokenRepository) Known(hash string) (bool, error) {
	var count int64
	err := r.db.Model(&LegacyTokenModel{}).Where("hash = ?", hash).Count(&count).Error
	return count > 0, err
}

// Record keeps a hash; one that is there already stays as it is.
func (r *LegacyTokenRepository) Record(hash string, kind authorization.AuthKind, id uint) error {
	return r.db.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&LegacyTokenModel{Hash: hash, Kind: string(kind), SubjectID: id}).Error
}
