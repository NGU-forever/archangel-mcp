package operators

import (
	"database/sql"
	"errors"
)

// QueryHooks injects the query-layer lookups operators depend on. query's
// compat layer registers them from init, which keeps the import graph acyclic
// (query -> operators) while avoiding any widening of query's public API.
type QueryHooks struct {
	ResolveName        func(db *sql.DB, raw string) ([]map[string]any, error)
	ResolveNameByKinds func(db *sql.DB, raw string, kinds []string) ([]map[string]any, error)
	EntityFacts        func(db *sql.DB, idOrName, detail string) (map[string]any, error)
	LiveGameVersion    func(db *sql.DB) (string, error)
	IsStaleVsLive      func(live, sourceVer string) bool
}

var (
	hooks         QueryHooks
	errHooksUnset = errors.New("operators: query hooks not registered")
)

// RegisterQueryHooks wires query's public helpers into operators. It is called
// exactly once during query package initialization.
func RegisterQueryHooks(h QueryHooks) { hooks = h }

func resolveName(db *sql.DB, name string) ([]map[string]any, error) {
	if hooks.ResolveName == nil {
		return nil, errHooksUnset
	}
	return hooks.ResolveName(db, name)
}

func resolveNameByKinds(db *sql.DB, name string, kinds []string) ([]map[string]any, error) {
	if hooks.ResolveNameByKinds == nil {
		return nil, errHooksUnset
	}
	return hooks.ResolveNameByKinds(db, name, kinds)
}

func entityFacts(db *sql.DB, idOrName, detail string) (map[string]any, error) {
	if hooks.EntityFacts == nil {
		return nil, errHooksUnset
	}
	return hooks.EntityFacts(db, idOrName, detail)
}

func liveGameVersion(db *sql.DB) (string, error) {
	if hooks.LiveGameVersion == nil {
		return "", errHooksUnset
	}
	return hooks.LiveGameVersion(db)
}

func isStaleVsLive(live, sourceVer string) bool {
	if hooks.IsStaleVsLive == nil {
		return false
	}
	return hooks.IsStaleVsLive(live, sourceVer)
}
