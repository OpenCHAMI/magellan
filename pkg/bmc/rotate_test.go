package bmc

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openchami/magellan/pkg/secrets"
	"github.com/stretchr/testify/require"
)

type rotateTestStore struct {
	mu               sync.Mutex
	values           map[string]string
	writeErr         error
	writeBeforeError bool
	writeCount       int
	failWriteAt      int
}

func (s *rotateTestStore) GetSecretByID(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.values[id]
	if !ok {
		return "", fmt.Errorf("secret %q not found", id)
	}
	return value, nil
}

func (s *rotateTestStore) StoreSecretByID(id, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeCount++
	failWrite := s.writeErr != nil && (s.failWriteAt == 0 || s.writeCount == s.failWriteAt)
	if failWrite && !s.writeBeforeError {
		return s.writeErr
	}
	s.values[id] = value
	if failWrite {
		return s.writeErr
	}
	return nil
}

func (s *rotateTestStore) ListSecrets() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := make(map[string]string, len(s.values))
	for key, value := range s.values {
		values[key] = value
	}
	return values, nil
}

func (s *rotateTestStore) RemoveSecretByID(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, id)
	return nil
}

func (s *rotateTestStore) value(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[id]
}

type rotateRedfishFixture struct {
	mu                              sync.Mutex
	username                        string
	password                        string
	accountUsername                 string
	patchStatus                     int
	applyBeforeError                bool
	timeoutPatch                    bool
	rejectReplacement               bool
	accountServiceFailurePassword   string
	accountServiceStatus            int
	accountReadUnauthorizedPassword string
	passwordChanged                 bool
	patchCount                      int
	patchApplyThenFail              bool
}

func (f *rotateRedfishFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	username, password, ok := r.BasicAuth()
	f.mu.Lock()
	requiresAuth := r.URL.Path != "/redfish/v1/"
	validCredential := !requiresAuth || (ok && username == f.username && password == f.password)
	if requiresAuth && f.rejectReplacement && f.passwordChanged && password == f.password {
		validCredential = false
	}
	accountServiceStatus := f.accountServiceStatus
	accountServiceFailurePassword := f.accountServiceFailurePassword
	accountReadUnauthorizedPassword := f.accountReadUnauthorizedPassword
	f.mu.Unlock()
	if r.URL.Path == "/redfish/v1/AccountService" && password == accountServiceFailurePassword && accountServiceStatus != 0 {
		http.Error(w, "injected AccountService failure", accountServiceStatus)
		return
	}
	if !validCredential {
		w.Header().Set("WWW-Authenticate", `Basic realm="Redfish"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/redfish/v1/AccountService/Accounts/2" && r.Method == http.MethodGet && password == accountReadUnauthorizedPassword {
		http.Error(w, "injected account-read authorization failure", http.StatusUnauthorized)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/redfish/v1/":
		_, _ = fmt.Fprint(w, `{"@odata.id":"/redfish/v1/","AccountService":{"@odata.id":"/redfish/v1/AccountService"}}`)
	case r.Method == http.MethodGet && r.URL.Path == "/redfish/v1/AccountService":
		_, _ = fmt.Fprint(w, `{"@odata.id":"/redfish/v1/AccountService","Accounts":{"@odata.id":"/redfish/v1/AccountService/Accounts"}}`)
	case r.Method == http.MethodGet && r.URL.Path == "/redfish/v1/AccountService/Accounts":
		_, _ = fmt.Fprint(w, `{"@odata.id":"/redfish/v1/AccountService/Accounts","Members":[{"@odata.id":"/redfish/v1/AccountService/Accounts/2"}]}`)
	case r.URL.Path == "/redfish/v1/AccountService/Accounts/2" && r.Method == http.MethodGet:
		f.mu.Lock()
		accountUsername := f.accountUsername
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"@odata.id": "/redfish/v1/AccountService/Accounts/2",
			"Id":        "2",
			"UserName":  accountUsername,
			"Enabled":   true,
		})
	case r.URL.Path == "/redfish/v1/AccountService/Accounts/2" && r.Method == http.MethodPatch:
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.patchCount++
		if f.patchStatus == 0 || f.applyBeforeError || f.patchApplyThenFail {
			f.password = payload["Password"]
			f.passwordChanged = true
		}
		patchStatus, timeoutPatch := f.patchStatus, f.timeoutPatch
		f.mu.Unlock()
		if timeoutPatch {
			<-r.Context().Done()
			return
		}
		if patchStatus != 0 {
			http.Error(w, "injected PATCH failure", patchStatus)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func newRotateRedfishFixture(t *testing.T) (*httptest.Server, *rotateRedfishFixture) {
	t.Helper()
	fixture := &rotateRedfishFixture{
		username:        "test_user",
		password:        "old-password",
		accountUsername: "test_user",
	}
	server := httptest.NewServer(fixture)
	t.Cleanup(server.Close)
	return server, fixture
}

func newRotateTestStore() *rotateTestStore {
	return &rotateTestStore{values: map[string]string{
		"":                 `{"username":"test_user","password":"old-password"}`,
		"http://127.0.0.1": `{"username":"test_user","password":"old-password"}`,
	}}
}

func TestRotateStoredAccountUpdatesBMCAndStore(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	store := newRotateTestStore()
	endpoint := server.URL
	store.values[endpoint] = store.values["http://127.0.0.1"]

	err := RotateStoredAccount(endpoint, "2", "new-password", store, false, "", time.Second)
	require.NoError(t, err)
	require.Equal(t, "new-password", fixture.password)
	require.JSONEq(t, `{"username":"test_user","password":"new-password"}`, store.value(endpoint))
	require.Equal(t, 1, fixture.patchCount)
}

func TestRotateStoredAccountRejectsUsernameMismatchBeforePatch(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.accountUsername = "somebody-else"
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "target account must match")
	require.Zero(t, fixture.patchCount)
	require.JSONEq(t, `{"username":"test_user","password":"old-password"}`, store.value(server.URL))
}

func TestRotateStoredAccountReportsPATCHFailureWithoutChangingStore(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.patchStatus = http.StatusInternalServerError
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "BMC may still have applied the change")
	require.ErrorContains(t, err, "Do not retry blindly")
	require.Equal(t, "old-password", fixture.password)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, store.value(server.URL))
}

func TestRotateStoredAccountDoesNotPatchWhenIntentWriteFails(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`
	store.writeErr = errors.New("injected intent write failure")

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "could not persist rotation intent")
	require.Equal(t, "old-password", fixture.password)
	require.Zero(t, fixture.patchCount)
	require.JSONEq(t, `{"username":"test_user","password":"old-password"}`, store.value(server.URL))
}

func TestRotateStoredAccountReportsPATCHFailureAfterBMCChange(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.patchStatus = http.StatusInternalServerError
	fixture.applyBeforeError = true
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "BMC may still have applied the change")
	require.ErrorContains(t, err, "Do not retry blindly")
	require.ErrorContains(t, err, "independent administrator access")
	require.Equal(t, "new-password", fixture.password)
	require.Equal(t, 1, fixture.patchCount)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, store.value(server.URL))
}

