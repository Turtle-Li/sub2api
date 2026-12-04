CREATE TABLE ext_internal_nonces (
    service varchar(64) NOT NULL,
    nonce varchar(128) NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (service, nonce)
);
CREATE INDEX idx_ext_internal_nonces_expires_at ON ext_internal_nonces (expires_at);

CREATE TABLE ext_outbox_jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind varchar(64) NOT NULL,
    operation_key varchar(128) NOT NULL,
    user_id bigint NOT NULL,
    payload jsonb NOT NULL,
    status varchar(24) NOT NULL DEFAULT 'pending' CHECK (status IN
        ('pending', 'committed', 'business_rejected', 'dead_letter', 'dead_letter_expired', 'compensated')),
    attempt_count int NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    retry_started_at timestamptz NOT NULL DEFAULT now(),
    owner_token text,
    lease_until timestamptz,
    last_http_status int NOT NULL DEFAULT 0,
    last_error_code varchar(128) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ext_outbox_jobs_key UNIQUE (kind,operation_key),
    CONSTRAINT ext_outbox_jobs_lease_pair CHECK ((owner_token IS NULL) = (lease_until IS NULL)),
    CONSTRAINT ext_outbox_jobs_terminal_lease CHECK (status = 'pending' OR owner_token IS NULL)
);
CREATE INDEX idx_ext_outbox_jobs_pending ON ext_outbox_jobs (next_attempt_at,id) WHERE status='pending';
CREATE INDEX idx_ext_outbox_jobs_age ON ext_outbox_jobs (kind,created_at) WHERE status='pending';
CREATE INDEX idx_ext_outbox_jobs_retry_age ON ext_outbox_jobs (retry_started_at) WHERE status='pending';
