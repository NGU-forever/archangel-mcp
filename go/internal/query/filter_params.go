package query

// FilterEntitiesParams is the multi-criteria entity filter.
type FilterEntitiesParams struct {
	Kind                string
	Query               string
	LocationType        string
	Faction             string
	RankKeyword         string
	Manufacturer        string
	ExcludeManufacturer string
	System              string
	Career              string
	MinCargoSCU         *float64
	MaxPrice            *float64
	BuyableOnly         bool
	SortBy              string
	Limit               int
	// v0.2 Module 2: ship components / FPS gear.
	ItemType string
	Size     *int
	Grade    string
	Class    string
}
