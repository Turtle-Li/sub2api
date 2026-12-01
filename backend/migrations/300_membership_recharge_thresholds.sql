-- Only initialize an untouched catalog. A published catalog, even one where the
-- admin deliberately cleared every threshold, is an explicit policy.
WITH initial_catalog AS (
    UPDATE membership_catalog_state SET revision = revision + 1
    WHERE singleton AND revision = 1
      AND NOT EXISTS (SELECT 1 FROM membership_tiers WHERE required_recharge IS NOT NULL)
    RETURNING singleton
)
UPDATE membership_tiers AS tier SET required_recharge = defaults.amount
FROM (VALUES (1, 200), (2, 500), (3, 2000), (4, 5000), (5, 20000), (6, 50000)) AS defaults(level, amount),
     initial_catalog
WHERE tier.level = defaults.level;
