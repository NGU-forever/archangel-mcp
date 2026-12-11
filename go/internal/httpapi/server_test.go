package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func newFixtureDB(t *testing.T) string {
	t.Helper()
	conn := testfixture.New(t)
	addPolaris(t, conn)
	var path string
	if err := conn.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatalf("fixture path: %v", err)
	}
	return path
}

func addPolaris(t *testing.T, conn *sql.DB) {
	t.Helper()
	id, err := ingest.UpsertEntity(conn, "ship", "RSI Polaris", "scw-live", "polaris", "scw-ship-u-polaris")
	if err != nil {
		t.Fatalf("polaris entity: %v", err)
	}
	facts := []struct {
		key  string
		text string
		num  *float64
		unit string
	}{
		{"cargo_scu", "", floatPtr(576), "SCU"},
		{"manufacturer", "Roberts Space Industries", nil, ""},
		{"manufacturer_code", "RSI", nil, ""},
		{"size", "Capital", nil, ""},
	}
	for _, fact := range facts {
		if err := ingest.UpsertFact(conn, id, fact.key, "scw_api", "scw-live", nil, fact.text, fact.num, fact.unit); err != nil {
			t.Fatalf("polaris fact %s: %v", fact.key, err)
		}
	}
	if err := ingest.UpsertAlias(conn, id, "Polaris", "en", "scw_api"); err != nil {
		t.Fatalf("polaris alias: %v", err)
	}
}

func floatPtr(v float64) *float64 { return &v }

func mustServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func postAsk(t *testing.T, url string, payload map[string]any, token string) (*http.Response, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, url+"/v1/ask", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /v1/ask: %v", err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode ask response: %v", err)
	}
	return resp, body
}

func TestServeRejectsNonLoopbackWithoutToken(t *testing.T) {
	dbPath := newFixtureDB(t)
	for _, addr := range []string{"0.0.0.0:8787", "192.168.1.20:8787", ":8787", "[::]:8787"} {
		if srv, err := New(Config{Addr: addr, DBPath: dbPath}); err == nil {
			_ = srv.Close()
			t.Fatalf("New(%q) must refuse without token", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:8787", "localhost:8787", "[::1]:8787"} {
		srv := mustServer(t, Config{Addr: addr, DBPath: dbPath})
		if srv == nil {
			t.Fatalf("loopback %q rejected", addr)
		}
	}
	srv := mustServer(t, Config{Addr: "0.0.0.0:8787", Token: "secret", DBPath: dbPath})
	if srv == nil {
		t.Fatal("non-loopback with token rejected")
	}
}

func TestBearerAuth(t *testing.T) {
	dbPath := newFixtureDB(t)
	srv := mustServer(t, Config{Addr: "127.0.0.1:8787", Token: "kook-secret", DBPath: dbPath})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token status=%d want 401", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/health", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d want 401", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/v1/health", nil)
	req.Header.Set("Authorization", "Bearer kook-secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid token status=%d want 200", resp.StatusCode)
	}
}

func TestAskBodyTooLarge(t *testing.T) {
	dbPath := newFixtureDB(t)
	srv := mustServer(t, Config{Addr: "127.0.0.1:8787", DBPath: dbPath})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	big := strings.Repeat("x", maxRequestBodyBytes+1024)
	payload := fmt.Sprintf(`{"question":%q}`, big)
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/ask", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(len(payload))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("large content-length status=%d want 413", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/ask", strings.NewReader(payload))
	req.ContentLength = -1 // chunked: exercise MaxBytesReader, not the header check
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("chunked large body status=%d want 413", resp.StatusCode)
	}
}

func TestAskMarkdownAndJSONFormats(t *testing.T) {
	dbPath := newFixtureDB(t)
	srv := mustServer(t, Config{Addr: "127.0.0.1:8787", DBPath: dbPath})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, body := postAsk(t, ts.URL, map[string]any{
		"question": "Carrack 货舱多大", "format": "markdown", "session_id": "s1",
	}, "")
	if resp.StatusCode != http.StatusOK || body["ok"] != true {
		t.Fatalf("markdown status=%d body=%v", resp.StatusCode, body)
	}
	if body["markdown"] == "" || body["game_version"] == "" {
		t.Fatalf("missing markdown/game_version: %v", body)
	}
	if _, ok := body["result"]; ok {
		t.Fatal("markdown format must not include full result")
	}
	resp, body = postAsk(t, ts.URL, map[string]any{
		"question": "Carrack 货舱多大", "format": "json", "intent": "lookup",
		"entities": []string{"Carrack"}, "session_id": "s2",
	}, "")
	if resp.StatusCode != http.StatusOK || body["result"] == nil {
		t.Fatalf("json status=%d body keys=%v", resp.StatusCode, body)
	}
}

