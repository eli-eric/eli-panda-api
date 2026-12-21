package pandaapi

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"unicode"
)

// The types below declare only the fields panda-mcp passes on. Everything
// else the API returns, such as prices and order numbers of physical items,
// and the people responsible for a system or who changed it, is never
// decoded, so it can't leak into tool results by accident.

// Ref is a reference to a codebook value: its UID, name and, for some
// codebooks such as locations, its code.
type Ref struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
	Code string `json:"code,omitempty"`
}

// System is a system as listed by the API.
type System struct {
	UID           string `json:"uid"`
	Name          string `json:"name"`
	SystemCode    string `json:"systemCode"`
	SystemAlias   string `json:"systemAlias"`
	SystemLevel   string `json:"systemLevel"`
	HasSubsystems bool   `json:"hasSubsystems"`
	SystemType    *Ref   `json:"systemType"`
	Location      *Ref   `json:"location"`
	Zone          *Ref   `json:"zone"`
	// PhysicalItem is decoded for its EUN only.
	PhysicalItem *struct {
		EUN string `json:"eun"`
	} `json:"physicalItem"`
}

// SystemsPage is one page of systems.
type SystemsPage struct {
	Systems    []System `json:"data"`
	TotalCount int      `json:"totalCount"`
}

// SystemPathItem is one ancestor on the path from the top of the tree.
type SystemPathItem struct {
	UID         string `json:"uid"`
	Name        string `json:"name"`
	SystemLevel string `json:"systemLevel"`
}

// SystemDetail is one system with its details.
type SystemDetail struct {
	UID             string             `json:"uid"`
	Name            string             `json:"name"`
	Description     string             `json:"description"`
	SystemCode      string             `json:"systemCode"`
	SystemAlias     string             `json:"systemAlias"`
	SystemLevel     string             `json:"systemLevel"`
	LastUpdateTime  string             `json:"lastUpdateTime"`
	SystemType      *Ref               `json:"systemType"`
	Location        *Ref               `json:"location"`
	Zone            *Ref               `json:"zone"`
	Importance      *Ref               `json:"importance"`
	Attribute       *Ref               `json:"attribute"`
	ResponsibleTeam *Ref               `json:"responsibleTeam"`
	ParentPath      []SystemPathItem   `json:"parentPath"`
	PhysicalItem    *SystemItem        `json:"physicalItem"`
	Statistics      *SystemDetailStats `json:"statistics"`
}

// SystemItem is the physical item installed as a system, without its price,
// currency or notes.
type SystemItem struct {
	EUN             string        `json:"eun"`
	SerialNumber    string        `json:"serialNumber"`
	ItemUsage       *Ref          `json:"itemUsage"`
	ConditionStatus *Ref          `json:"conditionStatus"`
	CatalogueItem   *CatalogueRef `json:"catalogueItem"`
}

// CatalogueRef identifies the catalogue item a physical item is based on.
type CatalogueRef struct {
	UID             string `json:"uid"`
	Name            string `json:"name"`
	CatalogueNumber string `json:"catalogueNumber"`
}

// SystemDetailStats are the counts shown on a system's page.
type SystemDetailStats struct {
	DirectSubsystemsCount int      `json:"directSubsystemsCount"`
	SubsystemsCount       int      `json:"subsystemsCount"`
	SparePartsCount       int      `json:"sparePartsCount"`
	SparesForCount        int      `json:"sparesForCount"`
	SparePartsCoverage    *float64 `json:"sp_coverage"`
}

// SystemHistoryEntry is one change in a system's history, without who made
// it.
type SystemHistoryEntry struct {
	Action      string `json:"action"`
	ChangedAt   string `json:"changedAt"`
	Changes     string `json:"changes"`
	HistoryType string `json:"historyType"`
	Detail      *struct {
		Direction  string `json:"direction"`
		SystemName string `json:"systemName"`
		SystemUID  string `json:"systemUid"`
	} `json:"detail"`
}

// SystemRelationship links a system to another one.
type SystemRelationship struct {
	Direction         string `json:"direction"`
	ForeignSystemName string `json:"foreignSystemName"`
	RelationTypeCode  string `json:"relationTypeCode"`
}

// SpareParts lists the spare parts of a system and the systems it is a
// spare part for.
type SpareParts struct {
	MinimalCount *float64       `json:"minimalSpareParstCount"`
	Coverage     *float64       `json:"sp_coverage"`
	SpareParts   []SpareRelated `json:"spareParts"`
	SpareFor     []SpareRelated `json:"spareFor"`
}

// SpareRelated is one system on either side of a spare-part relation.
type SpareRelated struct {
	Coverage *float64 `json:"coverage"`
	System   struct {
		UID        string `json:"uid"`
		Name       string `json:"name"`
		SystemCode string `json:"systemCode"`
		Location   *Ref   `json:"location"`
	} `json:"system"`
}

