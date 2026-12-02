package cmd

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openchami/magellan/internal/insecure"
	"github.com/openchami/magellan/pkg/secrets"
	"github.com/stretchr/testify/require"
)

func TestCrawlUsesDefaultPortCredentialAlias(t *testing.T) {
	const host = "127.0.0.1"
	const uri = "http://" + host
	const alias = uri + ":80"
	dataPath := func(id string) string {
		return "/v1/magellan/data/" + base64.RawURLEncoding.EncodeToString([]byte(id))
	}
	var aliasReads, authenticatedReads atomic.Int32
	bao := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case dataPath(uri):
			http.NotFound(w, r)
		case dataPath(alias):
			aliasReads.Add(1)
			if _, err := fmt.Fprint(w, `{"data":{"data":{"value":"{\"username\":\"stored-user\",\"password\":\"stored-password\"}"}}}`); err != nil {
				t.Errorf("write Bao response: %v", err)
			}
		default:
			t.Errorf("unexpected Bao request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(bao.Close)
	redfish := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body string
		switch r.URL.Path {
		case "/redfish/v1/":
			body = `{"Systems":{"@odata.id":"/redfish/v1/Systems"},"Managers":{"@odata.id":"/redfish/v1/Managers"}}`
		case "/redfish/v1/Systems", "/redfish/v1/Managers":
			user, pass, ok := r.BasicAuth()
			if !ok || user != "override-user" || pass != "stored-password" {
				t.Error("Redfish request did not use the username override and alias password")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			authenticatedReads.Add(1)
			body = `{"Members":[]}`
		default:
			http.NotFound(w, r)
			return
		}
		if _, err := fmt.Fprint(w, body); err != nil {
			t.Errorf("write Redfish response: %v", err)
		}
	}))
	t.Cleanup(redfish.Close)

	// Route the default port to the fixture without binding a privileged port.
	originalTransport := http.DefaultTransport
	transport := originalTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == host+":80" {
			addr = redfish.Listener.Addr().String()
		}
		if addr != redfish.Listener.Addr().String() && addr != bao.Listener.Addr().String() {
			return nil, fmt.Errorf("unexpected dial address %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = originalTransport
		transport.CloseIdleConnections()
	})

	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "BAO_") || strings.HasPrefix(name, "VAULT_") {
			t.Setenv(name, "")
		}
	}
	t.Setenv("BAO_ADDR", bao.URL)
	t.Setenv("BAO_TOKEN", "test-token")
	oldBackend, oldUser, oldPassword := secretsBackend, username, password
	oldInsecure, oldShow := insecureScope, showOutput
	t.Cleanup(func() {
		secretsBackend, username, password = oldBackend, oldUser, oldPassword
		insecureScope, showOutput = oldInsecure, oldShow
	})
	secretsBackend, username, password = secrets.BackendBao, "override-user", ""
	insecureScope, showOutput = insecure.None, false

	args := []string{uri}
	require.NoError(t, CrawlCmd.Args(CrawlCmd, args))
	CrawlCmd.Run(CrawlCmd, args)
	require.Positive(t, aliasReads.Load(), "crawl must try the equivalent default-port ID")
	require.Positive(t, authenticatedReads.Load(), "crawl must authenticate with the alias credentials")
}
