package ingest

import (
	"database/sql"
)

// materializeServing rebuilds the serving read models used by the query layer,
// including the public verify_sources navigation parsed from SOURCES.md.
// All joins are safe because consolidate stores at most one fact per
// (entity_id, key).
func materializeServing(tx *sql.Tx, repoRoot string) error {
	if err := materializeShipProfiles(tx); err != nil {
		return err
	}
	if err := materializeItemProfiles(tx); err != nil {
		return err
	}
	if err := materializeMissionProfiles(tx); err != nil {
		return err
	}
	if err := materializeBlueprintProfiles(tx); err != nil {
		return err
	}
	if err := materializeLocationDirectory(tx); err != nil {
		return err
	}
	if err := materializeCraftRelations(tx); err != nil {
		return err
	}
	_, err := syncSourcesTx(tx, repoRoot)
	return err
}

func materializeShipProfiles(tx *sql.Tx) error {
	_, err := tx.Exec(`
		INSERT INTO ship_profiles (
		  entity_id, canonical_name, zh_name, manufacturer, manufacturer_code,
		  cargo_scu, mass, size, size_zh, career, career_zh, foci,
		  production_status, min_buy_price, min_buy_terminal, buy_shop_count,
		  wiki_url, description_zh
		)
		SELECT
		  e.id, e.canonical_name, COALESCE(e.display_zh, ''),
		  COALESCE(fman.value_text, ''), COALESCE(fcode.value_text, ''),
		  fcargo.value_num, fmass.value_num,
		  COALESCE(fsize.value_text, ''), COALESCE(fsizez.value_text, ''),
		  COALESCE(fcareer.value_text, ''), COALESCE(fcareerz.value_text, ''),
		  COALESCE(ffoci.value_text, ''), COALESCE(fprod.value_text, ''),
		  (SELECT MIN(p.price) FROM prices p WHERE p.commodity_entity_id = e.id AND p.side = 'buy'),
		  (SELECT t.canonical_name FROM prices p
		     JOIN entities t ON t.id = p.terminal_entity_id
		    WHERE p.commodity_entity_id = e.id AND p.side = 'buy'
		    ORDER BY p.price ASC, t.canonical_name LIMIT 1),
		  (SELECT COUNT(DISTINCT p.terminal_entity_id) FROM prices p
		    WHERE p.commodity_entity_id = e.id AND p.side = 'buy'),
		  COALESCE((SELECT d.url FROM documents d
		             WHERE d.entity_id = e.id AND d.url IS NOT NULL AND d.url != ''
		             ORDER BY d.id LIMIT 1), ''),
		  COALESCE(fdesc.value_text, '')
		FROM entities e
		LEFT JOIN facts fman ON fman.entity_id = e.id AND fman.key = 'manufacturer'
		LEFT JOIN facts fcode ON fcode.entity_id = e.id AND fcode.key = 'manufacturer_code'
		LEFT JOIN facts fcargo ON fcargo.entity_id = e.id AND fcargo.key = 'cargo_scu'
		LEFT JOIN facts fmass ON fmass.entity_id = e.id AND fmass.key = 'mass'
		LEFT JOIN facts fsize ON fsize.entity_id = e.id AND fsize.key = 'size'
		LEFT JOIN facts fsizez ON fsizez.entity_id = e.id AND fsizez.key = 'size_zh'
		LEFT JOIN facts fcareer ON fcareer.entity_id = e.id AND fcareer.key = 'career'
		LEFT JOIN facts fcareerz ON fcareerz.entity_id = e.id AND fcareerz.key = 'career_zh'
		LEFT JOIN facts ffoci ON ffoci.entity_id = e.id AND ffoci.key = 'foci'
		LEFT JOIN facts fprod ON fprod.entity_id = e.id AND fprod.key = 'production_status'
		LEFT JOIN facts fdesc ON fdesc.entity_id = e.id AND fdesc.key = 'description_zh'
		WHERE e.kind = 'ship'
	`)
	return err
}

