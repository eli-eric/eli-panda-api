package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"panda/mcp/internal/identity"
	"panda/mcp/internal/pandaapi"
	"panda/mcp/internal/toolset"
)

// fakeAPI serves canned answers per path and records the requests.
type fakeAPI struct {
	mu       sync.Mutex
	answers  map[string]fakeAnswer
	requests []*http.Request
}

type fakeAnswer struct {
	status int
	body   string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r)
	answer, ok := f.answers[r.URL.Path]
	f.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(answer.status)
	_, _ = w.Write([]byte(answer.body))
}

func (f *fakeAPI) lastQuery() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[len(f.requests)-1].URL.Query()
}

// newSystems returns the systems tools against a fake API, plus a buffer
// holding the tools' log.
func newSystems(t *testing.T, answers map[string]fakeAnswer, webURL string) (systems, *fakeAPI, *bytes.Buffer) {
	t.Helper()
	fake := &fakeAPI{answers: answers}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	apiURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	deps := Deps{API: pandaapi.New(apiURL, time.Second)}
	if webURL != "" {
		deps.WebURL, err = url.Parse(webURL)
		require.NoError(t, err)
	}
	logs := &bytes.Buffer{}
	deps.Logger = zerolog.New(logs)
	return systems{deps}, fake, logs
}

func signedIn() context.Context {
	return identity.NewContext(context.Background(), &identity.Identity{
		UserUID: "u-1", Roles: []string{"systems-view"}, APIToken: "user-token",
	})
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

// systemWithMoney is what the API really returns: physical items include
// price, currency and order data, which tools must never pass on.
const systemWithMoney = `{
	"uid": "s-1", "name": "L3 turbo pump TP-01", "systemCode": "L3-VAC-TP01", "systemAlias": null,
	"systemLevel": "SUBSYSTEMS_AND_PARTS", "hasSubsystems": true,
	"systemType": {"uid": "t-1", "name": "Turbomolecular pump"},
	"zone": {"uid": "z-1", "name": "L3 laser"}, "location": {"uid": "l-1", "name": "LB.1.40"},
	"physicalItem": {"uid": "pi-1", "eun": "E-1001", "price": 12345.67, "currency": "EUR",
		"orderNumber": "PO-2026-77", "orderUid": "o-1"}
}`

// summaryOf returns a tool result's text summary and checks that the
// structured output follows it as JSON.
func summaryOf(t *testing.T, res *mcp.CallToolResult, out any) string {
	t.Helper()
	require.NotNil(t, res)
	require.Len(t, res.Content, 2)
	summary, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	data, ok := res.Content[1].(*mcp.TextContent)
	require.True(t, ok)
	assert.JSONEq(t, asJSON(t, out), data.Text)
	return summary.Text
}

// queriesTo returns the queries of the requests sent to path, in order.
func queriesTo(fake *fakeAPI, path string) []url.Values {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	var queries []url.Values
	for _, r := range fake.requests {
		if r.URL.Path == path {
			queries = append(queries, r.URL.Query())
		}
	}
	return queries
}

// systemDetail is the answer for GET /v1/system/s-1, which tools that list
// something of a system ask for first.
var systemDetail = fakeAnswer{200, `{"uid": "s-1", "name": "L3 turbo pump TP-01"}`}

func TestSystemsSearch(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/systems": {200, `{"totalCount": 45, "data": [` + systemWithMoney + `]}`},
	}, "https://panda.example.org")

	res, out, err := s.search(signedIn(), nil, systemsSearchInput{Query: " pump ", Page: 2})
	require.NoError(t, err)

	assert.Equal(t, 45, out.Total)
	assert.Equal(t, 2, out.Page)
	assert.Equal(t, 20, out.PageSize, "default page size")
	assert.Equal(t, 3, out.NextPage)
	assert.Equal(t, systemSummary{
		UID: "s-1", Name: "L3 turbo pump TP-01", Code: "L3-VAC-TP01", Level: "SUBSYSTEMS_AND_PARTS",
		Type: "Turbomolecular pump", Zone: "L3 laser", Location: "LB.1.40", HasSubsystems: true,
		URL: "https://panda.example.org/system/s-1",
	}, out.Systems[0])
	assert.Equal(t, "Found 45 systems. Showing 21–21. Ask for page 3 for more.", summaryOf(t, res, out))

	assert.Equal(t, "pump", fake.lastQuery().Get("search"), "query is trimmed")
	for _, secret := range []string{"12345", "EUR", "PO-2026-77", "o-1"} {
		assert.NotContains(t, asJSON(t, out), secret, "financial data never reaches the model")
	}
}

