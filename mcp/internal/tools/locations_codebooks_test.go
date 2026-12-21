package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"panda/mcp/internal/identity"
)

func TestZonesList(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/zones": {200, `{"totalCount": 62, "data": [
			{"uid": "z-1", "name": "L3 laser", "code": "03", "notes": "", "defaultParentSystem": {"uid": "s-3", "name": "03 - L3 laser"}},
			{"uid": "z-2", "name": "L3 compressor", "code": "03.1", "parentZone": {"uid": "z-1", "name": "L3 laser", "code": "03"}}
		]}`},
	}, "")
	l := locations(s)

	res, out, err := l.zones(signedIn(), nil, zonesListInput{Search: " l3 ", Page: 2})
	require.NoError(t, err)

	assert.Equal(t, 62, out.Total, "the API's total, not the length of the page")
	assert.Equal(t, 50, out.PageSize, "default page size")
	assert.Equal(t, 0, out.NextPage, "page 2 of 50 covers 62")
	assert.Equal(t, zone{UID: "z-1", Name: "L3 laser", Code: "03", SystemTree: &ref{UID: "s-3", Name: "03 - L3 laser"}}, out.Zones[0])
	assert.Equal(t, &ref{UID: "z-1", Name: "L3 laser", Code: "03"}, out.Zones[1].ParentZone)
	assert.Equal(t, "Found 62 zones. Showing 51–52.", summaryOf(t, res, out))

	assert.Equal(t, "l3", fake.lastQuery().Get("search"), "the API searches")
	assert.JSONEq(t, `{"page": 2, "pageSize": 50}`, fake.lastQuery().Get("pagination"))

	_, first, err := l.zones(signedIn(), nil, zonesListInput{PageSize: 1000})
	require.NoError(t, err)
	assert.Equal(t, 100, first.PageSize, "page size is capped at 100")
	assert.Zero(t, first.NextPage, "62 zones fit on one page of 100")
}

func TestRoomCardGet(t *testing.T) {
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/room-card/layout/location/LB.1.40": {200, `{"uid": "rc-1", "name": "Clean room LB.1.40", "status": "OK",
			"statusColor": "#00ff00", "purityClass": "ISO 7",
			"operationalState": {"uid": "os-1", "name": "In operation"},
			"location": {"uid": "l-1", "name": "LB.1.40 - clean room", "code": "LB.1.40"}}`},
	}, "")
	l := locations(s)

	res, out, err := l.roomCard(signedIn(), nil, roomCardInput{LocationCode: " LB.1.40 "})
	require.NoError(t, err)
	assert.Equal(t, roomCardOutput{
		LocationCode: "LB.1.40", LocationName: "LB.1.40 - clean room", Name: "Clean room LB.1.40",
		Status: "OK", OperationalState: "In operation", PurityClass: "ISO 7",
	}, out)
	assert.Equal(t, "Room card of LB.1.40 (Clean room LB.1.40): status OK, operational state In operation, purity class ISO 7.",
		summaryOf(t, res, out))

	_, _, err = l.roomCard(signedIn(), nil, roomCardInput{LocationCode: "X.9.99"})
	assert.ErrorContains(t, err, `no room card for location "X.9.99"`)

	_, _, err = l.roomCard(signedIn(), nil, roomCardInput{})
	assert.ErrorContains(t, err, "location_code is required")
}

func TestCodebookValues(t *testing.T) {
	s, fake, _ := newSystems(t, map[string]fakeAnswer{
		// A small codebook: the API ignores the search and returns everything.
		"/v1/codebook/SYSTEM_TYPE": {200, `{"metadata": {"code": "SYSTEM_TYPE", "type": "SIMPLE"}, "data": [
			{"uid": "t-1", "name": "Active vacuum devices > Turbomolecular pump"},
			{"uid": "t-2", "name": "Optics > Mirror"},
			{"uid": "t-3", "name": "Active vacuum devices > Pirani vacuum gauge"}
		]}`},
		"/v1/codebook/LOCATION": {200, `{"metadata": {"type": "AUTOCOMPLETE"}, "data": [{"uid": "", "name": "A.00.01 - main entrance hall - Atrium"}]}`},
		// A large codebook: the API searches, ignoring diacritics.
		"/v1/codebook/TEAM": {200, `{"metadata": {"code": "TEAM", "type": "AUTOCOMPLETE"}, "data": [{"uid": "tm-1", "name": "Tým čerpadel"}]}`},
	}, "")
	s.Codebooks = []string{"LOCATION", "SYSTEM_TYPE", "TEAM"}
	c := codebooks(s)

	res, out, err := c.values(signedIn(), nil, codebookValuesInput{Codebook: "SYSTEM_TYPE", Search: "VACUUM", Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, 2, out.Total, "filtered here because the API ignores search for small codebooks")
	assert.Equal(t, []codebookValue{{UID: "t-1", Name: "Active vacuum devices > Turbomolecular pump"}}, out.Values)
	assert.True(t, out.Truncated)
	assert.Equal(t, "VACUUM", fake.lastQuery().Get("searchText"), "the search still goes to the API for large codebooks")
	assert.Equal(t, `SYSTEM_TYPE has 2 values matching "VACUUM". Showing the first 1 of 2. Narrow the search or raise the limit (up to 500).`,
		summaryOf(t, res, out))

	_, team, err := c.values(signedIn(), nil, codebookValuesInput{Codebook: "TEAM", Search: "cerpadel"})
	require.NoError(t, err)
	assert.Equal(t, []codebookValue{{UID: "tm-1", Name: "Tým čerpadel"}}, team.Values, "the API's matches are kept")

	_, loc, err := c.values(signedIn(), nil, codebookValuesInput{Codebook: "LOCATION"})
	require.NoError(t, err)
	assert.False(t, loc.Truncated)
	assert.NotContains(t, asJSON(t, loc), `"uid"`, "empty UIDs are left out")
}

func TestCodebookValues_AllowlistInTheHandler(t *testing.T) {
	s, fake, _ := newSystems(t, nil, "")
	s.Codebooks = []string{"SYSTEM_TYPE"}

	_, _, err := codebooks(s).values(signedIn(), nil, codebookValuesInput{Codebook: "EMPLOYEE"})
	assert.ErrorContains(t, err, `codebook "EMPLOYEE" isn't available; use one of SYSTEM_TYPE`)
	assert.Empty(t, fake.requests, "the API is never asked")
}