func TestRotateStoredAccountReportsVerificationFailureAndLeavesStoreUnchanged(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.rejectReplacement = true
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "new credential verification failed")
	require.ErrorContains(t, err, "Do not retry blindly")
	require.ErrorContains(t, err, "independent administrator access")
	require.Equal(t, "new-password", fixture.password)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, store.value(server.URL))
}

func TestRotateStoredAccountReportsStoreFailureAfterBMCChange(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`
	store.writeErr = errors.New("injected store failure")
	store.failWriteAt = 2

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "credential-store finalization failed")
	require.Equal(t, "new-password", fixture.password)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, store.value(server.URL))
	store.writeErr = nil
	require.NoError(t, RecoverStoredAccountRotation(server.URL, store, false, "", time.Second))
	require.JSONEq(t, `{"username":"test_user","password":"new-password"}`, store.value(server.URL))
}

func TestRecoverStoredAccountRotationCommitsWhenNewPasswordIsActive(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.password = "new-password"
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`

	require.NoError(t, RecoverStoredAccountRotation(server.URL, store, false, "", time.Second))
	require.JSONEq(t, `{"username":"test_user","password":"new-password"}`, store.value(server.URL))
	require.Zero(t, fixture.patchCount)
}

func TestRotateStoredAccountRefusesToReplacePendingRotation(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"pending-password"}}`

	err := RotateStoredAccount(server.URL, "2", "another-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "a rotation is already pending")
	require.Zero(t, fixture.patchCount)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"pending-password"}}`, store.value(server.URL))
}

