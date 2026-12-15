package query

import (
	"database/sql"

	"github.com/frankxiong/sc-search/internal/operators"
)

// Type aliases keep every existing query.* caller source-compatible after the
// deterministic operators moved to internal/operators.
type CompareResult = operators.CompareResult
type TradePlanOpts = operators.TradePlanOpts
type TradeRoute = operators.TradeRoute
type TradePlanResult = operators.TradePlanResult

func CompareEntities(db *sql.DB, kind string, rawNames []string) (*CompareResult, error) {
	return operators.CompareEntities(db, kind, rawNames)
}

func PlanTradeRoutes(db *sql.DB, opts TradePlanOpts) (*TradePlanResult, error) {
	return operators.PlanTradeRoutes(db, opts)
}

// init wires query's public helpers into operators so the import graph stays
// acyclic (query -> operators).
func init() {
	operators.RegisterQueryHooks(operators.QueryHooks{
		ResolveName: func(db *sql.DB, raw string) ([]map[string]any, error) {
			return ResolveName(db, raw)
		},
		ResolveNameByKinds: func(db *sql.DB, raw string, kinds []string) ([]map[string]any, error) {
			return ResolveNameByKinds(db, raw, kinds)
		},
		EntityFacts:     EntityFacts,
		LiveGameVersion: LiveGameVersion,
		IsStaleVsLive:   IsStaleVsLive,
	})
}