func TestSystemsSearch_LuceneSyntaxIsNotSent(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/systems": {200, `{"totalCount": 0, "data": []}`},
	}, "")

	res, out, err := s.search(signedIn(), nil, systemsSearchInput{Query: `L3-VAC-TP01 (pump) "turbo"`})
	require.NoError(t, err)
	assert.Equal(t, "L3 VAC TP01 pump turbo", fake.lastQuery().Get("search"))
	assert.Equal(t, "No systems found.", summaryOf(t, res, out))

	_, _, err = s.search(signedIn(), nil, systemsSearchInput{Query: `"*:"`})
	assert.ErrorContains(t, err, "query must contain letters or digits")
}

func TestSystemsSearch_LastPageAndPageSizeCap(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/systems": {200, `{"totalCount": 3, "data": []}`},
	}, "")

	_, out, err := s.search(signedIn(), nil, systemsSearchInput{PageSize: 500})
	require.NoError(t, err)

	assert.Equal(t, 100, out.PageSize, "page size is capped at 100")
	assert.Zero(t, out.NextPage)
	assert.NotNil(t, out.Systems, "an empty result is [] rather than null")
	assert.JSONEq(t, `{"page": 1, "pageSize": 100}`, fake.lastQuery().Get("pagination"))
}

func TestSystemsSearch_RejectsUnknownLevel(t *testing.T) {
	s, _, _ := newSystems(t, nil, "")

	_, _, err := s.search(signedIn(), nil, systemsSearchInput{SystemLevels: []string{"TRASH"}})
	assert.ErrorContains(t, err, `unknown system level "TRASH"`)
}

