package graphql

import (
	"net/url"
	"testing"
)

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestParseGraphQLSingle(t *testing.T) {
	body := []byte(`{"query":"query GetUser($id: ID!) { user(id: $id) { name } }","variables":{"id":"7"}}`)
	ops := Parse("POST", mustURL(t, "https://a.com/graphql"), "application/json", body)
	if len(ops) != 1 || ops[0].Type != "query" || ops[0].Name != "GetUser" || string(ops[0].Variables) != `{"id":"7"}` {
		t.Fatalf("ops = %+v", ops)
	}
}

func TestParseGraphQLMutationAndOperationNameWins(t *testing.T) {
	body := []byte(`{"operationName":"Explicit","query":"# comment query Fake\nmutation Other { x }"}`)
	ops := Parse("POST", mustURL(t, "https://a.com/api"), "application/json", body)
	if len(ops) != 1 || ops[0].Type != "mutation" || ops[0].Name != "Explicit" {
		t.Fatalf("ops = %+v", ops)
	}
}

func TestParseGraphQLShorthandQuery(t *testing.T) {
	ops := Parse("POST", mustURL(t, "https://a.com/api"), "application/json", []byte(`{"query":"{ me { id } }"}`))
	if len(ops) != 1 || ops[0].Type != "query" || ops[0].Name != "" {
		t.Fatalf("ops = %+v", ops)
	}
}

func TestParseGraphQLBatch(t *testing.T) {
	body := []byte(`[{"query":"query A { a }"},{"query":"mutation B { b }"},{"foo":1}]`)
	ops := Parse("POST", mustURL(t, "https://a.com/graphql"), "application/json", body)
	if len(ops) != 2 || ops[0].Name != "A" || ops[1].Type != "mutation" || ops[1].Name != "B" {
		t.Fatalf("ops = %+v", ops)
	}
}

func TestParseGraphQLGet(t *testing.T) {
	u := mustURL(t, `https://a.com/graphql?query=query%20Q%20%7B%20a%20%7D&variables=%7B%22x%22%3A1%7D&operationName=Q`)
	ops := Parse("GET", u, "", nil)
	if len(ops) != 1 || ops[0].Name != "Q" || string(ops[0].Variables) != `{"x":1}` {
		t.Fatalf("ops = %+v", ops)
	}
	if got := Parse("GET", mustURL(t, "https://a.com/page?x=1"), "", nil); got != nil {
		t.Fatalf("a plain GET is not GraphQL: %+v", got)
	}
}

func TestParseGraphQLPersisted(t *testing.T) {
	u := mustURL(t, `https://a.com/graphql?operationName=Home&extensions=%7B%22persistedQuery%22%3A%7B%22version%22%3A1%2C%22sha256Hash%22%3A%22abc%22%7D%7D`)
	ops := Parse("GET", u, "", nil)
	if len(ops) != 1 || !ops[0].Persisted || ops[0].Name != "Home" {
		t.Fatalf("GET persisted: %+v", ops)
	}
	body := []byte(`{"operationName":"Home","extensions":{"persistedQuery":{"version":1,"sha256Hash":"abc"}}}`)
	ops = Parse("POST", mustURL(t, "https://a.com/graphql"), "application/json", body)
	if len(ops) != 1 || !ops[0].Persisted {
		t.Fatalf("POST persisted: %+v", ops)
	}
}

func TestParseGraphQLIgnoresNonGraphQL(t *testing.T) {
	cases := []struct {
		name, ct, body string
	}{
		{"empty body", "application/json", ``},
		{"json without query", "application/json", `{"hello":"world"}`},
		{"not json", "application/json", `plain text`},
		{"form body on a normal path", "application/x-www-form-urlencoded", `query=select`},
		{"query that is not an operation", "application/json", `{"query":"SELECT * FROM x"}`},
	}
	for _, tc := range cases {
		if got := Parse("POST", mustURL(t, "https://a.com/api"), tc.ct, []byte(tc.body)); got != nil {
			t.Errorf("%s: got %+v", tc.name, got)
		}
	}
}

func TestHasGQLErrors(t *testing.T) {
	cases := []struct {
		body string
		want bool
	}{
		{`{"data":{"a":1}}`, false},
		{`{"data":null,"errors":[{"message":"boom"}]}`, true},
		{`{"errors":[]}`, false},
		{`{"errors":null}`, false},
		{`[{"data":{}},{"errors":[{"message":"x"}]}]`, true},
		{`[{"data":{}},{"data":{}}]`, false},
		{``, false},
		{`not json`, false},
	}
	for _, tc := range cases {
		if got := HasErrors([]byte(tc.body)); got != tc.want {
			t.Errorf("HasErrors(%q) = %v, want %v", tc.body, got, tc.want)
		}
	}
}