func materializeItemProfiles(tx *sql.Tx) error {
	_, err := tx.Exec(`
		INSERT INTO item_profiles (
		  entity_id, canonical_name, zh_name, item_type, sub_type,
		  manufacturer, size, grade, class, key_stats_json,
		  min_buy_price, min_buy_terminal, buy_shop_count
		)
		SELECT
		  e.id, e.canonical_name, COALESCE(e.display_zh, ''),
		  COALESCE(ftype.value_text, 'Other'),
		  COALESCE(fsub.value_text, ''),
		  COALESCE(fman.value_text, ''),
		  CAST(fsize.value_num AS INTEGER),
		  COALESCE(fgrade.value_text, ''),
		  COALESCE(fclass.value_text, ''),
		  COALESCE(fstats.value_text, ''),
		  (SELECT MIN(p.price) FROM prices p WHERE p.commodity_entity_id = e.id AND p.side = 'buy'),
		  (SELECT t.canonical_name FROM prices p
		     JOIN entities t ON t.id = p.terminal_entity_id
		    WHERE p.commodity_entity_id = e.id AND p.side = 'buy'
		    ORDER BY p.price ASC, t.canonical_name LIMIT 1),
		  (SELECT COUNT(DISTINCT p.terminal_entity_id) FROM prices p
		    WHERE p.commodity_entity_id = e.id AND p.side = 'buy')
		FROM entities e
		LEFT JOIN facts ftype ON ftype.entity_id = e.id AND ftype.key = 'item_type'
		LEFT JOIN facts fsub ON fsub.entity_id = e.id AND fsub.key = 'sub_type'
		LEFT JOIN facts fman ON fman.entity_id = e.id AND fman.key = 'manufacturer'
		LEFT JOIN facts fsize ON fsize.entity_id = e.id AND fsize.key = 'size'
		LEFT JOIN facts fgrade ON fgrade.entity_id = e.id AND fgrade.key = 'grade'
		LEFT JOIN facts fclass ON fclass.entity_id = e.id AND fclass.key = 'class'
		LEFT JOIN facts fstats ON fstats.entity_id = e.id AND fstats.key = 'key_stats_json'
		WHERE e.kind = 'item'
		  AND ftype.value_text IS NOT NULL AND ftype.value_text != ''
	`)
	return err
}