func TestRecoverStoredAccountRotationRetriesWhenOldPasswordIsActive(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`

	require.NoError(t, RecoverStoredAccountRotation(server.URL, store, false, "", time.Second))
	require.Equal(t, "new-password", fixture.password)
	require.JSONEq(t, `{"username":"test_user","password":"new-password"}`, store.value(server.URL))
	require.Equal(t, 1, fixture.patchCount)
}

func TestRecoverStoredAccountRotationHandlesAppliedPatchTimeout(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.patchStatus = http.StatusInternalServerError
	fixture.patchApplyThenFail = true
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "BMC may still have applied the change")
	require.Equal(t, "new-password", fixture.password)
	require.NoError(t, RecoverStoredAccountRotation(server.URL, store, false, "", time.Second))
	require.JSONEq(t, `{"username":"test_user","password":"new-password"}`, store.value(server.URL))
	require.Equal(t, 1, fixture.patchCount)
}

func TestRecoverStoredAccountRotationRetainsPendingWhenNeitherPasswordWorks(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.password = "admin-reset-password"
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`

	err := RecoverStoredAccountRotation(server.URL, store, false, "", time.Second)
	require.ErrorContains(t, err, "neither previous nor pending password authenticates")
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, store.value(server.URL))
	require.Zero(t, fixture.patchCount)
}

func TestRecoverStoredAccountRotationDoesNotPatchAfterInconclusiveServiceRootFailure(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.accountServiceFailurePassword = "new-password"
	fixture.accountServiceStatus = http.StatusServiceUnavailable
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`

	err := RecoverStoredAccountRotation(server.URL, store, false, "", time.Second)
	require.ErrorContains(t, err, "could not determine whether pending BMC password works")
	require.Zero(t, fixture.patchCount)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, store.value(server.URL))
}

func TestRecoverStoredAccountRotationDoesNotPatchAfterLaterAccountReadUnauthorized(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.password = "new-password"
	fixture.accountReadUnauthorizedPassword = "new-password"
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`

	err := RecoverStoredAccountRotation(server.URL, store, false, "", time.Second)
	require.ErrorContains(t, err, "could not determine whether pending BMC password works")
	require.Zero(t, fixture.patchCount)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, store.value(server.URL))
}

func TestGetBMCCredentialsUsesActivePasswordForLegacyAndPendingRecords(t *testing.T) {
	store := newRotateTestStore()
	store.values["https://legacy.example"] = `{"username":"test_user","password":"legacy-password"}`
	store.values["https://pending.example"] = `{"username":"test_user","password":"active-password","pending_rotation":{"account_id":"2","new_password":"proposed-password"}}`

	for endpoint, wantPassword := range map[string]string{
		"https://legacy.example":  "legacy-password",
		"https://pending.example": "active-password",
	} {
		credentials, err := GetBMCCredentials(store, endpoint)
		require.NoError(t, err)
		require.Equal(t, wantPassword, credentials.Password)
	}
}

