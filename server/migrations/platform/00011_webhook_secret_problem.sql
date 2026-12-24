-- +goose Up

-- A delivery fails with "secret" if the signing secret of its webhook cannot be
-- decrypted, for example after CMSY_SECRET_KEY was lost.
ALTER TABLE platform.webhook_deliveries
    DROP CONSTRAINT webhook_deliveries_problem_check,
    ADD CONSTRAINT webhook_deliveries_problem_check CHECK (problem IN
        ('', 'status', 'timeout', 'name', 'address', 'tls', 'connection', 'webhook_off', 'secret'));