func materializeMissionProfiles(tx *sql.Tx) error {
	_, err := tx.Exec(`
		INSERT INTO mission_profiles (
		  entity_id, debug_name, title, title_zh, contractor, mission_type,
		  category, systems, reward_uec, cost_uec, cooldown_min, lifetime_hr,
		  reputation_rank, reputation_min, illegal, can_be_shared, once_only,
		  enemy_min, enemy_max, pyro_regions, site_pool, site_pool_by_region,
		  region_tag, difficulty_band, has_blueprint_reward, location_count
		)
		SELECT
		  e.id,
		  COALESCE(fdebug.value_text, e.canonical_name),
		  COALESCE((SELECT a.alias FROM aliases a
		             WHERE a.entity_id = e.id AND a.alias != e.canonical_name AND a.lang = 'en'
		             ORDER BY length(a.alias), a.alias LIMIT 1), e.canonical_name),
		  COALESCE((SELECT a.alias FROM aliases a
		             WHERE a.entity_id = e.id AND a.lang = 'zh'
		             ORDER BY length(a.alias), a.alias LIMIT 1), ''),
		  COALESCE(fcon.value_text, ''), COALESCE(fmt.value_text, ''),
		  COALESCE(fcat.value_text, ''), COALESCE(fsys.value_text, ''),
		  freward.value_num, fcost.value_num, fcd.value_num, flt.value_num,
		  COALESCE(frank.value_text, ''), frep.value_num,
		  CASE WHEN fil.value_text IN ('1', 'true') THEN 1
		       WHEN fil.value_text IN ('0', 'false') THEN 0 ELSE NULL END,
		  CASE WHEN fshare.value_text IN ('1', 'true') THEN 1
		       WHEN fshare.value_text IN ('0', 'false') THEN 0 ELSE NULL END,
		  CASE WHEN fonce.value_text IN ('1', 'true') THEN 1
		       WHEN fonce.value_text IN ('0', 'false') THEN 0 ELSE NULL END,
		  femin.value_num, femax.value_num,
		  fpr.value_text, fsite.value_text, fsiteby.value_text,
		  frtag.value_text, fdband.value_text,
		  CASE WHEN EXISTS (
		    SELECT 1 FROM relations r
		    WHERE r.from_id = e.id AND r.rel_type = 'mission_reward_blueprint_pool'
		  ) THEN 1 ELSE 0 END,
		  (SELECT COUNT(*) FROM relations r
		    WHERE r.from_id = e.id AND r.rel_type = 'mission_location')
		FROM entities e
		LEFT JOIN facts fdebug ON fdebug.entity_id = e.id AND fdebug.key = 'debug_name'
		LEFT JOIN facts fcon ON fcon.entity_id = e.id AND fcon.key = 'contractor'
		LEFT JOIN facts fmt ON fmt.entity_id = e.id AND fmt.key = 'mission_type'
		LEFT JOIN facts fcat ON fcat.entity_id = e.id AND fcat.key = 'category'
		LEFT JOIN facts fsys ON fsys.entity_id = e.id AND fsys.key = 'systems'
		LEFT JOIN facts freward ON freward.entity_id = e.id AND freward.key = 'reward_uec'
		LEFT JOIN facts fcost ON fcost.entity_id = e.id AND fcost.key = 'cost_uec'
		LEFT JOIN facts fcd ON fcd.entity_id = e.id AND fcd.key = 'cooldown'
		LEFT JOIN facts flt ON flt.entity_id = e.id AND flt.key = 'lifetime'
		LEFT JOIN facts frank ON frank.entity_id = e.id AND frank.key = 'reputation_rank'
		LEFT JOIN facts frep ON frep.entity_id = e.id AND frep.key = 'reputation_min'
		LEFT JOIN facts fil ON fil.entity_id = e.id AND fil.key = 'illegal'
		LEFT JOIN facts fshare ON fshare.entity_id = e.id AND fshare.key = 'can_be_shared'
		LEFT JOIN facts fonce ON fonce.entity_id = e.id AND fonce.key = 'once_only'
		LEFT JOIN facts femin ON femin.entity_id = e.id AND femin.key = 'enemy_min'
		LEFT JOIN facts femax ON femax.entity_id = e.id AND femax.key = 'enemy_max'
		LEFT JOIN facts fpr ON fpr.entity_id = e.id AND fpr.key = 'pyro_regions'
		LEFT JOIN facts fsite ON fsite.entity_id = e.id AND fsite.key = 'site_pool'
		LEFT JOIN facts fsiteby ON fsiteby.entity_id = e.id AND fsiteby.key = 'site_pool_by_region'
		LEFT JOIN facts frtag ON frtag.entity_id = e.id AND frtag.key = 'region_tag'
		LEFT JOIN facts fdband ON fdband.entity_id = e.id AND fdband.key = 'difficulty_band'
		WHERE e.kind = 'mission'
	`)
	return err
}

