CREATE TABLE customers (
    id                    bigint PRIMARY KEY,
    first_name            text,        -- NULL: no name on record
    city                  text NOT NULL,
    sms_consent           boolean NOT NULL,
    email_consent         boolean NOT NULL,
    last_cart_addition_at timestamptz, -- NULL: never added to cart
    cart_item_count       integer CHECK (cart_item_count >= 0), -- NULL: cart state unknown
    last_purchase_at      timestamptz  -- NULL: never purchased
);
