# SC Search 离线索引增强工厂

仅在**构建期 / CI**运行，普通玩家机器不需要 Python。产物幂等写入 `data/sc_knowledge.sqlite`：

| 表 / 字段 | 内容 | Go 运行时用途 |
| :--- | :--- | :--- |
| `location_directory.ancestry_path/depth` | 四级空间拓扑树 | 行星子树卷取与地点层级检索 |
| `alias_phonetics` | 全拼 + 首字母（多音字展开） | 中文拼音 / 错字模糊召回 |
| `vocab_embeddings` | 128d int8 子词向量词表 | 纯 Go 查询编码 |
| `entity_embeddings` | 128d int8 实体向量 | 余弦 Top-K 混合召回 |
| `item_profiles`（补齐/归类） | 辅助归类遗留装备条目（主数据已由 Go `ingest sync scw-items` + `consolidate` 原生物化） | `sc_filter_entities(kind="item")` |

## 运行方式

```bash
# 在仓库根目录直接运行（零第三方依赖即可回退运行；装 pypinyin 效果更佳）
PYTHONPATH=tools/offline python3 -m sc_offline.cli enhance-all --db data/sc_knowledge.sqlite
```

或使用 `uv`：

```bash
cd tools/offline
uv sync                 # 或：uv sync --extra models
uv run sc-offline enhance-all --db ../../data/sc_knowledge.sqlite
```

没有 `pypinyin` / `numpy` / `onnxruntime` 时会自动使用**确定性纯 Python 回退**（哈希子词向量 + 内置多音字表），仍可完整跑通并写库；CI（[`.github/workflows/db_snapshot.yml`](../../.github/workflows/db_snapshot.yml)）会在 `consolidate` 后自动执行 `enhance-all`。

## 子命令

```bash
uv run sc-offline topology     --db DB
uv run sc-offline phonetics    --db DB
uv run sc-offline vectors      --db DB --dim 128 [--model model.onnx]
uv run sc-offline enhance-all  --db DB
uv run sc-offline status       --db DB
```

## 向量存储契约

```sql
alias_phonetics(entity_id, kind, alias_text, pinyin_full, pinyin_abbr)
vocab_embeddings(token, idf, vec_int8)          -- vec_int8 长度 = dim
entity_embeddings(entity_id, kind, model_id, dim, scale, vec_int8)
```

`vec_int8` 为带符号 int8 的原始字节（Python `bytes([q & 0xFF ...])`，Go `[]int8`），长度严格等于 `dim`。

## 测试

```bash
PYTHONPATH=tools/offline python3 -m unittest discover -s tools/offline/tests -v
```

测试不依赖任何第三方包，覆盖：SQLite 写入、脏名过滤、拼音多音字、量化向量格式、拓扑树与离线评测工具。
