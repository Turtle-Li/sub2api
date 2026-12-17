CREATE UNIQUE INDEX IF NOT EXISTS idx_director_wallet_ledger_identity ON api_keys(user_id,group_id)
    WHERE deleted_at IS NULL AND key LIKE 'director-ledger:%';
