-- PostgreSQL delivers notifications only when the mutation commits.
CREATE FUNCTION gowave_notify_cache_scope() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_notify('gowave_cache', json_build_object('schema', TG_TABLE_SCHEMA, 'scope', TG_ARGV[0])::text); RETURN NULL; END; $$;
-- Transition tables capture all IDs in a statement. Each message stays below the 8000-byte NOTIFY limit, including bigint IDs.
CREATE FUNCTION gowave_notify_cache_users() RETURNS trigger LANGUAGE plpgsql AS $$ DECLARE affected text; batch record; BEGIN affected := format('SELECT %I AS id FROM changed', TG_ARGV[0]); IF TG_OP = 'UPDATE' THEN affected := affected || format(' UNION ALL SELECT %I AS id FROM previous', TG_ARGV[0]); END IF; FOR batch IN EXECUTE 'SELECT json_agg(id ORDER BY id) AS ids FROM (SELECT id, (row_number() OVER (ORDER BY id) - 1) / 200 AS batch FROM (SELECT DISTINCT id FROM (' || affected || ') AS affected_ids WHERE id IS NOT NULL) AS unique_ids) AS numbered GROUP BY batch' LOOP PERFORM pg_notify('gowave_cache', json_build_object('schema', TG_TABLE_SCHEMA, 'scope', 'user-ids', 'ids', batch.ids)::text); END LOOP; RETURN NULL; END; $$;
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON subscription_settings FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON subscription_templates FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON external_squads_templates FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON hosts FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON config_profiles FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON config_profile_inbounds FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON internal_squad_inbounds FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON internal_squad_host_links FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON internal_squads FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription-users');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON external_squads FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('subscription-users');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON admin FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('auth');
CREATE TRIGGER gowave_cache_dirty AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON api_tokens FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('auth');
CREATE TRIGGER gowave_cache_insert AFTER INSERT ON users REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('id');
CREATE TRIGGER gowave_cache_update AFTER UPDATE ON users REFERENCING NEW TABLE AS changed OLD TABLE AS previous FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('id');
CREATE TRIGGER gowave_cache_delete AFTER DELETE ON users REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('id');
CREATE TRIGGER gowave_cache_truncate AFTER TRUNCATE ON users FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('all-users');
CREATE TRIGGER gowave_cache_insert AFTER INSERT ON user_traffic REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('id');
CREATE TRIGGER gowave_cache_update AFTER UPDATE ON user_traffic REFERENCING NEW TABLE AS changed OLD TABLE AS previous FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('id');
CREATE TRIGGER gowave_cache_delete AFTER DELETE ON user_traffic REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('id');
CREATE TRIGGER gowave_cache_truncate AFTER TRUNCATE ON user_traffic FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('all-users');
CREATE TRIGGER gowave_cache_insert AFTER INSERT ON internal_squad_members REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('user_id');
CREATE TRIGGER gowave_cache_update AFTER UPDATE ON internal_squad_members REFERENCING NEW TABLE AS changed OLD TABLE AS previous FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('user_id');
CREATE TRIGGER gowave_cache_delete AFTER DELETE ON internal_squad_members REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_users('user_id');
CREATE TRIGGER gowave_cache_truncate AFTER TRUNCATE ON internal_squad_members FOR EACH STATEMENT EXECUTE FUNCTION gowave_notify_cache_scope('all-users');
