package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/toolset"
)

// Toolset "systems" (Jira BSD-27). Every tool needs the PANDA role
// systems-view. The API's hierarchy endpoint isn't exposed: it returns the
// whole tree, and system_get already gives a system's path from the top.

var systemsRoles = []string{"systems-view"}

// systemLevels are the levels a model may filter by, top to bottom.
var systemLevels = []string{"TECHNOLOGY_UNIT", "KEY_SYSTEMS", "SUBSYSTEMS_AND_PARTS"}

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

func systemsTools(d Deps) []toolset.Tool {
	s := systems{d}
	tool := func(name, title, description string) *mcp.Tool {
		return &mcp.Tool{Name: name, Description: description, Annotations: toolset.ReadOnlyAnnotations(title)}
	}

	return []toolset.Tool{
		toolset.New(toolset.Systems, systemsRoles, tool("systems_search", "Search systems",
			"Find technical systems in PANDA (lasers, pumps, gauges, experiments, facility systems and their parts) "+
				"in the user's facility. Without query or filters it returns the top-level systems. "+
				"Results are summaries; use system_get for details. Paged: ask for next_page while it is set."),
			s.search),
		toolset.New(toolset.Systems, systemsRoles, tool("system_get", "Get system",
			"Details of one system by UID, or by EUN (the inventory number on the item's label): "+
				"code, type, level, zone, location, importance, responsible people and team, the installed item, "+
				"counts of subsystems and spare parts, and its path from the top of the system tree."),
			s.get),
		toolset.New(toolset.Systems, systemsRoles, tool("system_children", "List subsystems",
			"The direct subsystems of a system. Use it to walk down the system tree."),
			s.children),
		toolset.New(toolset.Systems, systemsRoles, tool("system_history", "System history",
			"Who changed what on a system and when, newest first. Each entry lists the changed fields with old and new values."),
			s.history),
		toolset.New(toolset.Systems, systemsRoles, tool("system_relationships", "System relationships",
			"Systems linked to a system, including its parent and subsystems. "+
				"outgoing means this system → other system; incoming means other system → this system."),
			s.relationships),
		toolset.New(toolset.Systems, systemsRoles, tool("system_spare_parts", "System spare parts",
			"The spare parts of a system, the systems it is a spare part for, and how well the system is covered by spares."),
			s.spareParts),
	}
}

type systems struct{ Deps }

// ---- systems_search -------------------------------------------------------

type systemsSearchInput struct {
	Query         string   `json:"query,omitempty" jsonschema:"Words to look for. Without filters this is a full-text search over system names, codes and descriptions; together with a filter it matches the system name only."`
	SystemCode    string   `json:"system_code,omitempty" jsonschema:"Only systems whose code contains this text."`
	ZoneUID       string   `json:"zone_uid,omitempty" jsonschema:"Only systems in this zone (UID, e.g. from system_get)."`
	LocationUID   string   `json:"location_uid,omitempty" jsonschema:"Only systems at exactly this location (UID); sub-locations are not included."`
	SystemTypeUID string   `json:"system_type_uid,omitempty" jsonschema:"Only systems of this system type (UID)."`
	WithinUID     string   `json:"within_system_uid,omitempty" jsonschema:"Only systems anywhere below this system in the tree (UID)."`
	SystemLevels  []string `json:"system_levels,omitempty" jsonschema:"Only these levels: TECHNOLOGY_UNIT, KEY_SYSTEMS, SUBSYSTEMS_AND_PARTS (top to bottom)."`
	Page          int      `json:"page,omitempty" jsonschema:"Page number, starting at 1."`
	PageSize      int      `json:"page_size,omitempty" jsonschema:"Results per page, 1 to 100. Default 20."`
}

