-- Billing state mirrored from the billing provider (Stripe). Landlord tables:
-- written by webhooks, which run before any tenant is known.

CREATE TABLE jatigi_billing_customers (
    tenant_id   uuid NOT NULL REFERENCES jatigi_tenants (id) ON DELETE CASCADE,
    provider    text NOT NULL,
    customer_id text NOT NULL,
    PRIMARY KEY (tenant_id, provider),
    UNIQUE (provider, customer_id)
);

CREATE TABLE jatigi_subscriptions (
    provider             text        NOT NULL,
    id                   text        NOT NULL,
    tenant_id            uuid        NOT NULL REFERENCES jatigi_tenants (id) ON DELETE CASCADE,
    customer_id          text        NOT NULL,
    status               text        NOT NULL,
    price_id             text        NOT NULL DEFAULT '',
    quantity             bigint      NOT NULL DEFAULT 0,
    current_period_end   timestamptz,
    cancel_at_period_end boolean     NOT NULL DEFAULT false,
    updated_at           timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, id)
);
CREATE INDEX jatigi_subscriptions_tenant_id ON jatigi_subscriptions (tenant_id);

-- Webhook events already handled, so a redelivered event is skipped.
CREATE TABLE jatigi_billing_events (
    provider     text        NOT NULL,
    event_id     text        NOT NULL,
    type         text        NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, event_id)
);
