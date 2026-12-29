-- The campaign state is derived, never stored: a draft has no approval, and an
-- approved campaign is as far as its deliveries are.
ALTER TABLE campaigns
    ADD COLUMN matched_customers integer,
    -- Counts replacements of the recipient snapshot. Approval names the one it reviewed.
    ADD COLUMN audience_version  integer NOT NULL DEFAULT 1,
    ADD COLUMN approved_revision integer,
    ADD COLUMN approved_at       timestamptz;

-- Earlier previews did not store this count. Reachable people are its lower bound.
UPDATE campaigns SET matched_customers =
    (SELECT count(*) FROM campaign_recipients WHERE campaign_id = campaigns.id);

ALTER TABLE campaigns
    ALTER COLUMN matched_customers SET NOT NULL,
    ADD CHECK ((approved_revision IS NULL) = (approved_at IS NULL)),
    ADD FOREIGN KEY (id, approved_revision) REFERENCES content_revisions (campaign_id, revision);

-- One row per person and channel, created with the approval. Text never changes
-- afterwards. The key to recipients also keeps an approved snapshot from being replaced.
CREATE TABLE deliveries (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(), -- also the provider's idempotency key
    campaign_id  uuid NOT NULL REFERENCES campaigns,
    customer_id  bigint NOT NULL,
    channel      text NOT NULL CHECK (channel IN ('sms', 'email')),
    variant      text NOT NULL CHECK (variant IN ('personalized', 'neutral_missing_name', 'neutral_too_long')),
    subject      text CHECK (char_length(subject) <= 80),
    body         text NOT NULL CHECK (channel <> 'sms' OR char_length(body) <= 160),
    created_at   timestamptz NOT NULL DEFAULT now(),

    status       text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'skipped', 'failed', 'unknown')),
    reason       text, -- why it was skipped, failed or stayed unknown
    attempts     integer NOT NULL DEFAULT 0,
    attempted_at timestamptz, -- just before the latest request
    uncertain    boolean NOT NULL DEFAULT false, -- an earlier request may have been accepted

    -- Nobody may claim the row before available_at: the end of a lease or of a retry
    -- delay. Only the holder of lease_token may record a result.
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_token  uuid,

    provider_id  text,
    accepted_at  timestamptz, -- the provider's time
    finished_at  timestamptz,

    UNIQUE (campaign_id, customer_id, channel),
    FOREIGN KEY (campaign_id, customer_id) REFERENCES campaign_recipients (campaign_id, customer_id),
    CHECK ((channel = 'email') = (subject IS NOT NULL)),
    CHECK ((status = 'accepted') = (provider_id IS NOT NULL)),
    CHECK ((status = 'pending') = (finished_at IS NULL))
);
CREATE INDEX deliveries_due ON deliveries (channel, available_at) WHERE status = 'pending';

-- The shared rate limit: one row per channel, for all workers and campaigns.
CREATE TABLE channel_pacing (
    channel text PRIMARY KEY,
    next_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO channel_pacing (channel) VALUES ('sms'), ('email');
