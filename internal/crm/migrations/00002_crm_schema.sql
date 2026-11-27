-- +goose Up
-- The CRM's customer data: who they are, what they did, and which channels
-- they agreed to be contacted on. Segment rules compile to SQL over exactly
-- these tables (internal/crm/segmentsql).

CREATE TABLE customers (
    id         uuid        PRIMARY KEY,
    first_name text        NOT NULL,
    last_name  text        NOT NULL,
    -- Seed emails are on example.com / example.org (RFC 2606): undeliverable by design.
    email      text        NOT NULL UNIQUE,
    -- E.164, from a fictional +90555 range.
    phone      text        NOT NULL UNIQUE,
    city       text        NOT NULL,
    district   text,
    language   text        NOT NULL CHECK (language IN ('tr', 'en')),
    birth_date date        NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX customers_city ON customers (city);

CREATE TABLE customer_events (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    customer_id uuid        NOT NULL REFERENCES customers (id) ON DELETE CASCADE,
    type        text        NOT NULL CHECK (type IN ('cart_add', 'purchase', 'product_view')),
    occurred_at timestamptz NOT NULL,
    -- TRY. Present exactly on purchases.
    amount      numeric(12, 2) CHECK ((type = 'purchase') = (amount IS NOT NULL))
);
-- Serves every event, spend and last-event subquery: they all look up one
-- customer's events of one type in a time range.
CREATE INDEX customer_events_lookup ON customer_events (customer_id, type, occurred_at);
-- Serves "who had an event of this type in the last N days", the other way
-- round: a "no purchase in 30 days" condition then reads the few thousand
-- recent purchases instead of scanning every event. INCLUDE makes it an
-- index-only scan.
CREATE INDEX customer_events_type_time ON customer_events (type, occurred_at) INCLUDE (customer_id);

CREATE TABLE consents (
    customer_id uuid        NOT NULL REFERENCES customers (id) ON DELETE CASCADE,
    channel     text        NOT NULL CHECK (channel IN ('sms', 'email')),
    granted     boolean     NOT NULL,
    source      text        NOT NULL CHECK (source IN ('signup', 'iys', 'preference_center', 'api')),
    updated_at  timestamptz NOT NULL,
    PRIMARY KEY (customer_id, channel)
);

-- +goose Down
DROP TABLE consents;
DROP TABLE customer_events;
DROP TABLE customers;
