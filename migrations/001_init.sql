CREATE TABLE IF NOT EXISTS short_links (
    id           BIGSERIAL PRIMARY KEY,
    code         VARCHAR(16) NOT NULL UNIQUE,
    long_url     TEXT NOT NULL,
    user_id      BIGINT NOT NULL,
    click_count  BIGINT NOT NULL DEFAULT 0,
    expires_at   TIMESTAMPTZ,
    max_clicks   BIGINT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_short_links_user_id ON short_links(user_id);
CREATE INDEX IF NOT EXISTS idx_short_links_code ON short_links(code);
