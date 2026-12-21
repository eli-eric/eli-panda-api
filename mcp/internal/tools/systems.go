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
	"unicode"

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
	// maxListed caps lists that the API returns whole, such as subsystems.
	maxListed = 100
	// eunPages is how many pages of maxPageSize systems system_get checks
	// for an exact EUN match.
	eunPages = 5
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
				"code, type, level, zone, location, importance, responsible team, the installed item, "+
				"counts of subsystems and spare parts, and its path from the top of the system tree. "+
				"People are not included."),
			s.get),
		toolset.New(toolset.Systems, systemsRoles, tool("system_children", "List subsystems",
			"The direct subsystems of a system, at most 100. Use it to walk down the system tree; "+
				"for more, use systems_search with within_system_uid."),
			s.children),
		toolset.New(toolset.Systems, systemsRoles, tool("system_history", "System history",
			"What changed on a system and when, newest first. Each entry lists the changed fields with old and new values. "+
				"Who made a change is not included, and changes to people or notes are listed without their values."),
			s.history),
		toolset.New(toolset.Systems, systemsRoles, tool("system_relationships", "System relationships",
			"Systems linked to a system, including its parent and subsystems, by name, at most 100. "+
				"outgoing means this system → other system; incoming means other system → this system."),
			s.relationships),
		toolset.New(toolset.Systems, systemsRoles, tool("system_spare_parts", "System spare parts",
			"The spare parts of a system, the systems it is a spare part for (at most 100 of each), "+
				"and how well the system is covered by spares."),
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

	query := strings.TrimSpace(in.Query)
	if query != "" && pandaapi.SearchText(query) == "" {
		return nil, out, errors.New("query must contain letters or digits")
	}

	page := max(in.Page, 1)
	pageSize := in.PageSize
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	pageSize = min(pageSize, maxPageSize)

	found, err := s.API.SearchSystems(ctx, token, pandaapi.SystemsQuery{
		Text:          query,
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
		Systems:  s.summaries(found.Systems),
		Total:    found.TotalCount,
		Page:     page,
		PageSize: pageSize,
	}
	if page*pageSize < found.TotalCount {
		out.NextPage = page + 1
	}

	summary := "No systems found."
	if out.Total > 0 {
		summary = "Found " + plural(out.Total, "system", "systems") + "." +
			pageNote(len(out.Systems), out.Total, page, pageSize, out.NextPage)
	}
	return result(summary, out), out, nil
}

func (s systems) summaries(list []pandaapi.System) []systemSummary {
	summaries := make([]systemSummary, 0, len(list))
	for _, sys := range list {
		summaries = append(summaries, systemSummary{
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
	return summaries
}

// ---- system_get -----------------------------------------------------------

type systemGetInput struct {
	UID string `json:"uid,omitempty" jsonschema:"System UID. Give either uid or eun."`
	EUN string `json:"eun,omitempty" jsonschema:"EUN, the inventory number on the item's label. Give either uid or eun."`
}

// ref is a codebook value. UID is empty for values the API gives by name
// only.
type ref struct {
	UID  string `json:"uid,omitempty"`
	Name string `json:"name"`
	Code string `json:"code,omitempty"`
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
		if uid, err = s.uidByEUN(ctx, token, eun); err != nil {
			return nil, out, err
		}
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
	return result(systemSentence(out), out), out, nil
}

// systemSentence summarizes a system in one sentence.
func systemSentence(sys systemGetOutput) string {
	var b strings.Builder
	b.WriteString(sys.Name)
	if sys.Code != "" {
		b.WriteString(" (" + sys.Code + ")")
	}
	if sys.Type != nil {
		b.WriteString(", " + sys.Type.Name)
	}
	if sys.Zone != nil {
		b.WriteString(", zone " + sys.Zone.Name)
	}
	if sys.Location != nil {
		b.WriteString(", location " + sys.Location.Name)
	}
	if n := len(sys.Path); n > 0 {
		b.WriteString(", part of " + sys.Path[n-1].Name)
	}
	if c := sys.Counts; c != nil {
		b.WriteString(", " + plural(c.DirectSubsystems, "direct subsystem", "direct subsystems"))
		b.WriteString(", " + plural(c.SpareParts, "spare part", "spare parts"))
	}
	b.WriteString(".")
	return oneLine(b.String())
}

// uidByEUN finds the system whose installed item has exactly this EUN. The
// API's EUN filter matches part of an EUN, ignoring case, within the user's
// facility; its by-EUN endpoint answers both "none" and "several" with a
// server error, so it isn't used.
func (s systems) uidByEUN(ctx context.Context, token, eun string) (string, error) {
	var matches []pandaapi.System
	checked, total := 0, 0
	for page := 1; page <= eunPages; page++ {
		found, err := s.API.SearchSystems(ctx, token, pandaapi.SystemsQuery{EUN: eun, Page: page, PageSize: maxPageSize})
		if err != nil {
			return "", s.apiError(err, "system_get", fmt.Sprintf("no system found with EUN %q", eun))
		}
		total = found.TotalCount
		checked += len(found.Systems)
		for _, sys := range found.Systems {
			if sys.PhysicalItem != nil && strings.EqualFold(strings.TrimSpace(sys.PhysicalItem.EUN), eun) {
				matches = append(matches, sys)
			}
		}
		if len(found.Systems) == 0 || checked >= total {
			break
		}
	}

	switch {
	case len(matches) == 1:
		return matches[0].UID, nil
	case len(matches) > 1:
		names := make([]string, 0, len(matches))
		for _, m := range matches {
			names = append(names, fmt.Sprintf("%s (uid %s)", m.Name, m.UID))
		}
		return "", fmt.Errorf("EUN %q belongs to %d systems: %s; ask for one by uid", eun, len(matches), strings.Join(names, ", "))
	case checked < total:
		return "", fmt.Errorf("no exact match for EUN %q among the first %d systems whose EUN contains it; give the full EUN", eun, checked)
	default:
		return "", fmt.Errorf("no system found with EUN %q", eun)
	}
}

// requireSystem checks that a system exists and that the user may see it.
// The API's endpoints for subsystems, history, relationships and spare
// parts answer an unknown UID with an empty list and don't check the
// facility, so every tool that uses them asks for the system first.
func (s systems) requireSystem(ctx context.Context, token, uid, tool string) (pandaapi.SystemDetail, error) {
	if strings.TrimSpace(uid) == "" {
		return pandaapi.SystemDetail{}, errors.New("uid is required")
	}
	sys, err := s.API.GetSystem(ctx, token, uid)
	if err != nil {
		return sys, s.apiError(err, tool, fmt.Sprintf("no system with UID %q", uid))
	}
	return sys, nil
}

// ---- system_children --------------------------------------------------------

type systemUIDInput struct {
	UID string `json:"uid" jsonschema:"System UID."`
}

type systemChildrenOutput struct {
	ParentUID string          `json:"parent_uid"`
	Children  []systemSummary `json:"children"`
	// Total counts all direct subsystems; Truncated says Children holds
	// only the first maxListed.
	Total     int  `json:"total"`
	Truncated bool `json:"truncated,omitempty"`
}

func (s systems) children(ctx context.Context, _ *mcp.CallToolRequest, in systemUIDInput) (*mcp.CallToolResult, systemChildrenOutput, error) {
	out := systemChildrenOutput{ParentUID: in.UID}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	parent, err := s.requireSystem(ctx, token, in.UID, "system_children")
	if err != nil {
		return nil, out, err
	}
	list, err := s.API.GetSubsystems(ctx, token, in.UID)
	if err != nil {
		return nil, out, s.apiError(err, "system_children", fmt.Sprintf("no system with UID %q", in.UID))
	}
	out.Total = len(list)
	if len(list) > maxListed {
		list, out.Truncated = list[:maxListed], true
	}
	out.Children = s.summaries(list)

	summary := fmt.Sprintf("%s has %s.", oneLine(parent.Name), plural(out.Total, "direct subsystem", "direct subsystems")) +
		cappedNote(len(out.Children), out.Total, "Use systems_search with within_system_uid to page through all of them.")
	return result(summary, out), out, nil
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
	// Hidden marks a change whose values aren't shown, such as a change of
	// the responsible person or of notes.
	Hidden bool `json:"values_hidden,omitempty"`
}

type historyEntry struct {
	When    string        `json:"when"`
	Action  string        `json:"action"`
	Kind    string        `json:"kind,omitempty"`
	Changes []fieldChange `json:"changes,omitempty"`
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

	sys, err := s.requireSystem(ctx, token, in.UID, "system_history")
	if err != nil {
		return nil, out, err
	}
	list, err := s.API.GetSystemHistory(ctx, token, in.UID)
	if err != nil {
		return nil, out, s.apiError(err, "system_history", fmt.Sprintf("no system with UID %q", in.UID))
	}

	// Newest first, whatever order the API used. Times are compared parsed,
	// since the API may mix offsets or fractions of a second.
	sort.SliceStable(list, func(i, j int) bool { return changedAt(list[i]).After(changedAt(list[j])) })

	for _, h := range list {
		if !since.IsZero() {
			if changed := changedAt(h); !changed.IsZero() && changed.Before(since) {
				continue
			}
		}
		out.Total++
		if len(out.Entries) == limit {
			continue
		}
		entry := historyEntry{When: h.ChangedAt, Action: h.Action, Kind: h.HistoryType}
		if changes := parseChanges(h.Changes); len(changes) > 0 {
			entry.Changes = changes
		}
		if h.Detail != nil {
			entry.RelatedSystem = h.Detail.SystemName
		}
		out.Entries = append(out.Entries, entry)
	}

	summary := fmt.Sprintf("%s has %s", oneLine(sys.Name), plural(out.Total, "change", "changes"))
	if !since.IsZero() {
		summary += " since " + in.Since
	}
	summary += "." + cappedNote(len(out.Entries), out.Total, "Ask with a higher limit (up to 100) or a later since date for others.") +
		" Who made each change is not shown, and changes to people or notes have their values hidden."
	return result(summary, out), out, nil
}

// changedAt parses a history entry's time; it is zero if unparseable, which
// sorts the entry last.
func changedAt(h pandaapi.SystemHistoryEntry) time.Time {
	t, err := time.Parse(time.RFC3339Nano, h.ChangedAt)
	if err != nil {
		return time.Time{}
	}
	return t
}

// historyFields are the fields whose old and new values system_history
// shows. Others, such as the responsible person, the owner, operators or
// notes, are listed with their values hidden. Field names are the API's,
// including its spelling.
var historyFields = map[string]bool{
	"name": true, "description": true, "systemAlias": true, "systemCode": true, "systemLevel": true,
	"systemType": true, "zone": true, "location": true, "importance": true, "attribute": true,
	"responsibleTeam": true, "minimalSpareParstCount": true, "isTreeNode": true,
	"itemUsage": true, "conditionStatus": true, "serialNumber": true, "eun": true,
}

// shownHistoryField reports whether a change's values may be shown. Besides
// historyFields, changes of relationships, named by their type in upper
// case such as IS_SPARE_FOR, hold system names and are shown.
func shownHistoryField(field string) bool {
	if historyFields[field] {
		return true
	}
	if field == "" {
		return false
	}
	for _, r := range field {
		if !unicode.IsUpper(r) && r != '_' {
			return false
		}
	}
	return true
}

// parseChanges reads the API's change list, hiding the values of fields not
// allowed by shownHistoryField. It returns nil for anything that isn't the
// expected JSON rather than passing on raw text.
func parseChanges(raw string) []fieldChange {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var parsed []struct {
		Field    string `json:"field"`
		OldValue any    `json:"oldValue"`
		NewValue any    `json:"newValue"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil
	}
	changes := make([]fieldChange, 0, len(parsed))
	for _, c := range parsed {
		if shownHistoryField(c.Field) {
			changes = append(changes, fieldChange{Field: c.Field, OldValue: c.OldValue, NewValue: c.NewValue})
		} else {
			changes = append(changes, fieldChange{Field: c.Field, Hidden: true})
		}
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
	Total         int            `json:"total"`
	Truncated     bool           `json:"truncated,omitempty"`
}

func (s systems) relationships(ctx context.Context, _ *mcp.CallToolRequest, in systemUIDInput) (*mcp.CallToolResult, systemRelationshipsOutput, error) {
	out := systemRelationshipsOutput{UID: in.UID, Relationships: []relationship{}}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	sys, err := s.requireSystem(ctx, token, in.UID, "system_relationships")
	if err != nil {
		return nil, out, err
	}
	list, err := s.API.GetSystemRelationships(ctx, token, in.UID)
	if err != nil {
		return nil, out, s.apiError(err, "system_relationships", fmt.Sprintf("no system with UID %q", in.UID))
	}
	out.Total = len(list)
	if len(list) > maxListed {
		list, out.Truncated = list[:maxListed], true
	}
	for _, r := range list {
		direction := "outgoing"
		if r.Direction == "to" {
			direction = "incoming"
		}
		out.Relationships = append(out.Relationships, relationship{Type: r.RelationTypeCode, Direction: direction, OtherSystem: r.ForeignSystemName})
	}

	summary := fmt.Sprintf("%s has %s.", oneLine(sys.Name), plural(out.Total, "relationship", "relationships")) +
		cappedNote(len(out.Relationships), out.Total, "")
	return result(summary, out), out, nil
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
	// Totals before the lists were cut to maxListed.
	SparePartsTotal   int  `json:"spare_parts_total"`
	SparePartForTotal int  `json:"spare_part_for_total"`
	Truncated         bool `json:"truncated,omitempty"`
}

func (s systems) spareParts(ctx context.Context, _ *mcp.CallToolRequest, in systemUIDInput) (*mcp.CallToolResult, systemSparePartsOutput, error) {
	out := systemSparePartsOutput{UID: in.UID}
	token, err := apiToken(ctx)
	if err != nil {
		return nil, out, err
	}

	sys, err := s.requireSystem(ctx, token, in.UID, "system_spare_parts")
	if err != nil {
		return nil, out, err
	}
	spares, err := s.API.GetSystemSpareParts(ctx, token, in.UID)
	if err != nil {
		return nil, out, s.apiError(err, "system_spare_parts", fmt.Sprintf("no system with UID %q", in.UID))
	}
	out.Coverage = spares.Coverage
	out.MinimalCount = spares.MinimalCount
	out.SparePartsTotal, out.SparePartForTotal = len(spares.SpareParts), len(spares.SpareFor)
	out.SpareParts = s.spareSystems(spares.SpareParts)
	out.SparePartFor = s.spareSystems(spares.SpareFor)
	out.Truncated = out.SparePartsTotal > maxListed || out.SparePartForTotal > maxListed

	summary := fmt.Sprintf("%s has %s and is a spare part for %s.", oneLine(sys.Name),
		plural(out.SparePartsTotal, "spare part", "spare parts"), plural(out.SparePartForTotal, "system", "systems"))
	if out.Coverage != nil {
		summary += fmt.Sprintf(" Spare parts coverage: %.0f%%.", *out.Coverage*100)
	}
	if out.Truncated {
		summary += fmt.Sprintf(" Each list shows at most the first %d.", maxListed)
	}
	return result(summary, out), out, nil
}

func (s systems) spareSystems(list []pandaapi.SpareRelated) []spareSystem {
	list = list[:min(len(list), maxListed)]
	spares := make([]spareSystem, 0, len(list))
	for _, r := range list {
		spares = append(spares, spareSystem{
			UID:      r.System.UID,
			Name:     r.System.Name,
			Code:     r.System.SystemCode,
			Location: refName(r.System.Location),
			Coverage: r.Coverage,
			URL:      s.link("system/" + r.System.UID),
		})
	}
	return spares
}

// ---- helpers ------------------------------------------------------------------

func refName(r *pandaapi.Ref) string {
	if r == nil {
		return ""
	}
	return r.Name
}

// toRef keeps a codebook value that has a UID or a name; the API gives
// some, such as a system's attribute, by name only.
func toRef(r *pandaapi.Ref) *ref {
	if r == nil || (r.UID == "" && r.Name == "") {
		return nil
	}
	return &ref{UID: r.UID, Name: r.Name, Code: r.Code}
}

// oneLine collapses line breaks and runs of spaces, so that text from PANDA
// records can't pose as separate lines of a summary.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
