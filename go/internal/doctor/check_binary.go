package doctor

import (
	"fmt"
	"os"
	"runtime"
	"strings"
)

func checkBinaryConfig(e *env) Check {
	cfgPath := e.opts.ConfigPath
	cfgExists := false
	if cfgPath != "" {
		if st, err := os.Stat(cfgPath); err == nil && !st.IsDir() {
			cfgExists = true
		}
	}
	data := map[string]any{
		"version":           e.opts.Version,
		"os":                runtime.GOOS,
		"arch":              runtime.GOARCH,
		"config_path":       cfgPath,
		"config_exists":     cfgExists,
		"config_registered": e.cfgOK,
		"bin_path":          e.opts.BinaryPath,
		"config_bin_path":   e.config.BinPath,
	}
	switch {
	case !cfgExists:
		return Check{
			Name: "Binary & Config", Status: StatusWarn,
			Detail: fmt.Sprintf("sc-search %s (%s/%s)；全局 config 尚未注册: %s", e.opts.Version, runtime.GOOS, runtime.GOARCH, cfgPath),
			Fix:    "sc-search install   # 写入 ~/.config/sc-search/config.json 并注册用户级入口",
			Data:   data,
		}
	case !e.cfgOK:
		return Check{
			Name: "Binary & Config", Status: StatusFail,
			Detail: fmt.Sprintf("config 已存在但无法解析: %s（%v）", cfgPath, e.cfgErr), Fix: "删除或修正该 JSON 后重跑 sc-search install", Data: data,
		}
	case e.config.BinPath != "" && !fileExists(e.config.BinPath):
		return Check{
			Name: "Binary & Config", Status: StatusWarn,
			Detail: fmt.Sprintf("config 指向的二进制已不存在: %s", e.config.BinPath),
			Fix:    "sc-search install   # 用当前可执行文件刷新 config.json",
			Data:   data,
		}
	default:
		return Check{
			Name: "Binary & Config", Status: StatusOK,
			Detail: fmt.Sprintf("sc-search %s (%s/%s)；config=%s；bin=%s", e.opts.Version, runtime.GOOS, runtime.GOARCH, cfgPath, firstNonEmpty(e.config.BinPath, e.opts.BinaryPath)),
			Data:   data,
		}
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func fileExists(path string) bool {
	st, err := os.Stat(expandHome(path))
	return err == nil && !st.IsDir()
}
