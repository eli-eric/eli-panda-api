package tools

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestSystemsSearch(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/systems": {200, `{"totalCount": 45, "data": [` + systemWithMoney + `]}`},
	}, "https://panda.example.org")

	_, out, err := s.search(signedIn(), nil, systemsSearchInput{Query: " pump ", Page: 2})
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

	assert.Equal(t, "pump", fake.lastQuery().Get("search"), "query is trimmed")
	for _, secret := range []string{"12345", "EUR", "PO-2026-77", "o-1"} {
		assert.NotContains(t, asJSON(t, out), secret, "financial data never reaches the model")
	}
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
			"uid": "s-1", "name": "L3 turbo pump TP-01", "description": "Pump", "systemLevel": "SUBSYSTEMS_AND_PARTS",
			"lastUpdateTime": "2026-12-01T21:37:26Z",
			"systemType": {"uid": "t-1", "name": "Turbomolecular pump", "code": "TMP"},
			"responsible": {"uid": "e-1", "name": "Jane Doe"},
			"importance": null,
			"parentPath": [{"uid": "p-1", "name": "03 - L3 laser", "systemLevel": "KEY_SYSTEMS"}],
			"physicalItem": {"eun": "E-1001", "serialNumber": "SN-9", "price": 12345.67, "currency": "EUR", "notes": "bought cheap",
				"itemUsage": {"uid": "iu-1", "name": "In use"},
				"catalogueItem": {"uid": "c-1", "name": "HiPace 700", "catalogueNumber": "PM P04 000"}},
			"statistics": {"directSubsystemsCount": 1, "subsystemsCount": 3, "sparePartsCount": 2, "sparesForCount": 0, "sp_coverage": 0.5}
		}`},
	}, "")

	_, out, err := s.get(signedIn(), nil, systemGetInput{UID: "s-1"})
	require.NoError(t, err)

	assert.Equal(t, &ref{UID: "t-1", Name: "Turbomolecular pump"}, out.Type)
	assert.Equal(t, &ref{UID: "e-1", Name: "Jane Doe"}, out.Responsible)
	assert.Nil(t, out.Importance)
	assert.Equal(t, []pathItem{{UID: "p-1", Name: "03 - L3 laser", Level: "KEY_SYSTEMS"}}, out.Path)
	require.NotNil(t, out.InstalledItem)
	assert.Equal(t, "E-1001", out.InstalledItem.EUN)
	assert.Equal(t, "In use", out.InstalledItem.Usage)
	assert.Equal(t, "HiPace 700", out.InstalledItem.CatalogueItem.Name)
	assert.Equal(t, 3, out.Counts.AllSubsystems)
	assert.Empty(t, out.URL, "no links without a web URL")

	for _, secret := range []string{"12345", "EUR", "bought cheap"} {
		assert.NotContains(t, asJSON(t, out), secret)
	}
}

func TestSystemGet_ByEUN(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/system/by-eun/E-1001": {200, `{"uid": "s-1", "name": "L3 turbo pump TP-01"}`},
		"/v1/system/s-1":           {200, `{"uid": "s-1", "name": "L3 turbo pump TP-01"}`},
	}, "")

	_, out, err := s.get(signedIn(), nil, systemGetInput{EUN: "E-1001"})
	require.NoError(t, err)
	assert.Equal(t, "s-1", out.UID)
	assert.Len(t, fake.requests, 2, "EUN lookup, then the detail")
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
		"unknown eun (the API answers 500)": {
			systemGetInput{EUN: "NOPE-1"},
			map[string]fakeAnswer{"/v1/system/by-eun/NOPE-1": {500, `{"message":"Internal Server Error"}`}},
			`no system found with EUN "NOPE-1"`, false,
		},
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
		"/v1/system/s-1/history": {200, `[
			{"changedAt": "2026-10-01T08:00:00Z", "changedBy": "Jane Doe", "action": "INSERT", "historyType": "GENERAL", "changes": "[]"},
			{"changedAt": "2026-12-01T09:00:00Z", "changedBy": "John Roe", "action": "UPDATE", "historyType": "GENERAL",
			 "changes": "[{\"field\":\"description\",\"oldValue\":\"old\",\"newValue\":\"new\"}]"},
			{"changedAt": "2026-11-15T09:00:00Z", "changedBy": "John Roe", "action": "UPDATE", "historyType": "SUBSYSTEM",
			 "changes": "not json", "detail": {"systemName": "TP-01 backing pump"}}
		]`},
	}, "")

	_, out, err := s.history(signedIn(), nil, systemHistoryInput{UID: "s-1", Since: "2026-11-01", Limit: 1})
	require.NoError(t, err)

	assert.Equal(t, 2, out.Total, "two entries since November")
	require.Len(t, out.Entries, 1, "limited to one")
	assert.Equal(t, "2026-12-01T09:00:00Z", out.Entries[0].When, "newest first")
	assert.Equal(t, []fieldChange{{Field: "description", OldValue: "old", NewValue: "new"}}, out.Entries[0].Changes)

	_, all, err := s.history(signedIn(), nil, systemHistoryInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Equal(t, 3, all.Total)
	assert.Equal(t, "not json", all.Entries[1].Changes, "unparseable changes are passed on as text")
	assert.Equal(t, "TP-01 backing pump", all.Entries[1].RelatedSystem)

	_, _, err = s.history(signedIn(), nil, systemHistoryInput{UID: "s-1", Since: "1.11.2026"})
	assert.ErrorContains(t, err, "YYYY-MM-DD")
}

func TestSystemChildrenRelationshipsAndSpares(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/system/s-1/subsystems":    {200, `[{"uid": "c-1", "name": "TP-01 backing pump"}]`},
		"/v1/system/s-1/relationships": {200, `[{"direction": "to", "relationTypeCode": "HAS_SUBSYSTEM", "foreignSystemName": "03 - L3 laser"}, {"direction": "from", "relationTypeCode": "HAS_SUBSYSTEM", "foreignSystemName": "TP-01 backing pump"}]`},
		"/v1/system/s-1/spare-parts":   {200, `{"sp_coverage": 0.5, "minimalSpareParstCount": 2, "spareParts": [{"coverage": 1, "system": {"uid": "sp-1", "name": "Spare TP", "location": {"uid": "l-2", "name": "Store"}}}], "spareFor": []}`},
	}, "https://panda.example.org")

	_, children, err := s.children(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Equal(t, "TP-01 backing pump", children.Children[0].Name)

	_, rel, err := s.relationships(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Equal(t, []relationship{
		{Type: "HAS_SUBSYSTEM", Direction: "incoming", OtherSystem: "03 - L3 laser"},
		{Type: "HAS_SUBSYSTEM", Direction: "outgoing", OtherSystem: "TP-01 backing pump"},
	}, rel.Relationships)

	_, spares, err := s.spareParts(signedIn(), nil, systemUIDInput{UID: "s-1"})
	require.NoError(t, err)
	assert.Equal(t, 0.5, *spares.Coverage)
	assert.Equal(t, "Store", spares.SpareParts[0].Location)
	assert.Equal(t, "https://panda.example.org/system/sp-1", spares.SpareParts[0].URL)
	assert.NotNil(t, spares.SparePartFor)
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
