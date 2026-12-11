# SC Search 离线增强工厂（v0.2 Module 2）

仅在**构建期 / CI**运行，玩家机器不需要 Python。产物幂等写入 `data/sc_knowledge.sqlite`：

| 表 | 内容 | Go 运行时用途 |
| :--- | :--- | :--- |
| `item_profiles` | 舰载组件 / FPS 武器护甲宽表 | `sc_filter_entities(kind="item")` |
| `location_directory.ancestry_path/depth` | 四级空间树 | 行星子树卷取 |
| `alias_phonetics` | 全拼 + 首字母（多音字展开） | 拼音/错字召回 |
| `vocab_embeddings` | 128d int8 子词向量词表 | 纯 Go 查询编码 |
| `entity_embeddings` | 128d int8 实体向量 | 余弦 Top-K |

## 安装与运行

```bash
cd tools/offline
uv sync                 # 或：uv sync --extra models
uv run sc-offline enhance-all --db ../../data/sc_knowledge.sqlite \
  --items items.jsonl --terminals uex_terminals.jsonl
```

没有 `pypinyin` / `numpy` / `onnxruntime` 时会自动使用**确定性纯 Python 回退**（哈希子词向量 + 内置多音字表），
仍然可以完整跑通并写库；生产环境建议安装 `pypinyin` 与 `--extra models` 以使用真实蒸馏模型。

## 子命令

```bash
uv run sc-offline items     --db DB --input items.jsonl
uv run sc-offline topology  --db DB --input uex_terminals.jsonl
uv run sc-offline phonetics --db DB
uv run sc-offline vectors   --db DB --dim 128 [--model model.onnx]
uv run sc-offline enhance-all --db DB --items items.jsonl --terminals terminals.jsonl
uv run sc-offline eval      --bin ../../go/sc-search --db DB \
  --benchmark ../../eval/v02_benchmark.jsonl --out report.md
uv run sc-offline eval      --benchmark ../../eval/v02_benchmark.jsonl --dry-run
uv run sc-offline status    --db DB
```

`eval` 通过 `sc-search ask --jsonl` 批量执行 120+ 题，输出各分桶准确率、单轮收敛率、载荷字节/Token、P50/P95/P99 延迟 Markdown 报告。

## 数据契约

严格遵循总纲 **契约 B**：

```sql
alias_phonetics(entity_id, kind, alias_text, pinyin_full, pinyin_abbr)
vocab_embeddings(token, idf, vec_int8)          -- vec_int8 长度 = dim
entity_embeddings(entity_id, kind, model_id, dim, scale, vec_int8)
```

`vec_int8` 为带符号 int8 的原始字节（Python `bytes([q & 0xFF ...])`，Go `[]int8`），长度严格等于 `dim`。

## 测试

```bash
cd tools/offline
python3 -m unittest discover -s tests -v
```

测试不依赖任何第三方包，覆盖：SQLite 写入、脏名过滤、拼音多音字、量化向量格式、拓扑树、评测报告。
