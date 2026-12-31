CREATE TABLE config_templates (uuid varchar(64) PRIMARY KEY, name varchar(64) UNIQUE NOT NULL, source text NOT NULL, revision varchar(64) NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE config_variables (uuid varchar(64) PRIMARY KEY, name varchar(64) UNIQUE NOT NULL, variables text NOT NULL, revision varchar(64) NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
ADD COLUMN config_profiles template_uuid varchar(64) REFERENCES config_templates(uuid) ON DELETE RESTRICT;
ADD COLUMN config_profiles variables_uuid varchar(64) REFERENCES config_variables(uuid) ON DELETE RESTRICT;
CREATE INDEX idx_profiles_template ON config_profiles(template_uuid);
CREATE INDEX idx_profiles_variables ON config_profiles(variables_uuid);