func TestRotateStoredAccountReportsAmbiguousStoreWrite(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`
	store.writeErr = errors.New("response lost")
	store.writeBeforeError = true
	store.failWriteAt = 2

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "stored state is uncertain")
	require.ErrorContains(t, err, "Check the stored credential before attempting another rotation")
	require.ErrorContains(t, err, "independent administrator access")
	require.Equal(t, "new-password", fixture.password)
	require.JSONEq(t, `{"username":"test_user","password":"new-password"}`, store.value(server.URL))
}

func TestRotateStoredAccountReportsOpenBaoWriteFailureAfterBMCChange(t *testing.T) {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "BAO_") || strings.HasPrefix(name, "VAULT_") {
			t.Setenv(name, "")
		}
	}

	bmcServer, fixture := newRotateRedfishFixture(t)
	credential := `{"username":"test_user","password":"old-password"}`
	path := "/v1/magellan/data/" + base64.RawURLEncoding.EncodeToString([]byte(bmcServer.URL))
	var mu sync.Mutex
	var requests []string
	var writtenCredential string
	var writeCount int
	baoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.URL.Path != path || r.Header.Get("X-Vault-Token") != "test-token" {
			http.Error(w, `{"errors":["unexpected request"]}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": map[string]string{"value": credential}, "metadata": map[string]any{"version": 1}}})
		case http.MethodPost, http.MethodPut:
			var body struct {
				Data map[string]string `json:"data"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, `{"errors":["invalid request"]}`, http.StatusBadRequest)
				return
			}
			writtenCredential = body.Data["value"]
			writeCount++
			if writeCount == 1 {
				credential = writtenCredential
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"version": 2}})
				return
			}
			http.Error(w, `{"errors":["permission denied"]}`, http.StatusForbidden)
		default:
			http.Error(w, `{"errors":["method not allowed"]}`, http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(baoServer.Close)
	t.Setenv("BAO_ADDR", baoServer.URL)
	t.Setenv("BAO_TOKEN", "test-token")
	t.Setenv("BAO_MAX_RETRIES", "0")
	store, err := secrets.NewBaoSecretStore(secrets.StoreConfig{Backend: secrets.BackendBao})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	err = RotateStoredAccount(bmcServer.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "credential-store finalization failed")
	require.ErrorContains(t, err, "stored state is uncertain")
	require.ErrorContains(t, err, "Check the stored credential before attempting another rotation")
	require.ErrorContains(t, err, "independent administrator access")
	require.ErrorContains(t, err, "permission denied")
	require.Equal(t, "new-password", fixture.password)
	require.Equal(t, 1, fixture.patchCount)
	storedCredential, err := store.GetSecretByID(bmcServer.URL)
	require.NoError(t, err)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, storedCredential)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"GET " + path, "PUT " + path, "PUT " + path, "GET " + path}, requests)
	require.JSONEq(t, `{"username":"test_user","password":"new-password"}`, writtenCredential)
}

func TestRotateStoredAccountRequiresExactPersistentCredential(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	store := newRotateTestStore()
	delete(store.values, server.URL)
	store.values[secrets.DEFAULT_KEY] = `{"username":"test_user","password":"old-password"}`

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "no default fallback")
	require.Zero(t, fixture.patchCount)

	err = RotateStoredAccount(server.URL, "2", "new-password", secrets.NewStaticStore("test_user", "old-password"), false, "", time.Second)
	require.ErrorContains(t, err, "persistent credential store")
}

func TestRotateStoredAccountRejectsDefaultPortCredentialAlias(t *testing.T) {
	store := newRotateTestStore()
	delete(store.values, "http://127.0.0.1")
	store.values["http://127.0.0.1:80"] = `{"username":"test_user","password":"old-password"}`

	err := RotateStoredAccount("http://127.0.0.1", "2", "new-password", store, false, "", time.Second)
	require.ErrorContains(t, err, "read exact BMC credential entry")
	require.JSONEq(t, `{"username":"test_user","password":"old-password"}`, store.value("http://127.0.0.1:80"))
	require.Empty(t, store.value("http://127.0.0.1"))
}

func TestRotateStoredAccountReportsTimeoutAfterBMCChange(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	fixture.timeoutPatch = true
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`

	err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", 200*time.Millisecond)
	require.ErrorContains(t, err, "BMC may still have applied the change")
	require.ErrorContains(t, err, "independent administrator access")
	require.ErrorContains(t, err, "Client.Timeout")
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	require.Equal(t, "new-password", fixture.password)
	require.Equal(t, 1, fixture.patchCount)
	require.JSONEq(t, `{"username":"test_user","password":"old-password","pending_rotation":{"account_id":"2","new_password":"new-password"}}`, store.value(server.URL))
}

func TestRotateStoredAccountRequiresPositiveTimeout(t *testing.T) {
	server, fixture := newRotateRedfishFixture(t)
	store := newRotateTestStore()
	store.values[server.URL] = `{"username":"test_user","password":"old-password"}`
	for _, timeout := range []time.Duration{0, -time.Second} {
		err := RotateStoredAccount(server.URL, "2", "new-password", store, false, "", timeout)
		require.ErrorContains(t, err, "timeout must be positive")
	}
	require.Zero(t, fixture.patchCount)
}

func TestRotateStoredAccountTLS(t *testing.T) {
	for _, useCA := range []bool{false, true} {
		t.Run(fmt.Sprintf("customCA=%t", useCA), func(t *testing.T) {
			fixture := &rotateRedfishFixture{username: "test_user", password: "old-password", accountUsername: "test_user"}
			server := httptest.NewTLSServer(fixture)
			t.Cleanup(server.Close)
			caPath := ""
			if useCA {
				caPath = filepath.Join(t.TempDir(), "ca.pem")
				certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
				require.NoError(t, os.WriteFile(caPath, certificate, 0600))
			}
			store := newRotateTestStore()
			store.values[server.URL] = `{"username":"test_user","password":"old-password"}`

			err := RotateStoredAccount(server.URL, "2", "new-password", store, !useCA, caPath, time.Second)
			require.NoError(t, err)
			require.JSONEq(t, `{"username":"test_user","password":"new-password"}`, store.value(server.URL))
		})
	}
}
