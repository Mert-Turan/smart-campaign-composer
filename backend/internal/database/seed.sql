-- The six acceptance fixtures from PLAN.md. All people are synthetic.
-- Times are relative to $1, the moment a row is first seeded, so a new demo
-- database is always current. Existing rows are left alone: a restart must not
-- undo a consent withdrawal or move timestamps.
WITH clock AS (SELECT $1::timestamptz AS t)
INSERT INTO customers (id, first_name, city, sms_consent, email_consent,
                       last_cart_addition_at, cart_item_count, last_purchase_at)
SELECT f.id, f.first_name, f.city, f.sms, f.email,
       t - f.cart_age, 1, t - f.purchase_age
FROM clock, (VALUES
    (1, 'Ayşe',  'Istanbul', true,  true,  interval '120 hours', interval '192 hours'), -- A
    (2, 'Burak', 'Istanbul', true,  true,  interval '144 hours', interval '48 hours'),  -- B
    (3, 'Ceren', 'Istanbul', false, true,  interval '240 hours', NULL),                 -- C
    (4, 'Deniz', 'Istanbul', true,  true,  interval '744 hours', NULL),                 -- D
    (5, 'Elif',  'Ankara',   true,  true,  interval '72 hours',  NULL),                 -- E
    (6, 'Fatih', 'Istanbul', true,  false, interval '48 hours',  NULL)                  -- F
) AS f (id, first_name, city, sms, email, cart_age, purchase_age)
ON CONFLICT (id) DO NOTHING;
