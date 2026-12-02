-- Shared, disposable read model, NOT a second admin pricing source. Rebuilds are
-- local to the changed group and commit (or roll back) with its authoritative row.
CREATE TABLE video_studio_price_directory (
    group_id bigint PRIMARY KEY REFERENCES groups(id) ON DELETE CASCADE,
    revision bigint GENERATED ALWAYS AS IDENTITY,
    card jsonb NOT NULL
);

CREATE FUNCTION video_studio_directory_card(g groups) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN g.deleted_at IS NULL AND g.status = 'active' AND g.platform = 'openai'
        AND g.subscription_type = 'standard' AND g.allow_image_generation
        AND (g.models_list_config->'models') ?| ARRAY['muse-video','minimax/h3','kling-video-v3','wan/wan3.0-video']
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

CREATE FUNCTION sync_video_studio_price_directory() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE new_card jsonb := video_studio_directory_card(NEW);
BEGIN
    IF new_card IS NULL THEN
        DELETE FROM video_studio_price_directory WHERE group_id=NEW.id;
    ELSE
        INSERT INTO video_studio_price_directory(group_id,card) VALUES(NEW.id,new_card)
        ON CONFLICT (group_id) DO UPDATE SET card=excluded.card, revision=DEFAULT
        WHERE video_studio_price_directory.card IS DISTINCT FROM excluded.card;
    END IF;
    RETURN NULL;
END
$$;

CREATE TRIGGER video_studio_price_directory_write AFTER INSERT OR UPDATE OF
    deleted_at,status,platform,subscription_type,allow_image_generation,models_list_config,
    sort_order,is_exclusive,rate_multiplier,video_rate_independent,video_rate_multiplier,
    video_price_480p,video_price_720p,video_price_1080p,video_model_prices,model_pricing,long_context_pricing_enabled ON groups
FOR EACH ROW EXECUTE FUNCTION sync_video_studio_price_directory();

-- Trigger installation and backfill run in the same migration transaction, before serving.
INSERT INTO video_studio_price_directory(group_id,card)
SELECT id,card FROM (SELECT id,video_studio_directory_card(g) AS card FROM groups AS g) AS src
WHERE card IS NOT NULL;
