-- +goose Up
ALTER TABLE tokens ADD COLUMN secret_nonce TEXT NOT NULL DEFAULT '';
ALTER TABLE tokens ADD COLUMN secret_box TEXT NOT NULL DEFAULT '';
ALTER TABLE access_requests ADD COLUMN status_secret_hash TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE access_requests DROP COLUMN status_secret_hash;
ALTER TABLE tokens DROP COLUMN secret_box;
ALTER TABLE tokens DROP COLUMN secret_nonce;