// TestCodebookValues_SchemaRejectsOtherCodebooks calls the tool through an
// MCP server: the SDK rejects a codebook outside the allowlist before the
// handler runs, because the schema lists the allowed ones.
func TestCodebookValues_SchemaRejectsOtherCodebooks(t *testing.T) {
	tools := codebooksTools(Deps{Codebooks: []string{"SYSTEM_TYPE", "ZONE"}})
	require.Len(t, tools, 1)

	schema, err := json.Marshal(tools[0].Spec.InputSchema)
	require.NoError(t, err)
	assert.Contains(t, string(schema), `"enum":["SYSTEM_TYPE","ZONE"]`)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	tools[0].AddTo(server)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx := context.Background()
	_, err = server.Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "codebook_values", Arguments: map[string]any{"codebook": "EMPLOYEE"}})
	rejected := err != nil || (result != nil && result.IsError)
	require.True(t, rejected, "EMPLOYEE must be rejected")
	message := fmt.Sprint(err)
	if result != nil && len(result.Content) > 0 {
		message += result.Content[0].(*mcp.TextContent).Text
	}
	assert.NotContains(t, message, "not signed in", "rejected by the schema, before the handler")
}

func TestCodebookValues_NotOfferedWithoutAllowedCodebooks(t *testing.T) {
	assert.Empty(t, codebooksTools(Deps{}))
}

func TestCatalog_AllToolsRegister(t *testing.T) {
	catalog := Catalog(Deps{Codebooks: []string{"SYSTEM_TYPE"}})

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	names := []string{}
	for _, tool := range catalog {
		require.NotPanics(t, func() { tool.AddTo(server) }, tool.Name())
		assert.True(t, strings.HasSuffix(strings.TrimSpace(tool.Spec.Description), "."), "%s: description is a sentence", tool.Name())
		names = append(names, tool.Name())
	}
	assert.ElementsMatch(t, []string{
		"search", "fetch",
		"systems_search", "system_get", "system_children", "system_history", "system_relationships", "system_spare_parts",
		"catalogue_items_search", "catalogue_item_get", "catalogue_item_statistics", "catalogue_categories",
		"zones_list", "room_card_get", "codebook_values",
	}, names)
}

func TestCodebookValues_APICap(t *testing.T) {
	values := make([]string, 500)
	for i := range values {
		values[i] = fmt.Sprintf(`{"uid": "l-%d", "name": "Room %d"}`, i, i)
	}
	s, _, _ := newSystems(t, map[string]fakeAnswer{
		"/v1/codebook/LOCATION": {200, `{"metadata": {"type": "AUTOCOMPLETE"}, "data": [` + strings.Join(values, ",") + `]}`},
	}, "")
	s.Codebooks = []string{"LOCATION"}

	res, out, err := codebooks(s).values(signedIn(), nil, codebookValuesInput{Codebook: "LOCATION", Limit: 500})
	require.NoError(t, err)
	assert.True(t, out.Truncated)
	assert.Equal(t, "LOCATION has at least 500 values. Narrow the search to see others.", summaryOf(t, res, out))
}

func TestCodebookValues_BasicsRole(t *testing.T) {
	// The API answers 401 for codebooks of its generic path when the user
	// lacks the basics role, as it does for a rejected token.
	s, _, _ := newSystems(t, map[string]fakeAnswer{"/v1/codebook/UNIT": {401, ``}}, "")
	s.Codebooks = []string{"UNIT"}

	_, _, err := codebooks(s).values(signedIn(), nil, codebookValuesInput{Codebook: "UNIT"})
	assert.EqualError(t, err, "reading UNIT needs the PANDA role basics, which your account doesn't have")

	withBasics := identity.NewContext(context.Background(), &identity.Identity{
		Roles: []string{"systems-view", "basics"}, APIToken: "user-token",
	})
	_, _, err = codebooks(s).values(withBasics, nil, codebookValuesInput{Codebook: "UNIT"})
	assert.ErrorContains(t, err, "your sign-in was rejected", "with basics, a 401 is about the token")
}
