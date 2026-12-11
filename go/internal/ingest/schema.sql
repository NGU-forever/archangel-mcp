CREATE TABLE IF NOT EXISTS ingest_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  game_version TEXT,
  started_at TEXT NOT NULL,
  finished_at TEXT,
  status TEXT NOT NULL,
  row_count INTEGER,
  notes TEXT
);

-- Canonical entities: one row per real-world object. game_version is display
-- metadata only and must never be part of the identity (legacy DBs are
-- upgraded in place by MigrateSchema).
CREATE TABLE IF NOT EXISTS entities (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL,
  canonical_key TEXT NOT NULL DEFAULT '',
  canonical_name TEXT NOT NULL,
  display_zh TEXT,
  slug TEXT,
  uuid TEXT,
  primary_source TEXT NOT NULL DEFAULT '',
  game_version TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_entities_canonical_key
  ON entities(kind, canonical_key);

CREATE UNIQUE INDEX IF NOT EXISTS idx_entities_uuid
  ON entities(kind, uuid)
  WHERE uuid IS NOT NULL AND uuid != '';

CREATE INDEX IF NOT EXISTS idx_entities_canonical_nocase
  ON entities(canonical_name COLLATE NOCASE, kind);

CREATE TABLE IF NOT EXISTS aliases (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  entity_id INTEGER NOT NULL REFERENCES entities(id),
  alias TEXT NOT NULL,
  lang TEXT NOT NULL,
  source TEXT NOT NULL,
  is_ambiguous INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_aliases_alias ON aliases(alias);

CREATE UNIQUE INDEX IF NOT EXISTS idx_aliases_unique
  ON aliases(entity_id, alias, lang, source);

-- P0 hot-path indexes (queries use COLLATE NOCASE; binary indexes do not hit).
CREATE INDEX IF NOT EXISTS idx_aliases_alias_nocase
  ON aliases(alias COLLATE NOCASE, entity_id);

CREATE INDEX IF NOT EXISTS idx_aliases_entity_lang
  ON aliases(entity_id, lang);

CREATE TABLE IF NOT EXISTS facts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  entity_id INTEGER NOT NULL REFERENCES entities(id),
  key TEXT NOT NULL,
  value_text TEXT,
  value_num REAL,
  unit TEXT,
  source TEXT NOT NULL,
  game_version TEXT NOT NULL,
  ingest_run_id INTEGER REFERENCES ingest_runs(id)
);

CREATE INDEX IF NOT EXISTS idx_facts_entity_key
  ON facts(entity_id, key);

CREATE INDEX IF NOT EXISTS idx_facts_key_text
  ON facts(key, value_text COLLATE NOCASE, entity_id)
  WHERE value_text IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_facts_key_num
  ON facts(key, value_num, entity_id)
  WHERE value_num IS NOT NULL;

CREATE TABLE IF NOT EXISTS prices (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  commodity_entity_id INTEGER NOT NULL REFERENCES entities(id),
  terminal_entity_id INTEGER NOT NULL REFERENCES entities(id),
  side TEXT NOT NULL,
  price REAL NOT NULL,
  scu_available REAL,
  reported_at TEXT,
  source TEXT NOT NULL,
  game_version TEXT NOT NULL,
  ingest_run_id INTEGER REFERENCES ingest_runs(id)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_prices_latest
  ON prices(commodity_entity_id, terminal_entity_id, side, source, game_version);

CREATE INDEX IF NOT EXISTS idx_prices_commodity_side
  ON prices(commodity_entity_id, side);

CREATE INDEX IF NOT EXISTS idx_prices_terminal
  ON prices(terminal_entity_id);

CREATE INDEX IF NOT EXISTS idx_prices_best
  ON prices(commodity_entity_id, side, price);

CREATE TABLE IF NOT EXISTS relations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  from_id INTEGER NOT NULL REFERENCES entities(id),
  to_id INTEGER NOT NULL REFERENCES entities(id),
  rel_type TEXT NOT NULL,
  qty REAL,
  meta_json TEXT,
  source TEXT NOT NULL,
  game_version TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_relations_from_type_to
  ON relations(from_id, rel_type, to_id);

CREATE INDEX IF NOT EXISTS idx_relations_to_type_from
  ON relations(to_id, rel_type, from_id);

CREATE INDEX IF NOT EXISTS idx_relations_type_to
  ON relations(rel_type, to_id, from_id);

CREATE INDEX IF NOT EXISTS idx_relations_type_from
  ON relations(rel_type, from_id, to_id);

CREATE TABLE IF NOT EXISTS documents (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  entity_id INTEGER REFERENCES entities(id),
  title TEXT NOT NULL,
  url TEXT,
  body TEXT NOT NULL,
  source TEXT NOT NULL,
  game_version TEXT NOT NULL,
  ingest_run_id INTEGER REFERENCES ingest_runs(id)
);

CREATE INDEX IF NOT EXISTS idx_documents_entity
  ON documents(entity_id)
  WHERE entity_id IS NOT NULL;

CREATE VIRTUAL TABLE IF NOT EXISTS documents_fts USING fts5(
  title,
  body,
  content='documents',
  content_rowid='id'
);

CREATE TRIGGER IF NOT EXISTS documents_ai AFTER INSERT ON documents BEGIN
  INSERT INTO documents_fts(rowid, title, body) VALUES (new.id, new.title, new.body);
END;

CREATE TRIGGER IF NOT EXISTS documents_ad AFTER DELETE ON documents BEGIN
  INSERT INTO documents_fts(documents_fts, rowid, title, body)
    VALUES('delete', old.id, old.title, old.body);
END;

CREATE TRIGGER IF NOT EXISTS documents_au AFTER UPDATE ON documents BEGIN
  INSERT INTO documents_fts(documents_fts, rowid, title, body)
    VALUES('delete', old.id, old.title, old.body);
  INSERT INTO documents_fts(rowid, title, body) VALUES (new.id, new.title, new.body);
END;

-- ---------------------------------------------------------------------------
-- Layer 1: source staging (faithful per-source snapshot, no cross-source dedupe)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS src_snapshots (
  source TEXT PRIMARY KEY,
  game_version TEXT NOT NULL,
  fetched_at TEXT NOT NULL,
  ingest_run_id INTEGER REFERENCES ingest_runs(id),
  record_count INTEGER NOT NULL DEFAULT 0,
  checksum TEXT
);

CREATE TABLE IF NOT EXISTS src_entities (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  source_uid TEXT NOT NULL,
  kind TEXT NOT NULL,
  raw_name TEXT NOT NULL,
  slug TEXT,
  game_version TEXT NOT NULL,
  extra_json TEXT,
  UNIQUE(source, kind, source_uid)
);

CREATE INDEX IF NOT EXISTS idx_src_entities_source_kind
  ON src_entities(source, kind);

CREATE TABLE IF NOT EXISTS src_aliases (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT '',
  source_uid TEXT NOT NULL DEFAULT '',
  en_name TEXT NOT NULL,
  alias TEXT NOT NULL,
  lang TEXT NOT NULL,
  UNIQUE(source, kind, source_uid, en_name, alias, lang)
);

CREATE INDEX IF NOT EXISTS idx_src_aliases_en ON src_aliases(en_name COLLATE NOCASE);

CREATE TABLE IF NOT EXISTS src_facts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  kind TEXT NOT NULL,
  source_uid TEXT NOT NULL,
  key TEXT NOT NULL,
  value_text TEXT,
  value_num REAL,
  unit TEXT,
  game_version TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_src_facts_src_uid ON src_facts(source, kind, source_uid);

CREATE TABLE IF NOT EXISTS src_relations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  from_kind TEXT NOT NULL,
  from_uid TEXT NOT NULL,
  rel_type TEXT NOT NULL,
  to_kind TEXT NOT NULL,
  to_uid TEXT NOT NULL,
  qty REAL,
  meta_json TEXT,
  game_version TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_src_relations_source ON src_relations(source, rel_type);

CREATE TABLE IF NOT EXISTS src_prices (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  item_kind TEXT NOT NULL,
  item_uid TEXT NOT NULL,
  terminal_uid TEXT NOT NULL,
  side TEXT NOT NULL,
  price REAL NOT NULL,
  scu_available REAL,
  reported_at TEXT,
  game_version TEXT NOT NULL,
  UNIQUE(source, item_kind, item_uid, terminal_uid, side, game_version)
);

CREATE TABLE IF NOT EXISTS src_documents (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  source TEXT NOT NULL,
  source_uid TEXT NOT NULL,
  target_kind TEXT,
  target_hint TEXT,
  title TEXT NOT NULL,
  url TEXT,
  body TEXT NOT NULL,
  game_version TEXT NOT NULL,
  UNIQUE(source, source_uid)
);

-- ---------------------------------------------------------------------------
-- Layer 2: canonical lineage + merge memory + bilingual fallback dictionary
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS entity_sources (
  entity_id INTEGER NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  source TEXT NOT NULL,
  source_uid TEXT NOT NULL,
  raw_name TEXT NOT NULL,
  game_version TEXT NOT NULL,
  match_rule TEXT NOT NULL,
  PRIMARY KEY (entity_id, source, source_uid)
);

CREATE INDEX IF NOT EXISTS idx_entity_sources_src
  ON entity_sources(source, source_uid);

-- Learned merge decisions keep consolidate idempotent (a merged UEX short name
-- must not re-split on the next run).
CREATE TABLE IF NOT EXISTS entity_merge_map (
  kind TEXT NOT NULL,
  source_key TEXT NOT NULL,
  target_key TEXT NOT NULL,
  reason TEXT NOT NULL,
  PRIMARY KEY (kind, source_key)
);

CREATE TABLE IF NOT EXISTS loc_dictionary (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ini_key TEXT NOT NULL UNIQUE,
  kind_hint TEXT NOT NULL,
  en_name TEXT NOT NULL,
  zh_name TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_loc_dict_en ON loc_dictionary(en_name COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_loc_dict_zh ON loc_dictionary(zh_name COLLATE NOCASE);

-- ---------------------------------------------------------------------------
-- Layer 3: materialized serving tables (rebuilt by consolidate)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS ship_profiles (
  entity_id INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  canonical_name TEXT NOT NULL,
  zh_name TEXT,
  manufacturer TEXT,
  manufacturer_code TEXT,
  cargo_scu REAL,
  mass REAL,
  size TEXT,
  size_zh TEXT,
  career TEXT,
  career_zh TEXT,
  foci TEXT,
  production_status TEXT,
  min_buy_price REAL,
  min_buy_terminal TEXT,
  buy_shop_count INTEGER NOT NULL DEFAULT 0,
  wiki_url TEXT,
  description_zh TEXT
);
CREATE INDEX IF NOT EXISTS idx_ship_profiles_cargo ON ship_profiles(cargo_scu);
CREATE INDEX IF NOT EXISTS idx_ship_profiles_mfr ON ship_profiles(manufacturer COLLATE NOCASE);

-- ---------------------------------------------------------------------------
-- Layer 3b: ship components / FPS weapons & armor (offline Python factory).
-- Legacy databases get the table from the embedded schema; the Go runtime
-- treats an empty or absent table as "no item knowledge" and degrades.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS item_profiles (
  entity_id        INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  canonical_name   TEXT NOT NULL,
  zh_name          TEXT,
  item_type        TEXT NOT NULL,
  sub_type         TEXT,
  manufacturer     TEXT,
  size             INTEGER,
  grade            TEXT,
  class            TEXT,
  key_stats_json   TEXT,
  min_buy_price    REAL,
  min_buy_terminal TEXT,
  buy_shop_count   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_item_profiles_filter
  ON item_profiles(item_type, size, class, grade);
CREATE INDEX IF NOT EXISTS idx_item_profiles_mfr
  ON item_profiles(manufacturer COLLATE NOCASE);

CREATE TABLE IF NOT EXISTS mission_profiles (
  entity_id INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  debug_name TEXT NOT NULL,
  title TEXT NOT NULL,
  title_zh TEXT,
  contractor TEXT,
  mission_type TEXT,
  category TEXT,
  systems TEXT,
  reward_uec REAL,
  cost_uec REAL,
  cooldown_min REAL,
  lifetime_hr REAL,
  reputation_rank TEXT,
  reputation_min REAL,
  illegal INTEGER,
  can_be_shared INTEGER,
  once_only INTEGER,
  enemy_min REAL,
  enemy_max REAL,
  pyro_regions TEXT,
  site_pool TEXT,
  site_pool_by_region TEXT,
  region_tag TEXT,
  difficulty_band TEXT,
  has_blueprint_reward INTEGER NOT NULL DEFAULT 0,
  location_count INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_mission_profiles_filter
  ON mission_profiles(contractor, systems, reward_uec DESC);

CREATE TABLE IF NOT EXISTS blueprint_profiles (
  entity_id INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  canonical_name TEXT NOT NULL,
  zh_name TEXT,
  output_entity_id INTEGER,
  output_name TEXT,
  output_zh TEXT,
  craft_time_seconds REAL,
  craft_time_label TEXT,
  ingredient_count INTEGER NOT NULL DEFAULT 0,
  pool_name TEXT,
  mission_count INTEGER NOT NULL DEFAULT 0,
  sources TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_blueprint_profiles_time ON blueprint_profiles(craft_time_seconds);

CREATE TABLE IF NOT EXISTS location_directory (
  entity_id INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  entity_kind TEXT NOT NULL,
  canonical_name TEXT NOT NULL,
  zh_name TEXT,
  location_type TEXT,
  system TEXT,
  planet TEXT,
  moon TEXT,
  parent_location_id INTEGER,
  has_trade_prices INTEGER NOT NULL DEFAULT 0,
  mission_count INTEGER NOT NULL DEFAULT 0,
  -- Four-level spatial tree (offline Python topology_builder): a normalized
  -- path such as /stanton/crusader/yela/grim_hex and depth 0..4. Legacy rows
  -- keep NULL and every reader must still work (subtree rollup is optional).
  ancestry_path TEXT,
  depth INTEGER
);
CREATE INDEX IF NOT EXISTS idx_location_dir_sys_kind
  ON location_directory(system COLLATE NOCASE, entity_kind);
CREATE INDEX IF NOT EXISTS idx_location_dir_ancestry
  ON location_directory(ancestry_path, entity_kind);

-- ---------------------------------------------------------------------------
-- Public verification navigation (parsed from SOURCES.md by SyncSources).
-- Public read-only reference data: never holds user-private TIPS.md content.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS verify_sources (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  domain TEXT NOT NULL,
  site_name TEXT NOT NULL,
  url TEXT NOT NULL,
  usage_note TEXT NOT NULL DEFAULT '',
  requires_live_check INTEGER NOT NULL DEFAULT 0,
  priority INTEGER NOT NULL DEFAULT 100
);

CREATE INDEX IF NOT EXISTS idx_verify_sources_domain ON verify_sources(domain, priority);

-- ---------------------------------------------------------------------------
-- Layer 4: offline-baked hybrid-retrieval tables (contract B).
-- Python writes these once per release; the Go runtime only reads them. Absent
-- or empty tables are a supported state (falls back to SQL-only resolution).
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS alias_phonetics (
  entity_id     INTEGER NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL,
  alias_text    TEXT NOT NULL,
  pinyin_full   TEXT NOT NULL,
  pinyin_abbr   TEXT NOT NULL,
  PRIMARY KEY (entity_id, alias_text)
);
CREATE INDEX IF NOT EXISTS idx_phonetics_full ON alias_phonetics(pinyin_full);
CREATE INDEX IF NOT EXISTS idx_phonetics_abbr ON alias_phonetics(pinyin_abbr);

CREATE TABLE IF NOT EXISTS vocab_embeddings (
  token         TEXT PRIMARY KEY,
  idf           REAL NOT NULL,
  vec_int8      BLOB NOT NULL
);

CREATE TABLE IF NOT EXISTS entity_embeddings (
  entity_id     INTEGER PRIMARY KEY REFERENCES entities(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL,
  model_id      TEXT NOT NULL,
  dim           INTEGER NOT NULL DEFAULT 128,
  scale         REAL NOT NULL,
  vec_int8      BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_entity_embeddings_kind ON entity_embeddings(kind);