// SystemsQuery selects systems for SearchSystems.
type SystemsQuery struct {
	// Text is a free-text search. When any filter below is set, the API
	// ignores free text, so Text then filters by system name instead.
	Text string
	// Filters; empty means not filtered.
	SystemCode string
	// EUN matches systems whose installed item's EUN contains this text.
	EUN           string
	ZoneUID       string
	LocationUID   string
	SystemTypeUID string
	WithinUID     string
	SystemLevels  []string
	// Page is 1-based.
	Page     int
	PageSize int
}

// columnFilter is the filter format of GET /v1/systems.
type columnFilter struct {
	ID    string `json:"id"`
	Value any    `json:"value"`
}

// filters turns the query into the API's column filters.
func (q SystemsQuery) filters() []columnFilter {
	var filters []columnFilter
	addRef := func(id, uid string) {
		if uid != "" {
			// The API reads both uid and name and fails if name is missing.
			filters = append(filters, columnFilter{ID: id, Value: Ref{UID: uid}})
		}
	}
	addRef("zone", q.ZoneUID)
	addRef("location", q.LocationUID)
	addRef("systemType", q.SystemTypeUID)
	addRef("parentSystem", q.WithinUID)
	if q.SystemCode != "" {
		filters = append(filters, columnFilter{ID: "systemCode", Value: q.SystemCode})
	}
	if q.EUN != "" {
		filters = append(filters, columnFilter{ID: "eun", Value: q.EUN})
	}
	if len(q.SystemLevels) > 0 {
		filters = append(filters, columnFilter{ID: "systemLevel", Value: q.SystemLevels})
	}
	if len(filters) > 0 && q.Text != "" {
		filters = append(filters, columnFilter{ID: "name", Value: q.Text})
	}
	return filters
}

// SearchSystems lists systems of the user's facility.
func (c *Client) SearchSystems(ctx context.Context, token string, q SystemsQuery) (SystemsPage, error) {
	pagination, err := json.Marshal(map[string]int{"page": q.Page, "pageSize": q.PageSize})
	if err != nil {
		return SystemsPage{}, err
	}
	query := url.Values{"pagination": {string(pagination)}}

	if filters := q.filters(); len(filters) > 0 {
		encoded, err := json.Marshal(filters)
		if err != nil {
			return SystemsPage{}, err
		}
		query.Set("columnFilter", string(encoded))
	} else if text := SearchText(q.Text); text != "" {
		query.Set("search", text)
	}

	var page SystemsPage
	err = c.getJSON(ctx, "/v1/systems", query, token, &page)
	return page, err
}

// GetSystem returns one system with its details.
func (c *Client) GetSystem(ctx context.Context, token, uid string) (SystemDetail, error) {
	var system SystemDetail
	err := c.getJSON(ctx, "/v1/system/"+url.PathEscape(uid), nil, token, &system)
	return system, err
}

// GetSubsystems returns the direct subsystems of a system.
func (c *Client) GetSubsystems(ctx context.Context, token, uid string) ([]System, error) {
	var systems []System
	err := c.getJSON(ctx, "/v1/system/"+url.PathEscape(uid)+"/subsystems", nil, token, &systems)
	return systems, err
}

// GetSystemHistory returns the change history of a system.
func (c *Client) GetSystemHistory(ctx context.Context, token, uid string) ([]SystemHistoryEntry, error) {
	var history []SystemHistoryEntry
	err := c.getJSON(ctx, "/v1/system/"+url.PathEscape(uid)+"/history", nil, token, &history)
	return history, err
}

// GetSystemRelationships returns the systems related to a system.
func (c *Client) GetSystemRelationships(ctx context.Context, token, uid string) ([]SystemRelationship, error) {
	var relationships []SystemRelationship
	err := c.getJSON(ctx, "/v1/system/"+url.PathEscape(uid)+"/relationships", nil, token, &relationships)
	return relationships, err
}

// GetSystemSpareParts returns the spare parts of a system.
func (c *Client) GetSystemSpareParts(ctx context.Context, token, uid string) (SpareParts, error) {
	var spares SpareParts
	err := c.getJSON(ctx, "/v1/system/"+url.PathEscape(uid)+"/spare-parts", nil, token, &spares)
	return spares, err
}

// SearchText prepares free text for the API's full-text search. The API
// passes each space-separated word to Lucene wrapped in wildcards, without
// escaping, so characters Lucene treats as syntax, such as ( : " ~, make it
// answer with a server error, and a double space makes an empty word. Only
// letters, digits, '.' and '_' are kept; anything else separates words, so
// a code like L3-VAC-TP01 is searched as L3 VAC TP01. The API requires
// every word after the first to match. The result is "" when nothing
// searchable is left.
func SearchText(text string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' {
			return r
		}
		return ' '
	}, text)
	return strings.Join(strings.Fields(cleaned), " ")
}
