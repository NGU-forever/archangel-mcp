package doctor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func checkPrivateMemory(e *env) Check {
	tips := resolvePrivate("SC_SEARCH_TIPS", e.config.TipsPath, e.opts, "TIPS.md")
	aliases := resolvePrivate("SC_SEARCH_USER_ALIASES", e.config.UserAliasesPath, e.opts, "user_aliases.json")
	data := map[string]any{"tips_path": tips, "aliases_path": aliases}
	problems := []string{}
	if tips != "" {
		if msg := validateTips(tips); msg != "" {
			problems = append(problems, msg)
		}
	}
	if aliases != "" {
		if msg := validateAliases(aliases); msg != "" {
			problems = append(problems, msg)
		}
	}
	if len(problems) > 0 {
		return Check{Name: "Private Memory", Status: StatusFail, Detail: strings.Join(problems, "；"), Fix: "修正 TIPS.md / user_aliases.json（JSON 需补全逗号或括号后重跑）", Data: data}
	}
	if tips == "" && aliases == "" {
		return Check{Name: "Private Memory", Status: StatusOK, Detail: "未发现 TIPS.md / user_aliases.json（两者均为可选私有层）", Data: data}
	}
	return Check{Name: "Private Memory", Status: StatusOK, Detail: fmt.Sprintf("私有记忆可解析：tips=%s aliases=%s", displayOrNone(tips), displayOrNone(aliases)), Data: data}
}

func resolvePrivate(envKey, configPath string, opts Options, name string) string {
	candidates := []string{strings.TrimSpace(os.Getenv(envKey)), configPath}
	if dir := dataDirForDB(opts.DBPath); dir != "" {
		candidates = append(candidates, filepath.Join(dir, name), filepath.Join(filepath.Dir(dir), name))
	}
	if opts.Root != "" {
		candidates = append(candidates, filepath.Join(opts.Root, name), filepath.Join(opts.Root, "data", name))
	}
	if opts.WorkDir != "" {
		candidates = append(candidates, filepath.Join(opts.WorkDir, name))
	}
	return firstExisting(candidates...)
}

func validateTips(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("TIPS.md 不可读: %s (%v)", path, err)
	}
	if len(raw) == 0 {
		return fmt.Sprintf("TIPS.md 为空: %s", path)
	}
	if !utf8.Valid(raw) {
		return fmt.Sprintf("TIPS.md 含非法 UTF-8 字节: %s", path)
	}
	return ""
}

func validateAliases(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("user_aliases.json 不可读: %s (%v)", path, err)
	}
	if len(raw) == 0 {
		return fmt.Sprintf("user_aliases.json 为空: %s", path)
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Sprintf("user_aliases.json 语法错误 %s 第 %s 行第 %s 列: %v", path, lineOf(raw, jsonOffset(err)), columnOf(raw, jsonOffset(err)), err)
	}
	switch value.(type) {
	case map[string]any, []any:
		return ""
	default:
		return fmt.Sprintf("user_aliases.json 顶层必须是对象或数组: %s", path)
	}
}

func jsonOffset(err error) int64 {
	var syn *json.SyntaxError
	if errors.As(err, &syn) {
		return syn.Offset
	}
	var typ *json.UnmarshalTypeError
	if errors.As(err, &typ) {
		return typ.Offset
	}
	return 0
}

func lineOf(raw []byte, offset int64) string {
	if offset <= 1 {
		return "1"
	}
	end := int(offset)
	if end > len(raw) {
		end = len(raw)
	}
	return fmt.Sprint(1 + strings.Count(string(raw[:end-1]), "\n"))
}

func columnOf(raw []byte, offset int64) string {
	if offset <= 1 {
		return "1"
	}
	end := int(offset)
	if end > len(raw) {
		end = len(raw)
	}
	last := strings.LastIndexByte(string(raw[:end-1]), '\n')
	return fmt.Sprint(end - last - 1)
}

func displayOrNone(path string) string {
	if path == "" {
		return "(none)"
	}
	return path
}
