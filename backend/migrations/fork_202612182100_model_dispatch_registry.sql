-- Append-only model identities, immutable payloads, and a single CAS pointer.
CREATE TABLE IF NOT EXISTS video_model_registry_models (
 model_id text PRIMARY KEY, family text NOT NULL, protocol_adapter text NOT NULL, origin text NOT NULL,
 status text NOT NULL CHECK(status IN ('draft','canary','active','delisted','archived')),
 pricing_mode text NOT NULL CHECK(pricing_mode IN ('per_second','base_plus_second')),
 spec_sha256 text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO video_model_registry_models(model_id,family,protocol_adapter,origin,status,pricing_mode)
SELECT id,family,'cc_'||family||'_v1','https://api.meaicc.com','active',mode FROM (VALUES
 ('seedance-2.5','seedance','per_second'),('seedance-2.5-portrait','seedance','per_second'),
 ('seedance-2.5-flash','seedance','per_second'),('seedance-2.0','seedance','base_plus_second'),
 ('seedance-2.0-fast','seedance','base_plus_second'),('seedance-2.0-mini','seedance','base_plus_second'),
 ('kling-4.5','kling','per_second'),('kling-4.5-ref','kling','base_plus_second')
) AS seed(id,family,mode) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS video_model_registry_revisions (
 id text PRIMARY KEY,parent_id text,payload jsonb NOT NULL,sha256 text NOT NULL,
 required_capability int NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS video_model_registry_pointer (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),active_revision_id text NOT NULL REFERENCES video_model_registry_revisions(id),
 activated_at timestamptz NOT NULL DEFAULT now(),pointer_version bigint NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS process_heartbeats (
 process_id text PRIMARY KEY,slot text NOT NULL,binary_version text NOT NULL,registry_capability_version int NOT NULL,last_seen timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE cc_video_jobs ADD COLUMN IF NOT EXISTS registry_revision text NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS spec_snapshot jsonb,
 DROP CONSTRAINT IF EXISTS cc_video_jobs_model_fk, DROP CONSTRAINT IF EXISTS cc_video_jobs_model_check, DROP CONSTRAINT IF EXISTS cc_video_jobs_seconds_check,
 DROP CONSTRAINT IF EXISTS cc_video_jobs_resolution_model_check,
 ADD CONSTRAINT cc_video_jobs_model_fk FOREIGN KEY(model) REFERENCES video_model_registry_models(model_id) ON DELETE RESTRICT,
 ADD CONSTRAINT cc_video_jobs_seconds_check CHECK(seconds BETWEEN 1 AND 120),
 ADD CONSTRAINT cc_video_jobs_resolution_model_check CHECK(currency='CNY' AND resolution IN ('480p','720p','1080p'));
ALTER TABLE video_studio_jobs DROP CONSTRAINT IF EXISTS video_studio_jobs_seconds_check,
 ADD CONSTRAINT video_studio_jobs_seconds_check CHECK(seconds BETWEEN 1 AND 120);
ALTER TABLE groups ADD COLUMN IF NOT EXISTS dispatch_managed boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS dispatch_canary boolean NOT NULL DEFAULT false, ADD COLUMN IF NOT EXISTS pricing_revision bigint NOT NULL DEFAULT 1;
CREATE TABLE IF NOT EXISTS dispatch_price_changes (
 revision_id text NOT NULL REFERENCES video_model_registry_revisions(id),group_id bigint NOT NULL,model_id text NOT NULL,tier text NOT NULL,
 decrease boolean NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(revision_id,group_id,model_id,tier)
);
CREATE INDEX IF NOT EXISTS dispatch_change_window ON dispatch_price_changes(group_id,model_id,tier,created_at);
CREATE TABLE IF NOT EXISTS dispatch_publications (
 revision_id text PRIMARY KEY REFERENCES video_model_registry_revisions(id),prior_groups jsonb NOT NULL,result_groups jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS dispatch_price_observations (sku_id text PRIMARY KEY,cost numeric(24,8) NOT NULL,samples int NOT NULL DEFAULT 1,first_seen timestamptz NOT NULL,last_seen timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS dispatch_leases (lease_key text PRIMARY KEY,holder_id text NOT NULL,expires_at timestamptz NOT NULL,fencing_token bigint NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS dispatch_idempotency (idempotency_key text PRIMARY KEY,domain text NOT NULL,request_hash text NOT NULL,response_json jsonb NOT NULL,approval_ref jsonb,reason text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS dispatch_probe_ledger (
 probe_id text PRIMARY KEY,idempotency_key text UNIQUE NOT NULL,request_hash text NOT NULL,family text NOT NULL,model_id text NOT NULL,sku_id text NOT NULL,
 spec_hash text NOT NULL,probe_kind text NOT NULL,amount numeric(16,8) NOT NULL CHECK(amount>=0),status text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz,response_json jsonb
);
CREATE INDEX IF NOT EXISTS dispatch_probe_budget ON dispatch_probe_ledger(created_at,family,model_id);
CREATE INDEX IF NOT EXISTS dispatch_probe_dedupe ON dispatch_probe_ledger(model_id,sku_id,spec_hash,created_at);
INSERT INTO settings(key,value) VALUES ('dispatch_writes_enabled','false'),('dispatch_l1_enabled','false'),('dispatch_site_instance_id',gen_random_uuid()::text) ON CONFLICT DO NOTHING;

-- Include legacy administrator clients that omit ownership fields, and invalidate
-- outstanding plans on any pricing/allowlist/rate change, even from older binaries.
CREATE OR REPLACE FUNCTION dispatch_price_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE card jsonb; prior jsonb; cards jsonb := '[]';
BEGIN
 IF (NEW.model_pricing,NEW.models_list_config,NEW.rate_multiplier,NEW.video_rate_independent,NEW.video_rate_multiplier,NEW.dispatch_managed,NEW.dispatch_canary)
 IS NOT DISTINCT FROM (OLD.model_pricing,OLD.models_list_config,OLD.rate_multiplier,OLD.video_rate_independent,OLD.video_rate_multiplier,OLD.dispatch_managed,OLD.dispatch_canary)
 AND NEW.pricing_revision=OLD.pricing_revision THEN RETURN NEW; END IF;
 NEW.pricing_revision := OLD.pricing_revision+1;
 IF current_setting('sub2.dispatch_write',true) IS DISTINCT FROM 'on' AND jsonb_typeof(NEW.model_pricing)='array' THEN
  FOR card IN SELECT value FROM jsonb_array_elements(NEW.model_pricing) LOOP
   SELECT value INTO prior FROM jsonb_array_elements(CASE WHEN jsonb_typeof(OLD.model_pricing)='array' THEN OLD.model_pricing ELSE '[]' END) WHERE value->'models'=card->'models' LIMIT 1;
   IF prior->>'managed_by'='dispatch' OR card->>'managed_by'='dispatch' THEN
    IF (card - ARRAY['managed_by','pricing_revision','locked_until']) = (prior - ARRAY['managed_by','pricing_revision','locked_until']) THEN card:=prior;
    ELSE card:=card || jsonb_build_object('managed_by','manual','pricing_revision',NEW.pricing_revision); END IF;
   END IF;
   cards:=cards || jsonb_build_array(card);
  END LOOP;
  NEW.model_pricing:=cards;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS dispatch_price_guard ON groups;
CREATE TRIGGER dispatch_price_guard BEFORE UPDATE ON groups FOR EACH ROW EXECUTE FUNCTION dispatch_price_guard();

CREATE OR REPLACE FUNCTION video_studio_directory_card(g groups) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN g.deleted_at IS NULL AND g.status = 'active' AND g.platform = 'openai'
        AND g.subscription_type = 'standard' AND g.allow_image_generation
        AND NOT (
            COALESCE((g.models_list_config->>'enabled')::boolean, false)
            AND g.models_list_config->'models' = '["seedance-2.0-mini"]'::jsonb
        )
        AND ((g.models_list_config->'models') ?| ARRAY[
            'muse-video','minimax/h3','minimax/h3-fast','kling-video-v3','wan/wan3.0-video','wan/wan3.0-video-prime',
            'wan/wan2.7-t2v','wan/wan2.7-i2v','wan/wan2.7-r2v']
          OR EXISTS (SELECT 1 FROM video_model_registry_models m WHERE (g.models_list_config->'models') ? m.model_id)
          OR EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(g.models_list_config->'models')='array' THEN g.models_list_config->'models' ELSE '[]' END) x(id)
                     WHERE lower(btrim(x.id)) ~ '^((seedance|kling|vidu|veo|sora|hailuo|luma|runway|pika|pixverse|jimeng|wanx)[-_.]|(wan/|minimax/h))' AND lower(btrim(x.id)) !~ '(^$|[*]|(^|[-_/.:])(t2i|i2i|chat|embedding|tts|whisper|audio)([-_/.:]|$)|(^|[-_/.:])images?($|[-_.:]([0-9]|pro|edit|alpha|gen)))'))
    THEN jsonb_build_object(
        'id',g.id,'sort_order',g.sort_order,'is_exclusive',g.is_exclusive,
        'status',g.status,'platform',g.platform,'subscription_type',g.subscription_type,
        'allow_image_generation',g.allow_image_generation,'model_allowlist',g.models_list_config,
        'rate_multiplier',g.rate_multiplier,'video_rate_independent',g.video_rate_independent,
        'video_rate_multiplier',g.video_rate_multiplier,'video_price_480p',g.video_price_480p,
        'video_price_720p',g.video_price_720p,'video_price_1080p',g.video_price_1080p,
        'video_model_prices',g.video_model_prices,'model_pricing',g.model_pricing,
        'long_context_pricing_enabled',g.long_context_pricing_enabled)
    END
$$;

INSERT INTO video_studio_price_directory(group_id,card)
SELECT id,video_studio_directory_card(g) FROM groups g WHERE video_studio_directory_card(g) IS NOT NULL
ON CONFLICT(group_id) DO UPDATE SET card=excluded.card,revision=DEFAULT WHERE video_studio_price_directory.card IS DISTINCT FROM excluded.card;
