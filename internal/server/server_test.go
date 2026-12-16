package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/openchami/magellan/internal/server"
	// Register vendor plugins so the service's manager can dispatch (and to
	// exercise the same wiring the daemon uses in production).
	"github.com/go-chi/chi/v5"
	_ "github.com/openchami/magellan/pkg/bmc/vendors"
	"github.com/openchami/magellan/pkg/secrets"
	"github.com/openchami/magellan/pkg/service"
	"github.com/openchami/magellan/pkg/test"
	"github.com/stmcginnis/gofish/schemas"
)

func systemJSON(state schemas.PowerState) string {
	return fmt.Sprintf(`{
		"@odata.id": "/redfish/v1/Systems/Node0",
		"@odata.type": "#ComputerSystem.v1_5_0.ComputerSystem",
		"Id": "Node0", "Name": "Node0", "PowerState": "%s",
		"Actions": { "#ComputerSystem.Reset": {
			"ResetType@Redfish.AllowableValues": ["On","ForceOff","GracefulShutdown","ForceRestart"],
			"target": "/redfish/v1/Systems/Node0/Actions/ComputerSystem.Reset"
		}}
	}`, state)
}

// newMockRedfish stands up a stateful single-system Redfish service whose power
// state reacts to reset actions.
func newMockRedfish(t *testing.T, initial schemas.PowerState) *httptest.Server {
	t.Helper()
	var (
		mu    sync.Mutex
		state = initial
	)
	mux := chi.NewMux()
	mux.HandleFunc("/redfish/v1/", test.Make(test.RESPONSE_ServiceRoot))
	mux.HandleFunc("/redfish/v1", test.Make(test.RESPONSE_ServiceRoot))
	mux.HandleFunc("/redfish/v1/Systems", test.Make(test.RESPONSE_Systems))
	mux.HandleFunc("/redfish/v1/Chassis", test.Make(`{
		"@odata.id": "/redfish/v1/Chassis",
		"@odata.type": "#ChassisCollection.ChassisCollection",
		"Name": "Chassis Collection",
		"Members": [],
		"Members@odata.count": 0
	}`))
	mux.HandleFunc("/redfish/v1/Managers", test.Make(test.RESPONSE_Managers))
	mux.HandleFunc("/redfish/v1/Managers/bmc", test.Make(test.RESPONSE_Manager))
	mux.HandleFunc("/redfish/v1/Managers/bmc/EthernetInterfaces", test.Make(test.RESPONSE_EthernetInterfaceCollection))
	mux.HandleFunc("/redfish/v1/Managers/bmc/EthernetInterfaces/1", test.Make(test.RESPONSE_ManagerEthernetInterface))
	mux.HandleFunc("/redfish/v1/Systems/Node0", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		s := state
		mu.Unlock()
		_, _ = w.Write([]byte(systemJSON(s)))
	})
	mux.HandleFunc("/redfish/v1/Systems/Node0/Actions/ComputerSystem.Reset", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ ResetType string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		switch schemas.ResetType(b.ResetType) {
		case schemas.OnResetType, schemas.ForceOnResetType:
			state = schemas.OnPowerState
		case schemas.ForceOffResetType, schemas.GracefulShutdownResetType:
			state = schemas.OffPowerState
		}
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newTestHandler(t *testing.T, cfg server.Config) http.Handler {
	t.Helper()
	svc := service.New(secrets.NewStaticStore("test", "test"))
	svc.Insecure = true
	t.Cleanup(svc.Close)
	return server.New(svc, cfg).Handler()
}

// do issues an in-process request against the handler.
func do(t *testing.T, h http.Handler, method, target string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		req = httptest.NewRequest(method, target, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return m
}

func powerQuery(base, bmcURI, system string) string {
	q := url.Values{}
	q.Set("bmc", bmcURI)
	q.Set("system", system)
	return base + "?" + q.Encode()
}

func TestHealthz(t *testing.T) {
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodGet, "/healthz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", rec.Code)
	}
	if got := decodeBody(t, rec)["status"]; got != "ok" {
		t.Fatalf("/healthz status field = %v, want ok", got)
	}
}

