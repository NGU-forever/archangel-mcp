package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/frankxiong/sc-search/internal/query"
)

func checkFreshness(ctx context.Context, e *env) Check {
	_ = ctx
	if e.conn == nil {
		return Check{Name: "Data Freshness & Overlay", Status: StatusWarn, Detail: "知识库未打开，跳过新鲜度检查", Data: map[string]any{}}
	}
	rows, err := query.DataFreshness(e.conn, "")
	if err != nil {
		return Check{Name: "Data Freshness & Overlay", Status: StatusWarn, Detail: fmt.Sprintf("读取 ingest_runs 失败: %v", err), Fix: "sc-search ingest status", Data: map[string]any{}}
	}
	sources := map[string]map[string]any{}
	for _, row := range rows {
		src := field(row, "source")
		sources[src] = row
	}
	scmdb := sources["scmdb"]
	uex := sources["uex"]
	live := query.ShortLiveLabel(field(scmdb, "game_version"))
	priceVer := query.ShortLiveLabel(field(uex, "game_version"))
	data := map[string]any{
		"scmdb_version": live, "scmdb_synced_at": field(scmdb, "finished_at"),
		"uex_version": priceVer, "uex_synced_at": field(uex, "finished_at"),
		"source_count": len(sources),
	}
	overlay := inspectOverlay(dataDirForDB(e.opts.DBPath))
	data["overlay"] = overlay
	missing := []string{}
	if live == "" {
		missing = append(missing, "scmdb")
	}
	if priceVer == "" {
		missing = append(missing, "uex")
	}
	if len(missing) > 0 {
		return Check{Name: "Data Freshness & Overlay", Status: StatusWarn, Detail: fmt.Sprintf("缺少来源同步记录: %s（scmdb 决定 Live 版本）", strings.Join(missing, ",")), Fix: "sc-search ingest sync scmdb && sc-search ingest sync uex", Data: data}
	}
	if query.IsStaleVsLive(live, priceVer) {
		return Check{
			Name: "Data Freshness & Overlay", Status: StatusWarn,
			Detail: fmt.Sprintf("物价快照 %s 落后 Live %s，建议刷新（overlay=%v）", priceVer, live, overlay["present"]),
			Fix:    "sc-search update   # 或 sc-search ingest sync uex",
			Data:   data,
		}
	}
	if present, _ := overlay["present"].(bool); !present {
		return Check{Name: "Data Freshness & Overlay", Status: StatusWarn, Detail: fmt.Sprintf("Live=%s，物价 %s 已对齐；无 market_overlay.json.gz（可选热更新层）", live, priceVer), Fix: "sc-search update   # 免 Token 拉取 market_overlay", Data: data}
	}
	return Check{Name: "Data Freshness & Overlay", Status: StatusOK, Detail: fmt.Sprintf("Live=%s，物价=%s，overlay 已挂载", live, priceVer), Data: data}
}

func inspectOverlay(dir string) map[string]any {
	out := map[string]any{"present": false, "dir": dir}
	if dir == "" {
		return out
	}
	for _, name := range []string{"market_overlay.json.gz", "market_overlay.json"} {
		path := filepath.Join(dir, name)
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			out["present"] = true
			out["path"] = path
			out["size_bytes"] = st.Size()
			out["game_version"] = overlayVersion(filepath.Join(dir, "manifest.json"))
			return out
		}
	}
	return out
}

func overlayVersion(manifestPath string) string {
	raw, err := os.ReadFile(manifestPath)
	if err != nil || len(raw) > 1<<20 {
		return ""
	}
	var manifest map[string]any
	if json.Unmarshal(raw, &manifest) != nil {
		return ""
	}
	return strings.TrimSpace(field(manifest, "game_version"))
}

func field(row map[string]any, key string) string {
	if row == nil {
		return ""
	}
	v, ok := row[key]
	if !ok || v == nil {
		return ""
	}
	s := fmt.Sprint(v)
	if s == "<nil>" {
		return ""
	}
	return s
}
