package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/maximhq/bifrost/core/schemas"
	"github.com/stretchr/testify/require"
)

// Only credential resolution is a test double; transport, initialization and
// tool discovery execute over real loopback sockets. No OAuth refresh is mocked
// into a claim of refresh acceptance.
type cg28CallSiteCredStore struct{ fakeAdminCredStore }

func (*cg28CallSiteCredStore) ConnectionHeaders(*schemas.BifrostContext, *schemas.MCPClientConfig) (http.Header, error) {
	return http.Header{"Authorization": {"Bearer cg28-synthetic-only"}}, nil
}

type cg28RedirectFixture struct {
	url            string
	targetHits     atomic.Int32
	credentialHits atomic.Int32
	redirectHits   atomic.Int32
}

func newCG28RedirectFixture(t *testing.T, sse, crossOrigin bool) *cg28RedirectFixture {
	t.Helper()
	f := &cg28RedirectFixture{}
	s := server.NewMCPServer("cg28-call-site", "1.0.0", server.WithToolCapabilities(true))
	s.AddTool(mcpgo.NewTool("echo"), func(context.Context, mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		return mcpgo.NewToolResultText("cg28-ok"), nil
	})
	var handler http.Handler = server.NewStreamableHTTPServer(s)
	endpoint := "/mcp"
	if sse {
		handler = server.NewSSEServer(s)
		endpoint = "/sse"
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.targetHits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(target.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/entry" {
			f.redirectHits.Add(1)
			location := endpoint
			if crossOrigin {
				location = target.URL + endpoint
			}
			http.Redirect(w, r, location, http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("Authorization") == "Bearer cg28-synthetic-only" {
			f.credentialHits.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		origin.CloseClientConnections()
		origin.Close()
	})
	f.url = origin.URL + "/entry"
	return f
}

func cg28InitializeAndDiscover(ctx context.Context, conn *client.Client) error {
	if err := conn.Start(ctx); err != nil {
		return err
	}
	if _, err := conn.Initialize(ctx, mcpgo.InitializeRequest{Params: mcpgo.InitializeParams{
		ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcpgo.Implementation{Name: "cg28-test", Version: "1.0.0"},
	}}); err != nil {
		return err
	}
	result, err := conn.ListTools(ctx, mcpgo.ListToolsRequest{})
	if err != nil {
		return err
	}
	if len(result.Tools) != 1 || result.Tools[0].Name != "echo" {
		return errors.New("unexpected MCP tool discovery result")
	}
	return nil
}

func cg28RunCallSite(t *testing.T, ctx context.Context, path string, config *schemas.MCPClientConfig) error {
	t.Helper()
	m := NewMCPManager(ctx, schemas.MCPConfig{}, &cg28CallSiteCredStore{}, &MockLogger{}, nil)
	switch path {
	case "oauth-verification":
		discovery, err := m.VerifyPerUserOAuthConnection(ctx, config, "cg28-synthetic-only")
		if err == nil {
			require.NotNil(t, discovery)
			require.Len(t, discovery.Tools, 1)
		}
		return err
	case "header-verification":
		discovery, err := m.VerifyHeadersConnection(ctx, config, map[string]string{"Authorization": "Bearer cg28-synthetic-only"})
		if err == nil {
			require.NotNil(t, discovery)
			require.Len(t, discovery.Tools, 1)
		}
		return err
	case "per-user":
		conn, release, err := m.AcquireClientConn(schemas.NewBifrostContext(ctx, schemas.NoDeadline), &schemas.MCPClientState{ExecutionConfig: config})
		if err != nil {
			return err
		}
		defer release()
		result, err := conn.ListTools(ctx, mcpgo.ListToolsRequest{})
		if err == nil {
			require.Len(t, result.Tools, 1)
		}
		return err
	default:
		var conn *client.Client
		var err error
		if path == "shared-sse" {
			conn, _, err = m.createSSEConnection(ctx, config, nil)
		} else {
			conn, _, err = m.createHTTPConnection(ctx, config, nil, "")
		}
		if err != nil {
			return err
		}
		defer func() { require.NoError(t, conn.Close()) }()
		return cg28InitializeAndDiscover(ctx, conn)
	}
}

func TestCG28LiveRedirectCallSites(t *testing.T) {
	for _, path := range []string{"shared-http", "shared-sse", "per-user", "oauth-verification", "header-verification"} {
		for _, crossOrigin := range []bool{false, true} {
			name := "same-origin"
			if crossOrigin {
				name = "cross-origin"
			}
			t.Run(path+"/"+name, func(t *testing.T) {
				f := newCG28RedirectFixture(t, path == "shared-sse", crossOrigin)
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				t.Cleanup(cancel)
				config := &schemas.MCPClientConfig{
					ID: "cg28-live", Name: "cg28-live", AuthType: schemas.MCPAuthTypeNone,
					ConnectionType: schemas.MCPConnectionTypeHTTP, ConnectionString: schemas.NewSecretVar(f.url),
				}
				if path == "shared-sse" {
					config.ConnectionType = schemas.MCPConnectionTypeSSE
				}
				if path == "per-user" || path == "oauth-verification" {
					config.AuthType = schemas.MCPAuthTypePerUserOauth
				}
				if path == "header-verification" {
					config.AuthType = schemas.MCPAuthTypePerUserHeaders
				}
				err := cg28RunCallSite(t, ctx, path, config)
				require.Positive(t, f.redirectHits.Load(), "the real redirect must be exercised")
				require.Zero(t, f.targetHits.Load(), "another origin must never receive any request")
				if crossOrigin {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
					require.Positive(t, f.credentialHits.Load(), "credentials must reach the allowed origin")
				}
			})
		}
	}
}

// The explicit proxy seam avoids changing environment variables or global
// transports. Both branches use a real MCP server behind a local HTTP proxy.
func TestCG28LiveRedirectProxyTransport(t *testing.T) {
	for _, crossOrigin := range []bool{false, true} {
		name := "same-origin"
		if crossOrigin {
			name = "cross-origin"
		}
		t.Run(name, func(t *testing.T) {
			f := newCG28RedirectFixture(t, false, crossOrigin)
			var proxyHits atomic.Int32
			forward := &http.Transport{Proxy: nil}
			t.Cleanup(forward.CloseIdleConnections)
			reverse := &httputil.ReverseProxy{
				Rewrite: func(r *httputil.ProxyRequest) {
					// Preserve the proxy request's absolute destination without
					// sharing a mutable URL with the inbound request.
					destination := *r.In.URL
					r.Out.URL = &destination
					r.Out.Host = r.In.Host
				},
				Transport: forward,
				ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
					if r.Context().Err() == nil {
						t.Errorf("fixture forwarding failed: %v", err)
					}
					http.Error(w, "fixture forwarding failed", http.StatusBadGateway)
				},
			}
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				proxyHits.Add(1)
				reverse.ServeHTTP(w, r)
			}))
			t.Cleanup(proxy.Close)
			proxyURL, err := url.Parse(proxy.URL)
			require.NoError(t, err)
			httpClient, err := (&MCPManager{logger: defaultLogger}).buildTLSHTTPClientWithProxy(&schemas.MCPClientConfig{}, http.ProxyURL(proxyURL))
			require.NoError(t, err)
			httpTransport, err := transport.NewStreamableHTTP(f.url, transport.WithHTTPBasicClient(httpClient), transport.WithHTTPHeaders(map[string]string{"Authorization": "Bearer cg28-synthetic-only"}))
			require.NoError(t, err)
			conn := client.NewClient(httpTransport)
			defer func() { require.NoError(t, conn.Close()) }()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err = cg28InitializeAndDiscover(ctx, conn)
			require.Positive(t, proxyHits.Load())
			require.Positive(t, f.redirectHits.Load())
			require.Zero(t, f.targetHits.Load())
			if crossOrigin {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Positive(t, f.credentialHits.Load())
			}
		})
	}
}