type systemsSearchOutput struct {
	Systems  []systemSummary `json:"systems"`
	Total    int             `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
	// NextPage is set when more results exist.
	NextPage int `json:"next_page,omitempty"`
}

type systemSummary struct {
	UID           string `json:"uid"`
	Name          string `json:"name"`
	Code          string `json:"code,omitempty"`
	Alias         string `json:"alias,omitempty"`
	Level         string `json:"level,omitempty"`
	Type          string `json:"type,omitempty"`
	Zone          string `json:"zone,omitempty"`
	Location      string `json:"location,omitempty"`
	HasSubsystems bool   `json:"has_subsystems"`
	URL           string `json:"url,omitempty"`
}

func (s systems) search(ctx context.Context, _ *mcp.CallToolRequest, in systemsSearchInput) (*mcp.CallToolResult, systemsSearchOutput, error) {
	var out systemsSearchOutput
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	for _, level := range in.SystemLevels {
		if !slices.Contains(systemLevels, level) {
			return nil, out, fmt.Errorf("unknown system level %q; use %s", level, strings.Join(systemLevels, ", "))
		}
	}

	page := max(in.Page, 1)
	pageSize := in.PageSize
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	pageSize = min(pageSize, maxPageSize)

	result, err := s.API.SearchSystems(ctx, token, pandaapi.SystemsQuery{
		Text:          strings.TrimSpace(in.Query),
		SystemCode:    strings.TrimSpace(in.SystemCode),
		ZoneUID:       in.ZoneUID,
		LocationUID:   in.LocationUID,
		SystemTypeUID: in.SystemTypeUID,
		WithinUID:     in.WithinUID,
		SystemLevels:  in.SystemLevels,
		Page:          page,
		PageSize:      pageSize,
	})
	if err != nil {
		return nil, out, s.apiError(err, "systems_search", "no systems found")
	}

	out = systemsSearchOutput{
		Systems:  s.summaries(result.Systems),
		Total:    result.TotalCount,
		Page:     page,
		PageSize: pageSize,
	}
	if page*pageSize < result.TotalCount {
		out.NextPage = page + 1
	}
	return nil, out, nil
}

func (s systems) summaries(list []pandaapi.System) []systemSummary {
	result := make([]systemSummary, 0, len(list))
	for _, sys := range list {
		result = append(result, systemSummary{
			UID:           sys.UID,
			Name:          sys.Name,
			Code:          sys.SystemCode,
			Alias:         sys.SystemAlias,
			Level:         sys.SystemLevel,
			Type:          refName(sys.SystemType),
			Zone:          refName(sys.Zone),
			Location:      refName(sys.Location),
			HasSubsystems: sys.HasSubsystems,
			URL:           s.link("system/" + sys.UID),
		})
	}
	return result
}

// ---- system_get -----------------------------------------------------------

type systemGetInput struct {
	UID string `json:"uid,omitempty" jsonschema:"System UID. Give either uid or eun."`
	EUN string `json:"eun,omitempty" jsonschema:"EUN, the inventory number on the item's label. Give either uid or eun."`
}

type ref struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
}

type pathItem struct {
	UID   string `json:"uid"`
	Name  string `json:"name"`
	Level string `json:"level,omitempty"`
}

type installedItem struct {
	EUN           string `json:"eun,omitempty"`
	SerialNumber  string `json:"serial_number,omitempty"`
	Usage         string `json:"usage,omitempty"`
	Condition     string `json:"condition,omitempty"`
	CatalogueItem *struct {
		UID    string `json:"uid"`
		Name   string `json:"name"`
		Number string `json:"catalogue_number,omitempty"`
	} `json:"catalogue_item,omitempty"`
}

type systemCounts struct {
	DirectSubsystems   int      `json:"direct_subsystems"`
	AllSubsystems      int      `json:"all_subsystems"`
	SpareParts         int      `json:"spare_parts"`
	SpareFor           int      `json:"spare_part_for"`
	SparePartsCoverage *float64 `json:"spare_parts_coverage,omitempty"`
}

type systemGetOutput struct {
	UID             string         `json:"uid"`
	Name            string         `json:"name"`
	Description     string         `json:"description,omitempty"`
	Code            string         `json:"code,omitempty"`
	Alias           string         `json:"alias,omitempty"`
	Level           string         `json:"level,omitempty"`
	Type            *ref           `json:"type,omitempty"`
	Zone            *ref           `json:"zone,omitempty"`
	Location        *ref           `json:"location,omitempty"`
	Importance      *ref           `json:"importance,omitempty"`
	Attribute       *ref           `json:"attribute,omitempty"`
	Responsible     *ref           `json:"responsible,omitempty"`
	Owner           *ref           `json:"owner,omitempty"`
	ResponsibleTeam *ref           `json:"responsible_team,omitempty"`
	Path            []pathItem     `json:"path_from_top"`
	InstalledItem   *installedItem `json:"installed_item,omitempty"`
	Counts          *systemCounts  `json:"counts,omitempty"`
	LastUpdated     string         `json:"last_updated,omitempty"`
	URL             string         `json:"url,omitempty"`
}

func (s systems) get(ctx context.Context, _ *mcp.CallToolRequest, in systemGetInput) (*mcp.CallToolResult, systemGetOutput, error) {
	var out systemGetOutput
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	uid, eun := strings.TrimSpace(in.UID), strings.TrimSpace(in.EUN)
	if (uid == "") == (eun == "") {
		return nil, out, errors.New("give either uid or eun, not both")
	}

	if eun != "" {
		found, err := s.API.GetSystemByEUN(ctx, token, eun)
		if err != nil || found.UID == "" {
			// The API answers an unknown EUN with an internal error, so a
			// failure here almost always means the EUN doesn't exist.
			if errors.Is(err, pandaapi.ErrForbidden) || errors.Is(err, pandaapi.ErrUnauthorized) {
				return nil, out, s.apiError(err, "system_get", "")
			}
			return nil, out, fmt.Errorf("no system found with EUN %q", eun)
		}
		uid = found.UID
	}

	sys, err := s.API.GetSystem(ctx, token, uid)
	if err != nil {
		return nil, out, s.apiError(err, "system_get", fmt.Sprintf("no system with UID %q", uid))
	}

	out = systemGetOutput{
		UID:             sys.UID,
		Name:            sys.Name,
		Description:     sys.Description,
		Code:            sys.SystemCode,
		Alias:           sys.SystemAlias,
		Level:           sys.SystemLevel,
		Type:            toRef(sys.SystemType),
		Zone:            toRef(sys.Zone),
		Location:        toRef(sys.Location),
		Importance:      toRef(sys.Importance),
		Attribute:       toRef(sys.Attribute),
		Responsible:     toRef(sys.Responsible),
		Owner:           toRef(sys.Owner),
		ResponsibleTeam: toRef(sys.ResponsibleTeam),
		Path:            []pathItem{},
		LastUpdated:     sys.LastUpdateTime,
		URL:             s.link("system/" + sys.UID),
	}
	for _, p := range sys.ParentPath {
		out.Path = append(out.Path, pathItem{UID: p.UID, Name: p.Name, Level: p.SystemLevel})
	}
	if item := sys.PhysicalItem; item != nil {
		out.InstalledItem = &installedItem{
			EUN:          item.EUN,
			SerialNumber: item.SerialNumber,
			Usage:        refName(item.ItemUsage),
			Condition:    refName(item.ConditionStatus),
		}
		if c := item.CatalogueItem; c != nil && c.UID != "" {
			out.InstalledItem.CatalogueItem = &struct {
				UID    string `json:"uid"`
				Name   string `json:"name"`
				Number string `json:"catalogue_number,omitempty"`
			}{c.UID, c.Name, c.CatalogueNumber}
		}
	}
	if st := sys.Statistics; st != nil {
		out.Counts = &systemCounts{
			DirectSubsystems:   st.DirectSubsystemsCount,
			AllSubsystems:      st.SubsystemsCount,
			SpareParts:         st.SparePartsCount,
			SpareFor:           st.SparesForCount,
			SparePartsCoverage: st.SparePartsCoverage,
		}
	}
	return nil, out, nil
}

// ---- system_children --------------------------------------------------------

type systemUIDInput struct {
	UID string `json:"uid" jsonschema:"System UID."`
}

type systemChildrenOutput struct {
	ParentUID string          `json:"parent_uid"`
	Children  []systemSummary `json:"children"`
}

func (s systems) children(ctx context.Context, _ *mcp.CallToolRequest, in systemUIDInput) (*mcp.CallToolResult, systemChildrenOutput, error) {
	out := systemChildrenOutput{ParentUID: in.UID}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	list, err := s.API.GetSubsystems(ctx, token, in.UID)
	if err != nil {
		return nil, out, s.apiError(err, "system_children", fmt.Sprintf("no system with UID %q", in.UID))
	}
	out.Children = s.summaries(list)
	return nil, out, nil
}

// ---- system_history ---------------------------------------------------------

type systemHistoryInput struct {
	UID   string `json:"uid" jsonschema:"System UID."`
	Since string `json:"since,omitempty" jsonschema:"Only changes on or after this date, as YYYY-MM-DD."`
	Limit int    `json:"limit,omitempty" jsonschema:"Most entries to return, 1 to 100. Default 20."`
}

type fieldChange struct {
	Field    string `json:"field"`
	OldValue any    `json:"old_value"`
	NewValue any    `json:"new_value"`
}

type historyEntry struct {
	When    string `json:"when"`
	Who     string `json:"who,omitempty"`
	Action  string `json:"action"`
	Kind    string `json:"kind,omitempty"`
	Changes any    `json:"changes,omitempty"`
	// RelatedSystem names the other system of a structural change, such as
	// a subsystem added or moved.
	RelatedSystem string `json:"related_system,omitempty"`
}

type systemHistoryOutput struct {
	UID     string         `json:"uid"`
	Entries []historyEntry `json:"entries"`
	// Total counts matching entries before the limit.
	Total int `json:"total"`
}

func (s systems) history(ctx context.Context, _ *mcp.CallToolRequest, in systemHistoryInput) (*mcp.CallToolResult, systemHistoryOutput, error) {
	out := systemHistoryOutput{UID: in.UID, Entries: []historyEntry{}}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	var since time.Time
	if in.Since != "" {
		if since, err = time.Parse(time.DateOnly, in.Since); err != nil {
			return nil, out, fmt.Errorf("since must be a date as YYYY-MM-DD, got %q", in.Since)
		}
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultPageSize
	}
	limit = min(limit, maxPageSize)

	list, err := s.API.GetSystemHistory(ctx, token, in.UID)
	if err != nil {
		return nil, out, s.apiError(err, "system_history", fmt.Sprintf("no system with UID %q", in.UID))
	}

	// Newest first, whatever order the API used.
	sort.SliceStable(list, func(i, j int) bool { return list[i].ChangedAt > list[j].ChangedAt })

	for _, h := range list {
		if !since.IsZero() {
			changed, err := time.Parse(time.RFC3339, h.ChangedAt)
			if err == nil && changed.Before(since) {
				continue
			}
		}
		out.Total++
		if len(out.Entries) == limit {
			continue
		}
		entry := historyEntry{When: h.ChangedAt, Who: h.ChangedBy, Action: h.Action, Kind: h.HistoryType, Changes: parseChanges(h.Changes)}
		if h.Detail != nil {
			entry.RelatedSystem = h.Detail.SystemName
		}
		out.Entries = append(out.Entries, entry)
	}
	return nil, out, nil
}

// parseChanges reads the API's change list. If it isn't the expected JSON,
// the raw text is passed on rather than dropped.
func parseChanges(raw string) any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var parsed []struct {
		Field    string `json:"field"`
		OldValue any    `json:"oldValue"`
		NewValue any    `json:"newValue"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return raw
	}
	changes := make([]fieldChange, 0, len(parsed))
	for _, c := range parsed {
		changes = append(changes, fieldChange{Field: c.Field, OldValue: c.OldValue, NewValue: c.NewValue})
	}
	return changes
}

