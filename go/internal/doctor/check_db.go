package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var profileTables = []string{
	"ship_profiles", "mission_profiles", "blueprint_profiles", "item_profiles",
}

func checkKnowledgeDB(e *env) Check {
	path := e.opts.DBPath
	data := map[string]any{"path": path}
	if path == "" {
		return Check{Name: "Knowledge DB", Status: StatusFail, Detail: "未找到知识库（SC_SEARCH_DB / config.db_path / Release data 目录均为空）", Fix: "sc-search install --db /path/to/sc_knowledge.sqlite", Data: data}
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return Check{Name: "Knowledge DB", Status: StatusFail, Detail: fmt.Sprintf("SQLite 不存在: %s", path), Fix: "解压 Release 的 data/sc_knowledge.sqlite，或运行 sc-search install --db <path>", Data: data}
	}
	data["size_bytes"] = st.Size()
	data["size_mb"] = fmt.Sprintf("%.1f MB", float64(st.Size())/(1024*1024))
	if e.conn == nil {
		return Check{Name: "Knowledge DB", Status: StatusFail, Detail: fmt.Sprintf("SQLite 无法以只读方式打开: %s", path), Fix: "确认文件是完整 SQLite（可运行 sqlite3 <path> 'SELECT 1'）", Data: data}
	}
	counts := map[string]int{}
	var entities int
	if err := e.conn.QueryRow(`SELECT COUNT(*) FROM entities`).Scan(&entities); err != nil {
		return Check{Name: "Knowledge DB", Status: StatusFail, Detail: fmt.Sprintf("entities 表不可读: %v", err), Fix: "知识库疑似损坏，重新解压/同步 Release 数据库", Data: data}
	}
	data["entities"] = entities
	missing := []string{}
	zero := []string{}
	for _, table := range profileTables {
		if !tableExists(e, table) {
			missing = append(missing, table)
			continue
		}
		var n int
		if err := e.conn.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			return Check{Name: "Knowledge DB", Status: StatusFail, Detail: fmt.Sprintf("%s 表不可读: %v", table, err), Fix: "重建知识库（ingest consolidate）", Data: data}
		}
		counts[table] = n
		if n == 0 {
			zero = append(zero, table)
		}
	}
	data["profiles"] = counts
	if entities == 0 {
		return Check{Name: "Knowledge DB", Status: StatusFail, Detail: fmt.Sprintf("SQLite 可读但 entities=0: %s", path), Fix: "数据库为空，重新解压 Release 或运行 sync_all", Data: data}
	}
	if len(missing) > 0 || len(zero) > 0 {
		return Check{
			Name: "Knowledge DB", Status: StatusWarn,
			Detail: fmt.Sprintf("SQLite 可读，entities=%d；profile 缺口: missing=%s zero=%s", entities, strings.Join(missing, ","), strings.Join(zero, ",")),
			Fix:    "运行 ingest consolidate；item_profiles 由离线工厂（Module 2）补齐",
			Data:   data,
		}
	}
	return Check{Name: "Knowledge DB", Status: StatusOK, Detail: fmt.Sprintf("SQLite=%s（%s），entities=%d，4 张 profile 表齐全", path, data["size_mb"], entities), Data: data}
}

func tableExists(e *env, table string) bool {
	var n int
	err := e.conn.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n)
	return err == nil && n > 0
}

func dataDirForDB(dbPath string) string {
	if dbPath == "" {
		return ""
	}
	return filepath.Dir(dbPath)
}
