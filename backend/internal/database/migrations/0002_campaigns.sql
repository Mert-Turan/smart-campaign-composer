-- One row per eligible audience preview. Approval will refer to a campaign and a content revision.
CREATE TABLE campaigns (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at            timestamptz NOT NULL DEFAULT now(),
    brief                 text NOT NULL,
    language              text NOT NULL CHECK (language IN ('tr', 'en')),
    city                  text NOT NULL,
    window_days           integer NOT NULL CHECK (window_days > 0),
    discount_basis_points integer NOT NULL CHECK (discount_basis_points BETWEEN 1 AND 10000),
    content_preferences   text[] NOT NULL,
    evaluated_at          timestamptz NOT NULL
);

-- The reviewed audience as it was at evaluated_at. A snapshot, so there is no
-- foreign key: later changes to a customer must not alter or be blocked by it.
CREATE TABLE campaign_recipients (
    campaign_id uuid NOT NULL REFERENCES campaigns,
    customer_id bigint NOT NULL,
    first_name  text,
    sms         boolean NOT NULL,
    email       boolean NOT NULL,
    PRIMARY KEY (campaign_id, customer_id),
    CHECK (sms OR email)
);

-- Append-only. Only content that passed validation is stored, and a revision never changes.
CREATE TABLE content_revisions (
    campaign_id      uuid NOT NULL REFERENCES campaigns,
    revision         integer NOT NULL CHECK (revision > 0),
    created_at       timestamptz NOT NULL DEFAULT now(),
    source           text NOT NULL CHECK (source IN ('generated', 'edited')),
    greeting         text NOT NULL,
    neutral_greeting text NOT NULL,
    sms_body         text NOT NULL,
    email_subject    text NOT NULL,
    email_body       text NOT NULL,
    PRIMARY KEY (campaign_id, revision)
);
