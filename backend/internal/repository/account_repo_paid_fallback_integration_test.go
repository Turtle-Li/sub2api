//go:build integration

package repository

import "testing"

func TestAccountRepoOrdinaryPaidFallbackCandidatesPostgres(t *testing.T) {
	assertPaidFallbackCandidateProjection(t, testEntTx(t).Client())
}
