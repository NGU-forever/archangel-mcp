package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/mechanics"
)

func promptCardSnippet(topic string) string {
	cards := mechanics.Search(topic, "", 1)
	if len(cards) == 0 {
		return ""
	}
	c := cards[0]
	return fmt.Sprintf("### 内嵌游戏机制因果卡：%s (`%s`)\n\n%s\n", c.Title, c.Topic, c.Body)
}

func userPromptResult(desc, text string) *mcp.GetPromptResult {
	return &mcp.GetPromptResult{
		Description: desc,
		Messages: []*mcp.PromptMessage{
			{
				Role:    "user",
				Content: &mcp.TextContent{Text: text},
			},
		},
	}
}

func argOrDefault(args map[string]string, key, fallback string) string {
	if v := strings.TrimSpace(args[key]); v != "" {
		return v
	}
	return fallback
}

func registerPrompts(server *mcp.Server, d serverDeps) {
	server.AddPrompt(&mcp.Prompt{
		Name:        "ship_loadout",
		Title:       "舰船完整配装与预算清单",
		Description: "根据船型、用途与预算，结合舰船挂载点与本地全量组件库及店铺价格，输出分槽位配装方案与总花费。",
		Arguments: []*mcp.PromptArgument{
			{Name: "ship", Description: "舰船名称或常用黑话（如 Cutlass Black / 黑弯刀）", Required: true},
			{Name: "role", Description: "用途方向（PvE / PvP / 隐身 / 跑商 / 综合）", Required: false},
			{Name: "budget_auec", Description: "可选预算上限（aUEC）", Required: false},
		},
	}, handleShipLoadoutPrompt)

	server.AddPrompt(&mcp.Prompt{
		Name:        "mining_plan",
		Title:       "挖矿路线、配置与精炼规划",
		Description: "结合采矿船型与目标（卖矿赚钱 / 冲蓝图高品质材料），给出采矿头/模组配置、RS 信号速查与精炼站加成建议。",
		Arguments: []*mcp.PromptArgument{
			{Name: "ship", Description: "采矿载具（手挖 / ROC / Prospector / Golem / MOLE）", Required: false},
			{Name: "goal", Description: "目标（卖矿赚钱 / 冲蓝图高品质材料）", Required: false},
		},
	}, handleMiningPlanPrompt)

	server.AddPrompt(&mcp.Prompt{
		Name:        "ship_buy_advisor",
		Title:       "买船 / 租船与成长路线顾问",
		Description: "按预算与玩法偏好筛选舰船，并对比游戏内买船价与日租价回本周期。",
		Arguments: []*mcp.PromptArgument{
			{Name: "budget_auec", Description: "当前预算（aUEC，如 3000000）", Required: true},
			{Name: "playstyle", Description: "主要玩法（战斗 / 跑商 / 挖矿 / 拆船 / 多功能）", Required: false},
		},
	}, handleShipBuyPrompt)

	server.AddPrompt(&mcp.Prompt{
		Name:        "trade_route",
		Title:       "跑商路线与风险收益规划",
		Description: "根据货船货舱、本金与星系偏好规划高利润跑商路线并附带风险避坑。",
		Arguments: []*mcp.PromptArgument{
			{Name: "ship", Description: "货船名称或货舱容量（如 Taurus / C2 / 174 SCU）", Required: true},
			{Name: "capital_auec", Description: "可用本金（aUEC，可选）", Required: false},
			{Name: "system", Description: "目标星系（Stanton / Pyro / 不限）", Required: false},
		},
	}, handleTradeRoutePrompt)

	server.AddPrompt(&mcp.Prompt{
		Name:        "patch_brief",
		Title:       "版本更新速览与赚钱/配装影响",
		Description: "基于本地最新（或指定版本）Alpha Patch Notes 与数据库新鲜度，用老玩家视角解读版本核心变化。",
		Arguments: []*mcp.PromptArgument{
			{Name: "version", Description: "可选版本号（如 4.10.3 / 5.0.0，留空默认最新）", Required: false},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return d.handlePatchBriefPrompt(req)
	})
}

func handleShipLoadoutPrompt(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	ship := strings.TrimSpace(req.Params.Arguments["ship"])
	if ship == "" {
		return nil, fmt.Errorf("missing required argument: ship")
	}
	role := argOrDefault(req.Params.Arguments, "role", "综合 PvE")
	budget := argOrDefault(req.Params.Arguments, "budget_auec", "不限")
	text := fmt.Sprintf(
		"请为《星际公民》舰船 **%s** 设计一套 **%s** 配装方案（预算：%s）。\n\n"+
			"### 执行步骤（已跳过 sc_mechanics，直接并行取数）\n"+
			"1. 先调用 `sc_entity_facts(name_or_id=%q)` 获取该船的 `hardpoints_json` 挂载点规格（护盾/量子引擎/发电/冷却/武器尺寸与数量）。\n"+
			"2. 按挂点尺寸并行调用 `sc_filter_entities(kind=\"item\", item_type=..., size=..., buyable_only=true)` 查询核心组件参数、最低购买价与店铺。\n"+
			"3. 按槽位输出清晰配装表（型号 / 级别 / 核心参数 / 购买店铺 / 预估总价），并用 2~3 句老玩家视角补充取舍与避坑。\n\n%s",
		ship, role, budget, ship, promptCardSnippet("ship_loadout"),
	)
	return userPromptResult("Star Citizen ship loadout workflow", text), nil
}

func handleMiningPlanPrompt(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	ship := argOrDefault(req.Params.Arguments, "ship", "Prospector")
	goal := argOrDefault(req.Params.Arguments, "goal", "卖矿赚钱")
	text := fmt.Sprintf(
		"请为我规划一套《星际公民》挖矿方案：载具 **%s**，核心目标 **%s**。\n\n"+
			"### 执行步骤（已内嵌挖矿因果卡与 RS 信号速查）\n"+
			"1. 并行调用 `sc_entity_facts(name_or_id=%q)`、`sc_filter_entities(kind=\"item\", item_type=\"WeaponMining\")`、`sc_filter_entities(kind=\"item\", item_type=\"MiningModifier\")` 核实矿船与采矿头/模组配置。\n"+
			"2. 调用 `sc_entity_facts(name_or_id=\"Quantainium (Raw)\")` 或目标矿石查 `refinery_top_stations` 精炼站产率加成，并用 `sc_best_prices` 查精炼后参考卖价。\n"+
			"3. 输出「载具与采矿头配置 → RS 信号识别与选岩 → 精炼站与精炼方式建议 → 最终出货路线」，并说明哪些实时矿区热图需去外站核对。\n\n%s",
		ship, goal, ship, promptCardSnippet("mining_and_crafting"),
	)
	return userPromptResult("Star Citizen mining & refining workflow", text), nil
}

func handleShipBuyPrompt(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	budget := strings.TrimSpace(req.Params.Arguments["budget_auec"])
	if budget == "" {
		return nil, fmt.Errorf("missing required argument: budget_auec")
	}
	style := argOrDefault(req.Params.Arguments, "playstyle", "多功能")
	text := fmt.Sprintf(
		"我的《星际公民》当前预算为 **%s aUEC**，主要想玩 **%s**，请给我推荐最值得买或先租过渡的舰船。\n\n"+
			"### 执行步骤\n"+
			"1. 调用 `sc_filter_entities(kind=\"ship\", buyable_only=true, max_price=...)` 筛出预算内候选船，并用 `sc_operator(op=\"compare\", ...)` 或 `sc_entity_facts` 对比货舱、挂载点、购买价与日租价（`rent`）。\n"+
			"2. 给出 2~3 个明确推荐（主推 / 性价比过渡 / 先租体验方案），并结合老玩家经验指出常见避坑。\n\n%s",
		budget, style, promptCardSnippet("ship_buying_and_progression"),
	)
	return userPromptResult("Star Citizen ship buying & rental advisor", text), nil
}

func handleTradeRoutePrompt(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	ship := strings.TrimSpace(req.Params.Arguments["ship"])
	if ship == "" {
		return nil, fmt.Errorf("missing required argument: ship")
	}
	capital := argOrDefault(req.Params.Arguments, "capital_auec", "不限")
	sys := argOrDefault(req.Params.Arguments, "system", "Stanton")
	text := fmt.Sprintf(
		"请为《星际公民》货船 **%s** 规划跑商路线（本金：**%s aUEC**，偏好星系：**%s**）。\n\n"+
			"### 执行步骤\n"+
			"1. 如需确认货舱容量，先调 `sc_entity_facts(name_or_id=%q)` 查 `cargo_scu`。\n"+
			"2. 调用 `sc_operator(op=\"trade_plan\", ...)` 生成候选跑商路线，并关注 `meta.coverage` 与价格版本新鲜度。\n"+
			"3. 输出 2~3 条高利润路线（起终点 / 商品 / 单趟预估利润），并补充货梯、海盗风险与库存核对建议。\n\n%s",
		ship, capital, sys, ship, promptCardSnippet("trading_and_hauling"),
	)
	return userPromptResult("Star Citizen trade route planner", text), nil
}

func (d serverDeps) handlePatchBriefPrompt(req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	ver := strings.TrimSpace(req.Params.Arguments["version"])
	notesText := ""
	if res, err := d.readPatchNotes(uriPatchNotesLatest, ver); err == nil && len(res.Contents) > 0 {
		notesText = res.Contents[0].Text
	}
	label := "最新 Live 版本"
	if ver != "" {
		label = "Alpha " + ver
	}
	var b strings.Builder
	fmt.Fprintf(&b, "请结合以下《星际公民》**%s** 的本地 Patch Notes 摘要，用老玩家视角为我总结：\n", label)
	b.WriteString("1. 最值得关注的 3~5 项玩法/系统变动；\n")
	b.WriteString("2. 对当前赚钱路线（跑商/挖矿/任务）与配装选型的实际影响；\n")
	b.WriteString("3. 如本地摘要未覆盖细节或价格有滞后，明确指出该去哪些外站核对。\n\n")
	if notesText != "" {
		b.WriteString(notesText)
	} else {
		b.WriteString("（本地未找到对应版本 Patch Notes，请结合 `sc://meta/status` 说明现状并引导用户通过 `sc-search update --db` 或外站核对。）\n")
	}
	return userPromptResult("Star Citizen patch brief workflow", b.String()), nil
}