func TestPowerStateEndpoint(t *testing.T) {
	mock := newMockRedfish(t, schemas.OnPowerState)
	h := newTestHandler(t, server.Config{})

	rec := do(t, h, http.MethodGet, powerQuery("/v1/power", mock.URL, "Node0"), nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["powerState"]; got != string(schemas.OnPowerState) {
		t.Fatalf("powerState = %v, want On", got)
	}
}

func TestReadyz(t *testing.T) {
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodGet, "/readyz", nil, nil)
	if rec.Code != http.StatusOK || decodeBody(t, rec)["status"] != "ready" {
		t.Fatalf("unexpected readiness response: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestInventorySuccess(t *testing.T) {
	mock := newMockRedfish(t, schemas.OnPowerState)
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodPost, "/v1/inventory", map[string]any{"bmc": mock.URL}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	// The response is a collect-format JSON array (as emitted by `magellan
	// collect`), so it can be piped straight into `magellan send`.
	var collection []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &collection); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	if len(collection) != 1 {
		t.Fatalf("collection = %v, want one entry", collection)
	}
	entry := collection[0]
	systems, ok := entry["Systems"].([]any)
	if !ok || len(systems) != 1 {
		t.Fatalf("Systems = %v, want one system", entry["Systems"])
	}
	system := systems[0].(map[string]any)
	if system["node_id"] != "Node0" || system["uri"] != mock.URL+"/redfish/v1/Systems/Node0" {
		t.Fatalf("unexpected system identity: %v", system)
	}
	managers, ok := entry["Managers"].([]any)
	if !ok || len(managers) != 1 {
		t.Fatalf("Managers = %v, want one manager", entry["Managers"])
	}
	manager := managers[0].(map[string]any)
	if manager["model"] != "Mock BMC" || manager["uri"] != mock.URL+"/redfish/v1/Managers/bmc" {
		t.Fatalf("unexpected manager identity: %v", manager)
	}
	interfaces, ok := manager["ethernet_interfaces"].([]any)
	if !ok || len(interfaces) != 1 || interfaces[0].(map[string]any)["ip"] != "192.0.2.10" {
		t.Fatalf("unexpected manager interfaces: %v", manager["ethernet_interfaces"])
	}
}

func TestPowerActionRawResetTypeNoWait(t *testing.T) {
	mock := newMockRedfish(t, schemas.OffPowerState)
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodPost, "/v1/power",
		map[string]any{"bmc": mock.URL, "system": "Node0", "resetType": "On"}, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["issued"] != true || body["resetType"] != "On" {
		t.Fatalf("unexpected reset response: %v", body)
	}
	rec = do(t, h, http.MethodGet, powerQuery("/v1/power", mock.URL, "Node0"), nil, nil)
	if rec.Code != http.StatusOK || decodeBody(t, rec)["powerState"] != "On" {
		t.Fatalf("reset did not turn system on: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPowerActionBothOperationAndResetType(t *testing.T) {
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodPost, "/v1/power",
		map[string]any{"bmc": "https://x", "system": "Node0", "operation": "on", "resetType": "On"}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

func TestPowerStateMissingParams(t *testing.T) {
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodGet, "/v1/power?bmc=https://x", nil, nil) // no system
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestResetTypesEndpoint(t *testing.T) {
	mock := newMockRedfish(t, schemas.OnPowerState)
	h := newTestHandler(t, server.Config{})

	rec := do(t, h, http.MethodGet, powerQuery("/v1/power/reset-types", mock.URL, "Node0"), nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	types, ok := decodeBody(t, rec)["resetTypes"].([]any)
	if !ok || len(types) == 0 {
		t.Fatalf("resetTypes = %v, want a non-empty list", decodeBody(t, rec)["resetTypes"])
	}
}

func TestPowerActionOperationNoWait(t *testing.T) {
	mock := newMockRedfish(t, schemas.OffPowerState)
	h := newTestHandler(t, server.Config{})

	rec := do(t, h, http.MethodPost, "/v1/power",
		map[string]any{"bmc": mock.URL, "system": "Node0", "operation": "on"}, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["issued"]; got != true {
		t.Fatalf("issued = %v, want true", got)
	}
}

func TestPowerActionOperationWaitConfirmed(t *testing.T) {
	// Node starts Off; "on" with wait should drive it On and confirm.
	mock := newMockRedfish(t, schemas.OffPowerState)
	h := newTestHandler(t, server.Config{})

	rec := do(t, h, http.MethodPost, "/v1/power",
		map[string]any{"bmc": mock.URL, "system": "Node0", "operation": "on", "wait": true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (confirmed); body=%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["status"] != "confirmed" {
		t.Fatalf("status = %v, want confirmed", body["status"])
	}
	if body["finalState"] != string(schemas.OnPowerState) {
		t.Fatalf("finalState = %v, want On", body["finalState"])
	}
}

func TestPowerActionUnknownOperation(t *testing.T) {
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodPost, "/v1/power",
		map[string]any{"bmc": "https://x", "system": "Node0", "operation": "teleport"}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

func TestPowerActionWaitWithRawResetRejected(t *testing.T) {
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodPost, "/v1/power",
		map[string]any{"bmc": "https://x", "system": "Node0", "resetType": "On", "wait": true}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestPowerActionRequiresExactlyOneAction(t *testing.T) {
	h := newTestHandler(t, server.Config{})
	// Neither operation nor resetType.
	rec := do(t, h, http.MethodPost, "/v1/power",
		map[string]any{"bmc": "https://x", "system": "Node0"}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestInventoryMissingBMC(t *testing.T) {
	h := newTestHandler(t, server.Config{})
	rec := do(t, h, http.MethodPost, "/v1/inventory", map[string]any{}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestBearerAuth(t *testing.T) {
	const token = "s3cret-token"
	h := newTestHandler(t, server.Config{AuthToken: token})

	// Health is unauthenticated.
	if rec := do(t, h, http.MethodGet, "/healthz", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("/healthz with auth on = %d, want 200", rec.Code)
	}
	// /v1 without a token is rejected.
	if rec := do(t, h, http.MethodGet, "/v1/power?bmc=https://x&system=Node0", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no-token /v1 = %d, want 401", rec.Code)
	}
	// Wrong token is rejected.
	if rec := do(t, h, http.MethodGet, "/v1/power?bmc=https://x&system=Node0", nil,
		map[string]string{"Authorization": "Bearer wrong"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong-token /v1 = %d, want 401", rec.Code)
	}
	// Correct token passes auth (then fails downstream on the bogus BMC, which is
	// a 502 — proving it got past the auth gate).
	if rec := do(t, h, http.MethodGet, "/v1/power?bmc=https://x&system=Node0", nil,
		map[string]string{"Authorization": "Bearer " + token}); rec.Code == http.StatusUnauthorized {
		t.Fatalf("correct-token /v1 = 401, want it to pass the auth gate")
	}
}

type rotationStore struct {
	mu     sync.Mutex
	values map[string]string
}

func (s *rotationStore) GetSecretByID(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.values[id]
	if !ok {
		return "", errors.New("secret missing")
	}
	return value, nil
}

func (s *rotationStore) StoreSecretByID(id, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[id] = value
	return nil
}

func (s *rotationStore) ListSecrets() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := make(map[string]string, len(s.values))
	for key, value := range s.values {
		values[key] = value
	}
	return values, nil
}

func (s *rotationStore) RemoveSecretByID(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, id)
	return nil
}

func (s *rotationStore) get(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[id]
}

func rotationRedfish(t *testing.T, initialPassword string) (*httptest.Server, func() string) {
	t.Helper()
	var mu sync.Mutex
	password := initialPassword
	mux := chi.NewMux()
	mux.HandleFunc("/redfish/v1/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"@odata.id":"/redfish/v1/","AccountService":{"@odata.id":"/redfish/v1/AccountService"}}`)
	})
	mux.HandleFunc("/redfish/v1/AccountService", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		valid := hasBasicAuth(r, "test_user", password)
		mu.Unlock()
		if !valid {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, `{"@odata.id":"/redfish/v1/AccountService","Accounts":{"@odata.id":"/redfish/v1/AccountService/Accounts"}}`)
	})
	mux.HandleFunc("/redfish/v1/AccountService/Accounts", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		valid := hasBasicAuth(r, "test_user", password)
		mu.Unlock()
		if !valid {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, `{"@odata.id":"/redfish/v1/AccountService/Accounts","Members":[{"@odata.id":"/redfish/v1/AccountService/Accounts/2"}]}`)
	})
	mux.HandleFunc("/redfish/v1/AccountService/Accounts/2", func(w http.ResponseWriter, r *http.Request) {
		username, suppliedPassword, ok := r.BasicAuth()
		mu.Lock()
		valid := ok && username == "test_user" && suppliedPassword == password
		if valid && r.Method == http.MethodPatch {
			var payload map[string]string
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				mu.Unlock()
				http.Error(w, "bad patch", http.StatusBadRequest)
				return
			}
			password = payload["Password"]
		}
		currentPassword := password
		mu.Unlock()
		if !valid {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"@odata.id": r.URL.Path, "Id": "2", "UserName": "test_user", "PasswordNotReturned": currentPassword == ""})
	})
	tlsServer := httptest.NewTLSServer(mux)
	t.Cleanup(tlsServer.Close)
	return tlsServer, func() string {
		mu.Lock()
		defer mu.Unlock()
		return password
	}
}

func hasBasicAuth(r *http.Request, username, password string) bool {
	gotUsername, gotPassword, ok := r.BasicAuth()
	return ok && gotUsername == username && gotPassword == password
}

func TestAccountRotationEndpointRequiresConfiguredTLSAndBearer(t *testing.T) {
	store := &rotationStore{values: map[string]string{}}
	svc := service.New(store)
	t.Cleanup(svc.Close)
	h := server.New(svc, server.Config{AuthToken: "token"}).Handler()
	rec := do(t, h, http.MethodPost, "/v1/accounts/rotate", map[string]string{
		"bmc": "https://bmc", "accountId": "2", "replacementSecretId": "replacement",
	}, map[string]string{"Authorization": "Bearer token"})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("rotation without configured TLS = %d, want 503", rec.Code)
	}

	h = server.New(svc, server.Config{TLSCert: "cert", TLSKey: "key", AuthToken: "token"}).Handler()
	rec = do(t, h, http.MethodPost, "/v1/accounts/rotate", map[string]string{
		"bmc": "https://bmc", "accountId": "2", "replacementSecretId": "replacement",
	}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("rotation without bearer token = %d, want 401", rec.Code)
	}
	rec = do(t, h, http.MethodPost, "/v1/accounts/rotate", map[string]string{
		"bmc": "https://bmc", "accountId": "2", "replacementSecretId": "replacement",
	}, map[string]string{"Authorization": "Bearer token"})
	if rec.Code != http.StatusUpgradeRequired {
		t.Fatalf("rotation over plaintext = %d, want 426", rec.Code)
	}
}

func TestAccountRotationEndpointUsesSecretIDOverHTTPS(t *testing.T) {
	bmcServer, currentPassword := rotationRedfish(t, "current-password")
	store := &rotationStore{values: map[string]string{
		bmcServer.URL: `{"username":"test_user","password":"current-password"}`,
		"replacement": `{"username":"test_user","password":"replacement-password"}`,
	}}
	svc := service.New(store)
	svc.Insecure = true
	t.Cleanup(svc.Close)
	const token = "rotation-test-token"
	h := server.New(svc, server.Config{TLSCert: "configured-cert", TLSKey: "configured-key", AuthToken: token}).Handler()
	daemon := httptest.NewTLSServer(h)
	t.Cleanup(daemon.Close)
	body := `{"bmc":` + mustJSON(t, bmcServer.URL) + `,"accountId":"2","replacementSecretId":"replacement"}`
	req, err := http.NewRequest(http.MethodPost, daemon.URL+"/v1/accounts/rotate", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	response, err := daemon.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := response.Body.Close(); err != nil {
			t.Errorf("close response body: %v", err)
		}
	}()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("rotation status = %d, want 200", response.StatusCode)
	}
	var result map[string]any
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result["rotated"] != true {
		t.Fatalf("rotation response = %v", result)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "replacement-password") {
		t.Fatal("rotation response exposed a password")
	}
	if currentPassword() != "replacement-password" {
		t.Fatalf("BMC password was not rotated")
	}
	if !strings.Contains(store.get(bmcServer.URL), "replacement-password") {
		t.Fatalf("credential store was not updated")
	}
}

func TestAccountRotationEndpointRejectsPlaintextPassword(t *testing.T) {
	store := &rotationStore{values: map[string]string{}}
	svc := service.New(store)
	t.Cleanup(svc.Close)
	h := server.New(svc, server.Config{TLSCert: "configured-cert", TLSKey: "configured-key", AuthToken: "rotation-test-token"}).Handler()
	daemon := httptest.NewTLSServer(h)
	t.Cleanup(daemon.Close)
	body := `{"bmc":"https://172.24.0.3","accountId":"2","replacementSecretId":"replacement","newPassword":"do-not-accept"}`
	req, err := http.NewRequest(http.MethodPost, daemon.URL+"/v1/accounts/rotate", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer rotation-test-token")
	req.Header.Set("Content-Type", "application/json")
	response, err := daemon.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := response.Body.Close(); err != nil {
			t.Errorf("close response body: %v", err)
		}
	}()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("plaintext password body status = %d, want 400", response.StatusCode)
	}
}

func TestAccountRotationRecoveryEndpointUsesTLSAndBearer(t *testing.T) {
	bmcServer, currentPassword := rotationRedfish(t, "replacement-password")
	store := &rotationStore{values: map[string]string{
		bmcServer.URL: `{"username":"test_user","password":"current-password","pending_rotation":{"account_id":"2","new_password":"replacement-password"}}`,
	}}
	svc := service.New(store)
	svc.Insecure = true
	t.Cleanup(svc.Close)
	const token = "recovery-test-token"
	h := server.New(svc, server.Config{TLSCert: "configured-cert", TLSKey: "configured-key", AuthToken: token}).Handler()
	daemon := httptest.NewTLSServer(h)
	t.Cleanup(daemon.Close)
	requestBody := `{"bmc":` + mustJSON(t, bmcServer.URL) + `}`
	req, err := http.NewRequest(http.MethodPost, daemon.URL+"/v1/accounts/recover-rotation", strings.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	response, err := daemon.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := response.Body.Close(); err != nil {
			t.Errorf("close response body: %v", err)
		}
	}()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("recovery status = %d, want 200", response.StatusCode)
	}
	if currentPassword() != "replacement-password" {
		t.Fatal("BMC did not retain the pending password")
	}
	if !strings.Contains(store.get(bmcServer.URL), `"password":"replacement-password"`) || strings.Contains(store.get(bmcServer.URL), "pending_rotation") {
		t.Fatalf("recovery did not finalize credential store: %s", store.get(bmcServer.URL))
	}
}

func mustJSON(t *testing.T, value string) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
