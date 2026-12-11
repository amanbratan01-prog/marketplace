-- +goose Up
-- Speeds up the public catalog: active products, newest first, cursor pagination.
CREATE INDEX idx_products_active_created ON products (created_at DESC, id DESC) WHERE is_active;

-- +goose Down
DROP INDEX idx_products_active_created;
