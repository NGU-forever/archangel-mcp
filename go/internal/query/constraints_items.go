package query

import (
	"regexp"
	"strings"
)

var (
	itemFilterCueRE = regexp.MustCompile(`(?i)(有哪些|哪些|哪款|哪件|哪把好|哪把|哪个好|最高|怎么弄|什么属性|筛选|列表|条件|以内|以上|以下|最便宜|最贵|多少钱|在哪买|哪里买|能买|可以买|推荐|价格)`)
	itemSizeRE      = regexp.MustCompile(`(?i)\bs\s*(\d{1,2})\b`)
	itemGradeRE     = regexp.MustCompile(`(?i)(?:grade\s*([a-d])|([a-d])\s*级)`)
	itemTypeWordRE  = regexp.MustCompile(`(?i)(护盾|量子引擎|量子|发电机|冷却器|舰炮|机炮|步枪|机枪|冲锋枪|手枪|霰弹枪|狙击枪|护甲|头盔|胸甲|采矿激光|激光头|导弹|鱼雷|gadget|打捞|工具|配件|组件)`)
)

var itemClassREs = []struct {
	re    *regexp.Regexp
	value string
}{
	{regexp.MustCompile(`(?i)(军用|军规|military)`), "Military"},
	{regexp.MustCompile(`(?i)(隐身|潜行|stealth)`), "Stealth"},
	{regexp.MustCompile(`(?i)(工业|industrial)`), "Industrial"},
	{regexp.MustCompile(`(?i)(民用|商用|civilian)`), "Civilian"},
	{regexp.MustCompile(`(?i)(竞赛|竞速|competition)`), "Competition"},
}

// extractItemFilterConstraints is gated so a plain lookup ("视差步枪是什么")
// does not silently turn into an attribute filter and change routing.
func hasItemFilterConstraints(constraints map[string]any) bool {
	for _, key := range []string{"item_type", "size", "grade", "class"} {
		if value, ok := constraints[key]; ok && value != nil {
			return true
		}
	}
	return false
}

func itemFilterSignal(q string) bool {
	return itemFilterCueRE.MatchString(q) || itemSizeRE.MatchString(q) || itemGradeRE.MatchString(q)
}

func extractItemFilterConstraints(q string, out map[string]any) {
	if out == nil {
		return
	}
	_, hasType := out["item_type"]
	if !hasType && !itemTypeWordRE.MatchString(q) {
		return
	}
	sizeRe := itemSizeRE.FindStringSubmatch(q)
	gradeRe := itemGradeRE.FindStringSubmatch(q)
	if !itemFilterCueRE.MatchString(q) && sizeRe == nil && gradeRe == nil {
		return
	}
	if sizeRe != nil {
		if size := atoiSafe(sizeRe[1]); size > 0 {
			out["size"] = size
		}
	}
	if gradeRe != nil {
		grade := gradeRe[1]
		if grade == "" {
			grade = gradeRe[2]
		}
		if grade != "" {
			out["grade"] = upperASCII(grade)
		}
	}
	for _, class := range itemClassREs {
		if class.re.MatchString(q) {
			if _, exists := out["class"]; !exists {
				out["class"] = class.value
			}
			break
		}
	}
}

func isItemSizeToken(token string) bool {
	text := upperASCII(strings.TrimSpace(token))
	if len(text) < 2 || text[0] != 'S' {
		return false
	}
	for _, r := range text[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func atoiSafe(text string) int {
	value := 0
	for _, r := range text {
		if r < '0' || r > '9' {
			return 0
		}
		value = value*10 + int(r-'0')
	}
	return value
}

func upperASCII(text string) string {
	out := []rune(text)
	for i, r := range out {
		if r >= 'a' && r <= 'z' {
			out[i] = r - 'a' + 'A'
		}
	}
	return string(out)
}