func materializeBlueprintProfiles(tx *sql.Tx) error {
	_, err := tx.Exec(`
		INSERT INTO blueprint_profiles (
		  entity_id, canonical_name, zh_name, output_entity_id, output_name,
		  output_zh, craft_time_seconds, craft_time_label, ingredient_count,
		  pool_name, mission_count, sources
		)
		SELECT
		  e.id, e.canonical_name, COALESCE(e.display_zh, ''),
		  (SELECT x.id FROM entities x
		    WHERE x.canonical_key = e.canonical_key AND x.kind IN ('item', 'ship', 'commodity')
		    ORDER BY CASE x.kind WHEN 'item' THEN 0 WHEN 'ship' THEN 1 ELSE 2 END LIMIT 1),
		  e.canonical_name,
		  COALESCE(e.display_zh, (SELECT a.alias FROM aliases a
		    WHERE a.entity_id = e.id AND a.lang = 'zh'
		    ORDER BY length(a.alias) LIMIT 1), ''),
		  fct.value_num, COALESCE(fctl.value_text, ''),
		  (SELECT COUNT(*) FROM relations r
		    WHERE r.from_id = e.id AND r.rel_type = 'blueprint_requires'),
		  COALESCE(fpool.value_text, ''),
		  MAX(
		    (SELECT COUNT(DISTINCT r2.from_id) FROM relations r2
		      WHERE r2.rel_type = 'mission_reward_blueprint_pool'
		        AND r2.to_id IN (
		          SELECT r1.from_id FROM relations r1
		          WHERE r1.rel_type = 'pool_contains_blueprint' AND r1.to_id = e.id
		        )),
		    CASE WHEN fdrop.value_text IS NOT NULL AND json_valid(fdrop.value_text)
		         THEN COALESCE(json_array_length(fdrop.value_text), 0)
		         ELSE 0 END
		  ),
		  COALESCE((SELECT group_concat(DISTINCT es.source) FROM entity_sources es
		            WHERE es.entity_id = e.id), '')
		FROM entities e
		LEFT JOIN facts fct ON fct.entity_id = e.id AND fct.key = 'craft_time_seconds'
		LEFT JOIN facts fctl ON fctl.entity_id = e.id AND fctl.key = 'craft_time_label'
		LEFT JOIN facts fpool ON fpool.entity_id = e.id AND fpool.key = 'pool_name'
		LEFT JOIN facts fdrop ON fdrop.entity_id = e.id AND fdrop.key = 'drop_missions_json'
		WHERE e.kind = 'blueprint'
	`)
	return err
}

func materializeLocationDirectory(tx *sql.Tx) error {
	_, err := tx.Exec(`
		INSERT INTO location_directory (
		  entity_id, entity_kind, canonical_name, zh_name, location_type,
		  system, planet, moon, parent_location_id, has_trade_prices, mission_count
		)
		SELECT
		  e.id, e.kind, e.canonical_name,
		  COALESCE(e.display_zh, (SELECT a.alias FROM aliases a
		    WHERE a.entity_id = e.id AND a.lang = 'zh'
		    ORDER BY length(a.alias) LIMIT 1), ''),
		  COALESCE(flt.value_text, ''), COALESCE(fsys.value_text, ''),
		  COALESCE(fp.value_text, ''), COALESCE(fm.value_text, ''),
		  CASE WHEN e.kind = 'terminal' THEN (
		    SELECT l.id FROM entities l
		    LEFT JOIN facts lft ON lft.entity_id = l.id AND lft.key = 'location_type'
		    WHERE l.kind = 'location' AND length(l.canonical_key) >= 4
		      AND (e.canonical_key LIKE l.canonical_key || '%'
		           OR e.canonical_key LIKE '%' || l.canonical_key)
		    ORDER BY CASE WHEN COALESCE(lft.value_text, '') = 'System' THEN 1 ELSE 0 END ASC,
		             length(l.canonical_key) DESC, l.id ASC
		    LIMIT 1
		  ) ELSE (
		    SELECT r.to_id FROM relations r
		    WHERE r.from_id = e.id AND r.rel_type IN ('located_in')
		    LIMIT 1
		  ) END,
		  CASE WHEN EXISTS (SELECT 1 FROM prices p WHERE p.terminal_entity_id = e.id)
		       THEN 1 ELSE 0 END,
		  (SELECT COUNT(*) FROM relations r
		    WHERE r.to_id = e.id AND r.rel_type = 'mission_location')
		FROM entities e
		LEFT JOIN facts flt ON flt.entity_id = e.id AND flt.key = 'location_type'
		LEFT JOIN facts fsys ON fsys.entity_id = e.id AND fsys.key = 'system'
		LEFT JOIN facts fp ON fp.entity_id = e.id AND fp.key = 'planet'
		LEFT JOIN facts fm ON fm.entity_id = e.id AND fm.key = 'moon'
		WHERE e.kind IN ('location', 'terminal')
	`)
	if err != nil {
		return err
	}
	// Backfill empty star system on hub locations (e.g. Area18) when all child
	// terminals in location_directory agree on a single non-empty system.
	_, err = tx.Exec(`
		UPDATE location_directory
		SET system = COALESCE((
		  SELECT MIN(c.system)
		  FROM location_directory c
		  WHERE c.parent_location_id = location_directory.entity_id
		    AND c.system != ''
		  GROUP BY c.parent_location_id
		  HAVING COUNT(DISTINCT c.system) = 1
		), '')
		WHERE entity_kind = 'location' AND system = ''
	`)
	return err
}