func TestSessionIsolationUnderConcurrency(t *testing.T) {
	dbPath := newFixtureDB(t)
	srv := mustServer(t, Config{Addr: "127.0.0.1:8787", DBPath: dbPath})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	run := func(session, entity, other string) error {
		questions := []string{entity + " 货舱多大", "它在哪买", entity + " 属于哪个厂家", "它多少钱"}
		for i, question := range questions {
			payload := map[string]any{"question": question, "session_id": session}
			if i == 0 {
				payload["entities"] = []string{entity}
				payload["intent"] = "lookup"
			}
			_, body := postAsk(t, ts.URL, payload, "")
			text := strings.ToLower(fmt.Sprint(body["markdown"]) + " " + fmt.Sprint(body["primary"]))
			if body["status"] == "failed" {
				return fmt.Errorf("session %s question %q failed: %v", session, question, body)
			}
			if !strings.Contains(text, strings.ToLower(entity)) {
				return fmt.Errorf("session %s question %q lost focus: %q", session, question, text)
			}
			if strings.Contains(text, strings.ToLower(other)) {
				return fmt.Errorf("session %s question %q leaked %s: %q", session, question, other, text)
			}
		}
		return nil
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs <- run("kook_chan_1_user_a", "Carrack", "Polaris") }()
	go func() { defer wg.Done(); errs <- run("kook_chan_1_user_b", "Polaris", "Carrack") }()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := srv.sessions.Len(); got != 2 {
		t.Fatalf("sessions=%d want 2", got)
	}
}

func TestHealthMetaAndReadOnlyRoutes(t *testing.T) {
	dbPath := newFixtureDB(t)
	srv := mustServer(t, Config{Addr: "127.0.0.1:8787", DBPath: dbPath, Version: "test"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("health status=%d body=%s", resp.StatusCode, raw)
	}
	resp, err = http.Get(ts.URL + "/v1/meta")
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || meta["entities"].(float64) == 0 {
		t.Fatalf("meta status=%d body=%v", resp.StatusCode, meta)
	}
	if meta["version"] != "test" || meta["entities_by_kind"] == nil {
		t.Fatalf("meta payload=%v", meta)
	}
	for _, method := range []string{http.MethodDelete, http.MethodPut, http.MethodGet} {
		req, _ := http.NewRequest(method, ts.URL+"/v1/ask", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s /v1/ask status=%d want 405", method, resp.StatusCode)
		}
	}
}

func TestSessionFocusMapLRUAndTTL(t *testing.T) {
	now := time.Now()
	m := NewSessionFocusMap(2, time.Minute)
	m.now = func() time.Time { return now }
	for _, id := range []string{"a", "b"} {
		m.Put(id, SessionFocus{Entities: []string{id}})
	}
	m.Get("a")
	m.Put("c", SessionFocus{Entities: []string{"c"}})
	if _, ok := m.Get("b"); ok {
		t.Fatal("LRU should evict b")
	}
	if _, ok := m.Get("a"); !ok {
		t.Fatal("a should survive")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := m.Get("a"); ok {
		t.Fatal("TTL should expire a")
	}
	if m.Len() != 0 {
		t.Fatalf("len=%d want 0", m.Len())
	}
}

func TestValidateAddrRejectsMissingPort(t *testing.T) {
	if err := validateAddr("127.0.0.1", "token"); err == nil {
		t.Fatal("missing port must fail")
	}
	if err := validateAddr("localhost:8787", ""); err != nil {
		t.Fatalf("loopback without token: %v", err)
	}
}

func TestBridgeStructuredIntentAndConstraints(t *testing.T) {
	focus := &SessionFocus{Entities: []string{"Polaris"}}
	in := buildAskInput(AskRequest{
		Question: "它货舱多大", Intent: "lookup", Format: "markdown",
	}, focus)
	if len(in.Entities) != 1 || in.Entities[0] != "Polaris" || in.Intent != "lookup" || in.Format != "markdown" {
		t.Fatalf("unexpected focus dual-track input=%+v", in)
	}
	in = buildAskInput(AskRequest{
		Question: "跑商", Intent: "trade_plan",
		Constraints: map[string]any{"max_budget": float64(2000000)},
	}, nil)
	if in.Intent != "trade_plan" || in.Constraints["max_budget"] != float64(2000000) {
		t.Fatalf("input=%+v", in)
	}
	if err := (&AskRequest{Question: "x", Intent: "bogus"}).normalize(); err == nil {
		t.Fatal("bogus intent must fail")
	}
}

func TestAskCompareOverHTTP(t *testing.T) {
	dbPath := newFixtureDB(t)
	srv := mustServer(t, Config{Addr: "127.0.0.1:8787", DBPath: dbPath})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, body := postAsk(t, ts.URL, map[string]any{
		"question": "这两艘船对比一下",
		"entities": []string{"Anvil Carrack", "RSI Polaris"},
		"intent":   "compare",
		"format":   "markdown",
	}, "")
	if resp.StatusCode != http.StatusOK || body["ok"] != true {
		t.Fatalf("compare status=%d body=%v", resp.StatusCode, body)
	}
	md, _ := body["markdown"].(string)
	if !strings.Contains(md, "Carrack") || !strings.Contains(md, "Polaris") {
		t.Fatalf("expected both compared ships in markdown, got:\n%s", md)
	}
}
