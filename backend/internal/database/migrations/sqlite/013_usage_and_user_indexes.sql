CREATE INDEX IF NOT EXISTS idx_nodes_user_usage_history_created_at ON nodes_user_usage_history (created_at);
CREATE INDEX IF NOT EXISTS idx_users_status_expire_at ON users (status, expire_at);
CREATE INDEX IF NOT EXISTS idx_users_status ON users (status);