// materializeCraftRelations materializes blueprint --(crafts)--> item/ship so the
// output object is one hop away instead of being recomputed per query, and
// backfills missing blueprint Chinese names from the matched output entity.
func materializeCraftRelations(tx *sql.Tx) error {
	if _, err := tx.Exec(`
		INSERT INTO relations (from_id, to_id, rel_type, source, game_version)
		SELECT bp.entity_id, bp.output_entity_id, 'crafts', 'consolidate', ''
		FROM blueprint_profiles bp
		WHERE bp.output_entity_id IS NOT NULL
		  AND NOT EXISTS (
		    SELECT 1 FROM relations r
		    WHERE r.from_id = bp.entity_id
		      AND r.to_id = bp.output_entity_id
		      AND r.rel_type = 'crafts'
		  )
	`); err != nil {
		return err
	}
	// Backfill blueprint_profiles.zh_name / output_zh from the output entity's display_zh.
	if _, err := tx.Exec(`
		UPDATE blueprint_profiles
		SET output_zh = COALESCE(NULLIF(output_zh, ''), (
		      SELECT o.display_zh FROM entities o WHERE o.id = blueprint_profiles.output_entity_id
		    ), ''),
		    zh_name = COALESCE(NULLIF(zh_name, ''), (
		      SELECT o.display_zh FROM entities o WHERE o.id = blueprint_profiles.output_entity_id
		    ), '')
		WHERE output_entity_id IS NOT NULL
		  AND (zh_name IS NULL OR zh_name = '' OR output_zh IS NULL OR output_zh = '')
		  AND EXISTS (
		    SELECT 1 FROM entities o
		    WHERE o.id = blueprint_profiles.output_entity_id
		      AND o.display_zh IS NOT NULL AND o.display_zh != ''
		  )
	`); err != nil {
		return err
	}
	// Mirror inherited Chinese name onto entities.display_zh for blueprint rows that lack one.
	if _, err := tx.Exec(`
		UPDATE entities
		SET display_zh = (
		  SELECT bp.zh_name FROM blueprint_profiles bp WHERE bp.entity_id = entities.id
		)
		WHERE kind = 'blueprint'
		  AND (display_zh IS NULL OR display_zh = '')
		  AND EXISTS (
		    SELECT 1 FROM blueprint_profiles bp
		    WHERE bp.entity_id = entities.id AND bp.zh_name IS NOT NULL AND bp.zh_name != ''
		  )
	`); err != nil {
		return err
	}
	// Add derived Chinese aliases ("<name>" and "<name>蓝图") so Chinese lookups hit blueprints.
	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO aliases (entity_id, alias, lang, source)
		SELECT bp.entity_id, bp.zh_name, 'zh', 'derived'
		FROM blueprint_profiles bp
		WHERE bp.zh_name IS NOT NULL AND bp.zh_name != ''
		  AND NOT EXISTS (
		    SELECT 1 FROM aliases a
		    WHERE a.entity_id = bp.entity_id AND a.alias = bp.zh_name COLLATE NOCASE
		  )
	`); err != nil {
		return err
	}
	_, err := tx.Exec(`
		INSERT OR IGNORE INTO aliases (entity_id, alias, lang, source)
		SELECT bp.entity_id, bp.zh_name || '蓝图', 'zh', 'derived'
		FROM blueprint_profiles bp
		WHERE bp.zh_name IS NOT NULL AND bp.zh_name != ''
		  AND bp.zh_name NOT LIKE '%蓝图'
	`)
	return err
}