// ---- system_relationships ---------------------------------------------------

type relationship struct {
	Type        string `json:"type"`
	Direction   string `json:"direction"`
	OtherSystem string `json:"other_system"`
}

type systemRelationshipsOutput struct {
	UID           string         `json:"uid"`
	Relationships []relationship `json:"relationships"`
}

func (s systems) relationships(ctx context.Context, _ *mcp.CallToolRequest, in systemUIDInput) (*mcp.CallToolResult, systemRelationshipsOutput, error) {
	out := systemRelationshipsOutput{UID: in.UID, Relationships: []relationship{}}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	list, err := s.API.GetSystemRelationships(ctx, token, in.UID)
	if err != nil {
		return nil, out, s.apiError(err, "system_relationships", fmt.Sprintf("no system with UID %q", in.UID))
	}
	for _, r := range list {
		direction := "outgoing"
		if r.Direction == "to" {
			direction = "incoming"
		}
		out.Relationships = append(out.Relationships, relationship{Type: r.RelationTypeCode, Direction: direction, OtherSystem: r.ForeignSystemName})
	}
	return nil, out, nil
}

// ---- system_spare_parts -----------------------------------------------------

type spareSystem struct {
	UID      string   `json:"uid"`
	Name     string   `json:"name"`
	Code     string   `json:"code,omitempty"`
	Location string   `json:"location,omitempty"`
	Coverage *float64 `json:"coverage,omitempty"`
	URL      string   `json:"url,omitempty"`
}

