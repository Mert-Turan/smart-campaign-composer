-- Belongs to the mock provider, which stands for an external company. The API and the
-- worker must never read or write this schema. They only have its HTTP interface.
CREATE SCHEMA provider;

CREATE TABLE provider.acceptances (
    idempotency_key text PRIMARY KEY,
    id              uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    channel         text NOT NULL,
    recipient       text NOT NULL,
    subject         text,
    body            text NOT NULL,
    accepted_at     timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- Every send request that arrived, including repeats, to verify rates and duplicates.
CREATE TABLE provider.requests (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    idempotency_key text NOT NULL,
    channel         text NOT NULL,
    received_at     timestamptz NOT NULL,
    outcome         text NOT NULL CHECK (outcome IN ('accepted', 'repeated', 'conflict'))
);
