package memory

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	maxTipTitleRunes = 80
	maxTipBodyRunes  = 500
	tipsHeader       = "# 星际公民实战技巧（SC Search 私有笔记）\n\n"
)

// AppendTip appends one timestamped section to the private TIPS.md. The path
// is always resolved from ResolveTipsPath(); callers cannot pass a path.
func AppendTip(title, body string) (string, error) {
	title = sanitizeLine(title, maxTipTitleRunes)
	body = sanitizeLine(body, maxTipBodyRunes)
	if title == "" {
		return "", errors.New("memory: tip title is required")
	}
	if body == "" {
		return "", errors.New("memory: tip content is required")
	}
	path := ResolveTipsPath()
	if path == "" {
		return "", errors.New("memory: cannot resolve TIPS.md path")
	}
	unlock, err := acquireLock(path)
	if err != nil {
		return "", err
	}
	defer unlock()
	existing, err := readTipFile(path)
	if err != nil {
		return "", err
	}
	section := fmt.Sprintf("### %s (%s)\n- %s\n\n", title, time.Now().Format("2006-01-02"), body)
	if existing == "" {
		existing = tipsHeader
	} else if !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	updated := existing + section
	if len(updated) > maxPrivateFileBytes {
		return "", fmt.Errorf("memory: TIPS.md exceeds %d bytes", maxPrivateFileBytes)
	}
	if err := atomicWriteFile(path, []byte(updated), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func readTipFile(path string) (string, error) {
	raw, err := readFileLimited(path, maxPrivateFileBytes)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n"), nil
}