type systemSparePartsOutput struct {
	UID          string        `json:"uid"`
	Coverage     *float64      `json:"coverage,omitempty"`
	MinimalCount *float64      `json:"minimal_count,omitempty"`
	SpareParts   []spareSystem `json:"spare_parts"`
	SparePartFor []spareSystem `json:"spare_part_for"`
}

func (s systems) spareParts(ctx context.Context, _ *mcp.CallToolRequest, in systemUIDInput) (*mcp.CallToolResult, systemSparePartsOutput, error) {
	out := systemSparePartsOutput{UID: in.UID}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	spares, err := s.API.GetSystemSpareParts(ctx, token, in.UID)
	if err != nil {
		return nil, out, s.apiError(err, "system_spare_parts", fmt.Sprintf("no system with UID %q", in.UID))
	}
	out.Coverage = spares.Coverage
	out.MinimalCount = spares.MinimalCount
	out.SpareParts = s.spareSystems(spares.SpareParts)
	out.SparePartFor = s.spareSystems(spares.SpareFor)
	return nil, out, nil
}

func (s systems) spareSystems(list []pandaapi.SpareRelated) []spareSystem {
	result := make([]spareSystem, 0, len(list))
	for _, r := range list {
		result = append(result, spareSystem{
			UID:      r.System.UID,
			Name:     r.System.Name,
			Code:     r.System.SystemCode,
			Location: refName(r.System.Location),
			Coverage: r.Coverage,
			URL:      s.link("system/" + r.System.UID),
		})
	}
	return result
}

// ---- helpers ------------------------------------------------------------------

func refName(r *pandaapi.Ref) string {
	if r == nil {
		return ""
	}
	return r.Name
}

func toRef(r *pandaapi.Ref) *ref {
	if r == nil || r.UID == "" {
		return nil
	}
	return &ref{UID: r.UID, Name: r.Name}
}
