-- One pause per channel, shared by all workers. trouble counts bad answers in a row:
-- from three on, only one request at a time may test whether the provider is back.
ALTER TABLE channel_pacing
    ADD COLUMN paused_until timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN trouble      integer NOT NULL DEFAULT 0;

ALTER TABLE deliveries
    -- attempts counts every request. Only unclear answers use up retries.
    ADD COLUMN retries_used  integer NOT NULL DEFAULT 0,
    ADD COLUMN lookups       integer NOT NULL DEFAULT 0, -- failed ones since the latest request
    ADD COLUMN sending_until timestamptz; -- set while a request may be open
CREATE INDEX deliveries_sending ON deliveries (channel) WHERE sending_until IS NOT NULL;

-- The mock provider now stores a request when it arrives and its outcome afterwards.
ALTER TABLE provider.requests
    DROP CONSTRAINT requests_outcome_check,
    ALTER COLUMN outcome DROP NOT NULL,
    ALTER COLUMN idempotency_key DROP NOT NULL,
    ALTER COLUMN channel DROP NOT NULL,
    ADD COLUMN status smallint;
COMMENT ON TABLE provider.requests IS
    'Every send request that reached the provider, also refused and repeated ones. Rows from before migration 5 cover only accepted, repeated and conflicting requests.';
COMMENT ON COLUMN provider.requests.outcome IS 'NULL until the request was processed';
COMMENT ON COLUMN provider.requests.status IS 'The HTTP status, NULL if no response was sent';
