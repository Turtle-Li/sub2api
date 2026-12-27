package testutil

import (
	"database/sql"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// AdminBalanceRepositories binds the real transaction participants to one test database.
func AdminBalanceRepositories(client *dbent.Client, db *sql.DB) (service.UserRepository, service.RedeemCodeRepository, service.IdempotencyRepository) {
	return repository.NewUserRepository(client, db), repository.NewRedeemCodeRepository(client), repository.NewIdempotencyRepository(client, db)
}