func TestSystemGet(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/system/s-1": {200, `{
			"uid": "s-1", "name": "L3 turbo pump TP-01", "systemCode": "L3-VAC-TP01", "description": "Pump",
			"systemLevel": "SUBSYSTEMS_AND_PARTS", "lastUpdateTime": "2026-12-01T21:37:26Z",
			"systemType": {"uid": "t-1", "name": "Turbomolecular pump", "code": "TMP"},
			"location": {"uid": "l-1", "name": "Laser hall", "code": "LB.1.40"},
			"attribute": {"name": "Vacuum"},
			"responsible": {"uid": "e-1", "name": "Jane Doe"},
			"owner": {"uid": "e-2", "name": "John Roe"},
			"importance": null,
			"parentPath": [{"uid": "p-1", "name": "03 - L3 laser", "systemLevel": "KEY_SYSTEMS"}],
			"physicalItem": {"eun": "E-1001", "serialNumber": "SN-9", "price": 12345.67, "currency": "EUR", "notes": "bought cheap",
				"itemUsage": {"uid": "iu-1", "name": "In use"},
				"catalogueItem": {"uid": "c-1", "name": "HiPace 700", "catalogueNumber": "PM P04 000"}},
			"statistics": {"directSubsystemsCount": 1, "subsystemsCount": 3, "sparePartsCount": 2, "sparesForCount": 0, "sp_coverage": 0.5}
		}`},
	}, "")

	res, out, err := s.get(signedIn(), nil, systemGetInput{UID: "s-1"})
	require.NoError(t, err)

	assert.Equal(t, &ref{UID: "t-1", Name: "Turbomolecular pump", Code: "TMP"}, out.Type)
	assert.Equal(t, &ref{UID: "l-1", Name: "Laser hall", Code: "LB.1.40"}, out.Location, "room_card_get needs the location code")
	assert.Equal(t, &ref{Name: "Vacuum"}, out.Attribute, "a value without a UID is kept")
	assert.Nil(t, out.Importance)
	assert.Equal(t, []pathItem{{UID: "p-1", Name: "03 - L3 laser", Level: "KEY_SYSTEMS"}}, out.Path)
	require.NotNil(t, out.InstalledItem)
	assert.Equal(t, "E-1001", out.InstalledItem.EUN)
	assert.Equal(t, "In use", out.InstalledItem.Usage)
	assert.Equal(t, "HiPace 700", out.InstalledItem.CatalogueItem.Name)
	assert.Equal(t, 3, out.Counts.AllSubsystems)
	assert.Empty(t, out.URL, "no links without a web URL")
	assert.Equal(t, "L3 turbo pump TP-01 (L3-VAC-TP01), Turbomolecular pump, location Laser hall, part of 03 - L3 laser, "+
		"1 direct subsystem, 2 spare parts.", summaryOf(t, res, out))

	for _, secret := range []string{"12345", "EUR", "bought cheap", "Jane Doe", "John Roe"} {
		assert.NotContains(t, asJSON(t, out), secret, "neither money nor people reach the model")
	}
}

// systemsWithEUN answers GET /v1/systems with systems whose EUN contains
// the one asked for, as the API's EUN filter does.
func systemsWithEUN(total int, systems ...[2]string) fakeAnswer {
	items := make([]string, 0, len(systems))
	for _, s := range systems {
		items = append(items, fmt.Sprintf(`{"uid": %q, "name": "Pump %s", "physicalItem": {"eun": %q}}`, s[0], s[0], s[1]))
	}
	return fakeAnswer{200, fmt.Sprintf(`{"totalCount": %d, "data": [%s]}`, total, strings.Join(items, ","))}
}

func TestSystemGet_ByEUN(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/systems":    systemsWithEUN(2, [2]string{"s-2", "E-10011"}, [2]string{"s-1", "E-1001"}),
		"/v1/system/s-1": systemDetail,
	}, "")

	_, out, err := s.get(signedIn(), nil, systemGetInput{EUN: "e-1001"})
	require.NoError(t, err)
	assert.Equal(t, "s-1", out.UID, "the exact EUN, ignoring case")

	queries := queriesTo(fake, "/v1/systems")
	require.Len(t, queries, 1)
	assert.JSONEq(t, `[{"id":"eun","value":"e-1001"}]`, queries[0].Get("columnFilter"))
	assert.JSONEq(t, `{"page": 1, "pageSize": 100}`, queries[0].Get("pagination"))
}

func TestSystemGet_ByEUNErrors(t *testing.T) {
	notMatching := make([][2]string, 100)
	for i := range notMatching {
		notMatching[i] = [2]string{fmt.Sprintf("s-%d", i), fmt.Sprintf("E-1%03d", i)}
	}

	for name, tc := range map[string]struct {
		answer fakeAnswer
		want   string
		pages  int
	}{
		"none":          {systemsWithEUN(0), `no system found with EUN "E-1"`, 1},
		"only partial":  {systemsWithEUN(1, [2]string{"s-1", "E-12"}), `no system found with EUN "E-1"`, 1},
		"several exact": {systemsWithEUN(2, [2]string{"s-1", "E-1"}, [2]string{"s-2", "e-1"}), `EUN "E-1" belongs to 2 systems: Pump s-1 (uid s-1), Pump s-2 (uid s-2)`, 1},
		"too many to check": {systemsWithEUN(600, notMatching...),
			`no exact match for EUN "E-1" among the first 500 systems whose EUN contains it; give the full EUN`, 5},
		"api failure": {fakeAnswer{500, ``}, "PANDA couldn't answer right now", 1},
	} {
		t.Run(name, func(t *testing.T) {
			s, fake, _ := newSystems(t, map[string]fakeAnswer{"/v1/systems": tc.answer}, "")

			_, _, err := s.get(signedIn(), nil, systemGetInput{EUN: "E-1"})
			assert.ErrorContains(t, err, tc.want)
			assert.Len(t, queriesTo(fake, "/v1/systems"), tc.pages)
		})
	}
}

func TestSystemGet_Errors(t *testing.T) {
	for name, tc := range map[string]struct {
		input   systemGetInput
		answers map[string]fakeAnswer
		want    string
		logged  bool
	}{
		"neither uid nor eun": {systemGetInput{}, nil, "give either uid or eun", false},
		"both uid and eun":    {systemGetInput{UID: "s-1", EUN: "E-1"}, nil, "give either uid or eun", false},
		"unknown uid":         {systemGetInput{UID: "nope"}, nil, `no system with UID "nope"`, false},
		"no permission": {
			systemGetInput{UID: "s-1"},
			map[string]fakeAnswer{"/v1/system/s-1": {403, ``}},
			"doesn't have permission", false,
		},
		"api failure is logged, not shown": {
			systemGetInput{UID: "s-1"},
			map[string]fakeAnswer{"/v1/system/s-1": {502, ``}},
			"PANDA couldn't answer right now", true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, logs := newSystems(t, tc.answers, "")

			_, _, err := s.get(signedIn(), nil, tc.input)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.NotContains(t, err.Error(), "127.0.0.1", "API addresses never reach the model")
			if tc.logged {
				assert.Contains(t, logs.String(), "status 502")
			}
		})
	}
}

func TestSystemHistory(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/system/s-1": systemDetail,
		"/v1/system/s-1/history": {200, `[
			{"changedAt": "2026-10-01T08:00:00Z", "changedBy": "Jane Doe", "action": "INSERT", "historyType": "GENERAL", "changes": "[]"},
			{"changedAt": "2026-12-01T09:00:00+01:00", "changedBy": "John Roe", "action": "UPDATE", "historyType": "GENERAL",
			 "changes": "[{\"field\":\"responsible\",\"oldValue\":\"Jane Doe\",\"newValue\":\"John Roe\"}]"},
			{"changedAt": "2026-12-01T08:30:00Z", "changedBy": "John Roe", "action": "UPDATE", "historyType": "GENERAL",
			 "changes": "[{\"field\":\"description\",\"oldValue\":\"old\",\"newValue\":\"new\"},{\"field\":\"notes\",\"oldValue\":\"\",\"newValue\":\"call Jane\"},{\"field\":\"IS_SPARE_FOR\",\"oldValue\":null,\"newValue\":\"TP-02\"}]"},
			{"changedAt": "2026-11-15T09:00:00Z", "changedBy": "John Roe", "action": "UPDATE", "historyType": "SUBSYSTEM",
			 "changes": "not json", "detail": {"systemName": "TP-01 backing pump"}}
		]`},
	}, "")

	res, out, err := s.history(signedIn(), nil, systemHistoryInput{UID: "s-1", Since: "2026-11-01", Limit: 1})
	require.NoError(t, err)

	assert.Equal(t, 3, out.Total, "three entries since November")
	require.Len(t, out.Entries, 1, "limited to one")
	assert.Equal(t, "2026-12-01T08:30:00Z", out.Entries[0].When, "newest first, comparing times rather than text")
	assert.Equal(t, []fieldChange{
		{Field: "description", OldValue: "old", NewValue: "new"},
		{Field: "notes", Hidden: true},
		{Field: "IS_SPARE_FOR", NewValue: "TP-02"},
	}, out.Entries[0].Changes)
	assert.Equal(t, "L3 turbo pump TP-01 has 3 changes since 2026-11-01. Showing the first 1 of 3. "+
		"Ask with a higher limit (up to 100) or a later since date for others. "+
		"Who made each change is not shown, and changes to people or notes have their values hidden.", summaryOf(t, res, out))

	_, all, err := s.history(signedIn(), nil, systemHistoryInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Equal(t, 4, all.Total)
	assert.Equal(t, []fieldChange{{Field: "responsible", Hidden: true}}, all.Entries[1].Changes)
	assert.Nil(t, all.Entries[2].Changes, "unparseable changes are dropped, not passed on as text")
	assert.Equal(t, "TP-01 backing pump", all.Entries[2].RelatedSystem)
	for _, person := range []string{"Jane", "John Roe"} {
		assert.NotContains(t, asJSON(t, all), person, "people never reach the model")
	}

	_, _, err = s.history(signedIn(), nil, systemHistoryInput{UID: "s-1", Since: "1.11.2026"})
	assert.ErrorContains(t, err, "YYYY-MM-DD")
}

func TestSystemChildrenRelationshipsAndSpares(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/system/s-1":               systemDetail,
		"/v1/system/s-1/subsystems":    {200, `[{"uid": "c-1", "name": "TP-01 backing pump"}]`},
		"/v1/system/s-1/relationships": {200, `[{"direction": "to", "relationTypeCode": "HAS_SUBSYSTEM", "foreignSystemName": "03 - L3 laser"}, {"direction": "from", "relationTypeCode": "HAS_SUBSYSTEM", "foreignSystemName": "TP-01 backing pump"}]`},
		"/v1/system/s-1/spare-parts":   {200, `{"sp_coverage": 0.5, "minimalSpareParstCount": 2, "spareParts": [{"coverage": 1, "system": {"uid": "sp-1", "name": "Spare TP", "location": {"uid": "l-2", "name": "Store"}}}], "spareFor": []}`},
	}, "https://panda.example.org")

	res, children, err := s.children(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Equal(t, "TP-01 backing pump", children.Children[0].Name)
	assert.Equal(t, 1, children.Total)
	assert.Equal(t, "L3 turbo pump TP-01 has 1 direct subsystem.", summaryOf(t, res, children))

	res, rel, err := s.relationships(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Equal(t, []relationship{
		{Type: "HAS_SUBSYSTEM", Direction: "incoming", OtherSystem: "03 - L3 laser"},
		{Type: "HAS_SUBSYSTEM", Direction: "outgoing", OtherSystem: "TP-01 backing pump"},
	}, rel.Relationships)
	assert.Equal(t, "L3 turbo pump TP-01 has 2 relationships.", summaryOf(t, res, rel))

	res, spares, err := s.spareParts(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Equal(t, 0.5, *spares.Coverage)
	assert.Equal(t, "Store", spares.SpareParts[0].Location)
	assert.Equal(t, "https://panda.example.org/system/sp-1", spares.SpareParts[0].URL)
	assert.NotNil(t, spares.SparePartFor)
	assert.Equal(t, "L3 turbo pump TP-01 has 1 spare part and is a spare part for 0 systems. Spare parts coverage: 50%.",
		summaryOf(t, res, spares))
}

func TestSystemLists_AreCapped(t *testing.T) {
	many := func(item string) string {
		items := make([]string, 150)
		for i := range items {
			items[i] = strings.ReplaceAll(item, "N", fmt.Sprint(i))
		}
		return "[" + strings.Join(items, ",") + "]"
	}
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/system/s-1":               systemDetail,
		"/v1/system/s-1/subsystems":    {200, many(`{"uid": "c-N", "name": "Part N"}`)},
		"/v1/system/s-1/relationships": {200, many(`{"direction": "from", "relationTypeCode": "HAS_SUBSYSTEM", "foreignSystemName": "Part N"}`)},
		"/v1/system/s-1/spare-parts":   {200, `{"spareParts": ` + many(`{"system": {"uid": "sp-N", "name": "Spare N"}}`) + `, "spareFor": []}`},
	}, "")

	res, children, err := s.children(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Len(t, children.Children, 100)
	assert.Equal(t, 150, children.Total)
	assert.True(t, children.Truncated)
	assert.Equal(t, "L3 turbo pump TP-01 has 150 direct subsystems. Showing the first 100 of 150. "+
		"Use systems_search with within_system_uid to page through all of them.", summaryOf(t, res, children))

	_, rel, err := s.relationships(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Len(t, rel.Relationships, 100)
	assert.Equal(t, 150, rel.Total)
	assert.True(t, rel.Truncated)

	res, spares, err := s.spareParts(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Len(t, spares.SpareParts, 100)
	assert.Equal(t, 150, spares.SparePartsTotal)
	assert.True(t, spares.Truncated)
	assert.Contains(t, summaryOf(t, res, spares), "Each list shows at most the first 100.")
}

// TestSystemLists_UnknownSystem checks that the list tools report an unknown
// system instead of an empty list, which is what the API's list endpoints
// answer.
func TestSystemLists_UnknownSystem(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/system/nope/subsystems":    {200, `[]`},
		"/v1/system/nope/history":       {200, `[]`},
		"/v1/system/nope/relationships": {200, `[]`},
		"/v1/system/nope/spare-parts":   {200, `{}`},
	}, "")
	in := systemUIDInput{UID: "nope"}

	_, _, err := s.children(signedIn(), nil, in)
	assert.EqualError(t, err, `no system with UID "nope"`)
	_, _, err = s.history(signedIn(), nil, systemHistoryInput{UID: "nope"})
	assert.EqualError(t, err, `no system with UID "nope"`)
	_, _, err = s.relationships(signedIn(), nil, in)
	assert.EqualError(t, err, `no system with UID "nope"`)
	_, _, err = s.spareParts(signedIn(), nil, in)
	assert.EqualError(t, err, `no system with UID "nope"`)

	for _, r := range fake.requests {
		assert.Equal(t, "/v1/system/nope", r.URL.Path, "only the existence check is sent")
	}

	_, _, err = s.children(signedIn(), nil, systemUIDInput{UID: " "})
	assert.EqualError(t, err, "uid is required")
}

func TestSystemsTools_NeedSignIn(t *testing.T) {
	s, fake, _ := newSystems(t, nil, "")

	_, _, err := s.search(context.Background(), nil, systemsSearchInput{})
	assert.ErrorIs(t, err, errNotSignedIn)
	assert.Empty(t, fake.requests, "no API call without a token")
}

// TestCatalog_RegistersOnAServer checks that every tool passes the policy's
// rules and that the SDK accepts its schemas.
func TestCatalog_RegistersOnAServer(t *testing.T) {
	catalog := Catalog(Deps{})

	policy, err := toolset.NewPolicy(catalog, toolset.All, nil)
	require.NoError(t, err)

	tools := policy.ToolsFor(&identity.Identity{Roles: []string{"systems-view"}})
	names := make([]string, 0, len(tools))
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	for _, tool := range tools {
		require.NotPanics(t, func() { tool.AddTo(server) }, tool.Name())
		assert.True(t, strings.HasSuffix(strings.TrimSpace(tool.Spec.Description), "."), "%s: description is a sentence", tool.Name())
		names = append(names, tool.Name())
	}
	assert.ElementsMatch(t, []string{
		"search", "fetch",
		"systems_search", "system_get", "system_children", "system_history", "system_relationships", "system_spare_parts",
	}, names, "systems-view also opens search and fetch, which then cover systems")
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u
}

func TestSystemGet_EUNNetworkFailureIsNotNotFound(t *testing.T) {
	s, _, logs := newSystems(t, nil, "")
	s.API = pandaapi.New(mustURL(t, "http://127.0.0.1:1"), 100*time.Millisecond) // nothing listens on port 1

	_, _, err := s.get(signedIn(), nil, systemGetInput{EUN: "E-1"})
	assert.ErrorContains(t, err, "PANDA couldn't answer right now", "an outage isn't reported as an unknown EUN")
	assert.Contains(t, logs.String(), "PANDA API call failed")
}
