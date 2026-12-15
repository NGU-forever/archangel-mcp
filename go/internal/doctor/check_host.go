package doctor

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type hostConfig struct {
	path   string
	label  string
	exists bool
	fatal  bool
	names  map[string]bool
	issues []string
}

type hostConfigPath struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}

func checkHostConflict(e *env) Check {
	home := e.opts.HomeDir
	work := e.opts.WorkDir
	paths := []hostConfigPath{
		{Path: filepath.Join(work, ".mcp.json"), Label: "当前目录 .mcp.json"},
		{Path: filepath.Join(home, ".cursor", "mcp.json"), Label: "Cursor ~/.cursor/mcp.json"},
		{Path: filepath.Join(home, ".workbuddy", "mcp.json"), Label: "WorkBuddy ~/.workbuddy/mcp.json"},
	}
	hosts := make([]hostConfig, 0, len(paths))
	for _, p := range paths {
		hosts = append(hosts, scanHostConfig(p.Path, p.Label, work))
	}
	entries := 0
	fatalIssues := []string{}
	softIssues := []string{}
	active := []string{}
	for _, h := range hosts {
		if !h.exists || (len(h.names) == 0 && len(h.issues) == 0) {
			continue
		}
		if len(h.names) > 0 {
			entries += len(h.names)
			active = append(active, h.label)
		}
		for _, msg := range h.issues {
			if h.fatal {
				fatalIssues = append(fatalIssues, h.label+": "+msg)
			} else {
				softIssues = append(softIssues, h.label+": "+msg)
			}
		}
	}
	data := map[string]any{"files": paths, "sc_search_entries": entries, "active_hosts": active}
	if len(fatalIssues) > 0 {
		return Check{Name: "Host Conflict Check", Status: StatusFail, Detail: strings.Join(fatalIssues, "；"), Fix: "删除僵尸 sc-search 条目，或运行 sc-search install 重新指向当前二进制/数据库", Data: data}
	}
	if len(softIssues) > 0 {
		return Check{Name: "Host Conflict Check", Status: StatusWarn, Detail: strings.Join(softIssues, "；"), Fix: "修正宿主配置 JSON，或移除无效的 sc-search 条目", Data: data}
	}
	if entries > 1 {
		return Check{Name: "Host Conflict Check", Status: StatusWarn, Detail: fmt.Sprintf("%d 个宿主配置同时注册了 sc-search（%s），同名条目可能造成旧路径优先", entries, strings.Join(active, ", ")), Fix: "只保留一个宿主配置，其余移除 sc-search 条目", Data: data}
	}
	if entries == 0 {
		return Check{Name: "Host Conflict Check", Status: StatusOK, Detail: "未发现 .mcp.json / Cursor / WorkBuddy 的 sc-search 手动条目（或已全部清理）", Data: data}
	}
	return Check{Name: "Host Conflict Check", Status: StatusOK, Detail: fmt.Sprintf("检查 3 个宿主配置，sc-search 条目路径均有效（%s）", strings.Join(active, ", ")), Data: data}
}

func scanHostConfig(path, label, baseDir string) hostConfig {
	h := hostConfig{path: path, label: label, names: map[string]bool{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		return h
	}
	h.exists = true
	servers, err := parseMCPServers(raw)
	if err != nil {
		h.issues = append(h.issues, fmt.Sprintf("%s JSON 无法解析: %v", path, err))
		return h
	}
	for name, entry := range servers {
		if !strings.Contains(strings.ToLower(name), "sc-search") {
			continue
		}
		h.names[name] = true
		if messages := entryIssues(entry, baseDir); len(messages) > 0 {
			h.fatal = true
			h.issues = append(h.issues, messages...)
		}
	}
	return h
}

func parseMCPServers(raw []byte) (map[string]map[string]any, error) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	rawServers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return map[string]map[string]any{}, nil
	}
	out := map[string]map[string]any{}
	for name, value := range rawServers {
		if entry, ok := value.(map[string]any); ok {
			out[name] = entry
		}
	}
	return out, nil
}

func entryIssues(entry map[string]any, baseDir string) []string {
	command := strings.TrimSpace(fmt.Sprint(entry["command"]))
	if command == "" || command == "<nil>" {
		return []string{"sc-search 条目缺少 command"}
	}
	issues := []string{}
	if message := commandIssue(command, baseDir); message != "" {
		issues = append(issues, message)
	}
	if env, ok := entry["env"].(map[string]any); ok {
		if dbPath := strings.TrimSpace(fmt.Sprint(env["SC_SEARCH_DB"])); dbPath != "" && dbPath != "<nil>" && !fileExists(dbPath) {
			issues = append(issues, fmt.Sprintf("SC_SEARCH_DB 指向已删除路径: %s", dbPath))
		}
	}
	return issues
}

func commandIssue(command, baseDir string) string {
	base := strings.ToLower(filepath.Base(command))
	switch base {
	case "npx", "npx.cmd", "node", "node.exe", "uvx", "bunx":
		return ""
	}
	if filepath.IsAbs(command) {
		if !fileExists(command) {
			return fmt.Sprintf("command 指向已删除路径: %s", command)
		}
		return ""
	}
	if strings.ContainsAny(command, `/\`) {
		candidate := command
		if baseDir != "" {
			candidate = filepath.Join(baseDir, command)
		}
		if !fileExists(candidate) {
			return fmt.Sprintf("command 指向已删除路径: %s", command)
		}
		return ""
	}
	if strings.HasPrefix(base, "sc-search") {
		if _, err := exec.LookPath(command); err != nil {
			return fmt.Sprintf("PATH 中找不到 command: %s", command)
		}
	}
	return ""
}
